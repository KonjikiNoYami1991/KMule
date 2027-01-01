package engine

import (
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"kmule/internal/ed2k"
)

// SharedFile is a complete file offered to the network.
type SharedFile struct {
	Hash     ed2k.Hash
	Name     string
	Path     string
	Size     int64
	Hashset  []ed2k.Hash
	AICH     *ed2k.AICHSet // nil until the file has been hashed for it
	Uploaded int64
	Requests int
}

func (f *SharedFile) aichRoot() *ed2k.AICHHash {
	if f.AICH == nil {
		return nil
	}
	return &f.AICH.Root
}

// knownFile caches a file's hash so that it is hashed only once.
type knownFile struct {
	Size    int64         `json:"size"`
	ModTime int64         `json:"mtime"`
	Hash    ed2k.Hash     `json:"hash"`
	Hashset []ed2k.Hash   `json:"hashset,omitempty"`
	AICH    *ed2k.AICHSet `json:"aich,omitempty"`
}

// FolderStatus says, for one shared folder, what was found and what went
// wrong, so that "nothing is shared" always comes with a cause.
type FolderStatus struct {
	Path         string `json:"path"`
	Recursive    bool   `json:"recursive"`
	Builtin      bool   `json:"builtin"` // the incoming folder, always shared
	Problem      string `json:"problem"` // "", missing, not_a_folder, not_readable
	Detail       string `json:"detail"`
	Files        int    `json:"files"`      // files found
	Shared       int    `json:"shared"`     // files hashed and offered
	Unreadable   int    `json:"unreadable"` // files or subfolders that could not be read
	UnreadableEx string `json:"unreadable_example"`
	Skipped      int    `json:"skipped"` // hidden or empty files
	Pending      int    `json:"pending"` // waiting to be hashed
}

// How often the shared folders are looked at. A folder's own time changes
// when a file is added, renamed or deleted in it, so once a minute only the
// folders are looked at, not their files; all is read again every ten
// minutes, for what that cannot show (a file changed in place, file systems
// that do not keep the time). Both slow down where they take long.
var (
	shareGlance = time.Minute
	shareScan   = 10 * time.Minute
)

// shareRest is how much longer than the last look the pause after it is.
const shareRest = 200

func (e *Engine) shareLoop() {
	unsettled, scanned, took := 0, time.Time{}, time.Duration(0)
	scan := func() {
		start := time.Now()
		if e.scanShares() {
			unsettled++
		} else {
			unsettled = 0
		}
		scanned = time.Now()
		took = scanned.Sub(start)
	}
	scan()
	for {
		glance := shareGlance
		if took := e.glanceTook; took*shareRest > glance {
			glance = min(took*shareRest, shareScan)
		}
		t := time.NewTimer(glance)
		select {
		case <-e.stop:
			t.Stop()
			return
		case <-e.rescan:
			t.Stop()
			unsettled = 0
			scan()
			continue
		case <-t.C:
		}
		// Files still being copied are looked at again soon, then more
		// and more rarely.
		soon := unsettled > 0 && time.Since(scanned) >= shareGlance<<min(unsettled-1, 4)
		if soon || time.Since(scanned) >= max(shareScan, took) || time.Since(scanned) >= min(took*shareRest/10, shareScan) && e.sharesMoved() {
			scan()
		}
	}
}

// RescanShares reads the shared folders again now.
func (e *Engine) RescanShares() {
	select {
	case e.rescan <- struct{}{}:
	default:
	}
}

// folderTime is when something was last added to or taken from a folder.
func folderTime(path string) int64 {
	fi, err := os.Stat(path)
	if err != nil {
		return 0
	}
	return fi.ModTime().UnixNano()
}

// sharesMoved says whether a folder read by the last scan has changed.
func (e *Engine) sharesMoved() bool {
	e.mu.Lock()
	dirs := e.shareDirs
	e.mu.Unlock()
	start := time.Now()
	defer func() { e.glanceTook = time.Since(start) }()
	for path, was := range dirs {
		if folderTime(path) != was {
			return true
		}
	}
	return false
}

type foundFile struct {
	path   string
	size   int64
	mtime  int64
	folder int
	rehash bool // already shared; hashed again only for its AICH tree
}

// scanShares walks the shared folders, hashes new files and replaces the
// list of shared files. It says whether something was not ready to be
// shared, such as a file that is still being copied.
func (e *Engine) scanShares() (unsettled bool) {
	dirs := map[string]int64{}
	e.mu.Lock()
	e.scanning = true
	shares := []Share{{Path: e.set.IncomingDir, Recursive: false}}
	for _, dir := range e.arrFoldersLocked() { // where the files asked by Sonarr and the like land
		shares = append(shares, Share{Path: dir})
	}
	builtin := len(shares)
	shares = append(shares, e.set.Shares...)
	e.mu.Unlock()

	status := make([]FolderStatus, len(shares))
	var found []foundFile
	seen := map[string]bool{}
	for i, sh := range shares {
		st := &status[i]
		st.Path, st.Recursive, st.Builtin = sh.Path, sh.Recursive, i < builtin
		dirs[sh.Path] = folderTime(sh.Path)
		info, err := os.Stat(sh.Path)
		switch {
		case os.IsNotExist(err):
			st.Problem = "missing"
			continue
		case err != nil:
			st.Problem, st.Detail = "not_readable", err.Error()
			continue
		case !info.IsDir():
			st.Problem = "not_a_folder"
			continue
		}
		if _, err := os.ReadDir(sh.Path); err != nil {
			st.Problem, st.Detail = "not_readable", err.Error()
			continue
		}
		filepath.WalkDir(sh.Path, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				st.Unreadable++
				if st.UnreadableEx == "" {
					st.UnreadableEx = path
				}
				if d != nil && d.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
			if d.IsDir() {
				if path != sh.Path && (!sh.Recursive || strings.HasPrefix(d.Name(), ".")) {
					return filepath.SkipDir
				}
				if path != sh.Path {
					dirs[path] = folderTime(path) // before its files are read
				}
				return nil
			}
			fi, err := os.Stat(path) // follows symlinks
			if err != nil || !fi.Mode().IsRegular() {
				return nil
			}
			if strings.HasPrefix(d.Name(), ".") || fi.Size() == 0 || strings.HasSuffix(d.Name(), ".kmule-tmp") {
				st.Skipped++
				return nil
			}
			if seen[path] {
				return nil
			}
			seen[path] = true
			e.mu.Lock()
			k, known := e.known[path]
			e.mu.Unlock()
			if !known || k.Size != fi.Size() || k.ModTime != fi.ModTime().UnixNano() {
				f, err := os.Open(path)
				if err != nil {
					unsettled = true
					st.Unreadable++
					if st.UnreadableEx == "" {
						st.UnreadableEx = path
					}
					return nil
				}
				f.Close()
			}
			st.Files++
			found = append(found, foundFile{path: path, size: fi.Size(), mtime: fi.ModTime().UnixNano(), folder: i})
			return nil
		})
	}

	// Files already known are shared at once; the rest are hashed one by one,
	// with the interface showing how many are still waiting.
	shared := map[ed2k.Hash]*SharedFile{}
	var todo []foundFile
	e.mu.Lock()
	old := e.shared
	for _, f := range found {
		if k, ok := e.known[f.path]; ok && k.Size == f.size && k.ModTime == f.mtime {
			sf := &SharedFile{Hash: k.Hash, Name: filepath.Base(f.path), Path: f.path, Size: f.size, Hashset: k.Hashset, AICH: k.AICH}
			if o := old[k.Hash]; o != nil {
				sf.Uploaded, sf.Requests = o.Uploaded, o.Requests
			}
			shared[k.Hash] = sf
			status[f.folder].Shared++
			if k.AICH == nil { // hashed before AICH, or just downloaded: shared now, hashed again for its tree
				f.rehash = true
				todo = append(todo, f)
			}
		} else {
			todo = append(todo, f)
			status[f.folder].Pending++
		}
	}
	e.shared, e.folders, e.shareDirs = shared, status, dirs
	e.mu.Unlock()
	fresh := 0
	for _, f := range todo {
		if !f.rehash {
			fresh++
		}
	}
	if fresh > 0 {
		e.Logf("hashing %d new shared files", fresh)
	}
	if fresh < len(todo) {
		e.Logf("hashing %d shared files again for their AICH hash", len(todo)-fresh)
	}
	for _, f := range todo {
		select {
		case <-e.stop:
			return false
		default:
		}
		file, err := os.Open(f.path)
		if err != nil {
			continue
		}
		hash, set, aich, n, err := ed2k.HashReaderAICH(stopReader{file, e.stop}, nil)
		file.Close()
		select {
		case <-e.stop:
			return false
		default:
		}
		changed := true // while it was read: it is still being written
		if fi, err := os.Stat(f.path); err == nil {
			changed = fi.Size() != f.size || fi.ModTime().UnixNano() != f.mtime
		}
		e.mu.Lock()
		if f.rehash {
			if err == nil && n == f.size {
				if sf := e.shared[hash]; sf != nil && sf.Path == f.path {
					sf.AICH = aich
					e.known[f.path] = knownFile{Size: f.size, ModTime: f.mtime, Hash: hash, Hashset: set, AICH: aich}
				}
			}
			e.mu.Unlock()
			continue
		}
		if changed {
			unsettled = true // it stays among the ones waiting
			e.mu.Unlock()
			continue
		}
		e.folders[f.folder].Pending--
		if err != nil || n != f.size {
			e.folders[f.folder].Unreadable++
			e.folders[f.folder].UnreadableEx = f.path
			e.mu.Unlock()
			continue
		}
		e.known[f.path] = knownFile{Size: f.size, ModTime: f.mtime, Hash: hash, Hashset: set, AICH: aich}
		e.shared[hash] = &SharedFile{Hash: hash, Name: filepath.Base(f.path), Path: f.path, Size: f.size, Hashset: set, AICH: aich}
		e.folders[f.folder].Shared++
		e.mu.Unlock()
	}
	e.mu.Lock()
	for path := range e.known { // forget files that are gone
		if !seen[path] {
			delete(e.known, path)
		}
	}
	b, _ := json.Marshal(e.known)
	e.scanning = false
	e.mu.Unlock()
	writeFileAtomic(e.path("known.json"), b, 0o600)
	if len(todo) > 0 {
		e.mu.Lock()
		n := len(e.shared)
		e.mu.Unlock()
		e.Logf("shared files ready: %d", n)
	}
	e.offerFiles()
	return unsettled
}

// SharedInfo is one shared file as the interface shows it.
type SharedInfo struct {
	Hash     string `json:"hash"`
	Name     string `json:"name"`
	Path     string `json:"path"`
	Size     int64  `json:"size"`
	Uploaded int64  `json:"uploaded"`
	Requests int    `json:"requests"`
	Link     string `json:"link"`
	// What the owner set for the file, and whether PowerShare applies now.
	Priority   string  `json:"priority"`
	PowerShare string  `json:"powershare"` // off, on, until
	Times      float64 `json:"times"`
	Powered    bool    `json:"powered"`
	Complete   int     `json:"complete"` // complete sources as the asking clients report them, -1 when unknown
}

// Shared returns the folder diagnosis and the shared files.
func (e *Engine) Shared() ([]FolderStatus, []SharedInfo) {
	e.mu.Lock()
	defer e.mu.Unlock()
	files := make([]SharedInfo, 0, len(e.shared))
	for _, f := range e.shared {
		info := SharedInfo{Hash: f.Hash.String(), Name: f.Name, Path: f.Path, Size: f.Size, Uploaded: f.Uploaded, Requests: f.Requests,
			Link: ed2k.Link{Name: f.Name, Size: f.Size, Hash: f.Hash, AICH: f.aichRoot()}.String(), Priority: "normal", PowerShare: "off", Complete: e.completeLocked(f.Hash)}
		if p := e.sharePrefs[f.Hash]; p != nil {
			info.Uploaded = p.Uploaded // over all time, not only since the start
			if p.Priority != "" {
				info.Priority = p.Priority
			}
			if p.PowerShare != "" {
				info.PowerShare, info.Times = p.PowerShare, p.Times
			}
			info.Powered = e.powerSharedLocked(f.Hash)
		}
		files = append(files, info)
	}
	sort.Slice(files, func(i, j int) bool { return files[i].Path < files[j].Path })
	return append([]FolderStatus{}, e.folders...), files
}

// offered describes a file a peer may ask for: a shared file, or the
// verified parts of a download in progress.
type offered struct {
	name    string
	size    int64
	hashset []ed2k.Hash
	parts   []bool // nil = complete
	read    func(buf []byte, off int64) error
	shared  *SharedFile
}

func (e *Engine) lookupOffered(h ed2k.Hash) *offered {
	e.mu.Lock()
	sf, d := e.shared[h], e.downloads[h]
	e.mu.Unlock()
	if sf != nil {
		return &offered{name: sf.Name, size: sf.Size, hashset: sf.Hashset, shared: sf, read: func(buf []byte, off int64) error {
			f, err := os.Open(sf.Path)
			if err != nil {
				return err
			}
			defer f.Close()
			_, err = f.ReadAt(buf, off)
			return err
		}}
	}
	if d != nil && !d.needsHashset() {
		return &offered{name: d.Name, size: d.Size, hashset: d.Hashset, parts: d.partBits(), read: func(buf []byte, off int64) error {
			_, err := d.file.ReadAt(buf, off)
			return err
		}}
	}
	return nil
}

// stopReader ends a read when KMule stops, so that hashing a large file
// does not hold the stop back.
type stopReader struct {
	r    io.Reader
	stop <-chan struct{}
}

func (s stopReader) Read(p []byte) (int, error) {
	select {
	case <-s.stop:
		return 0, errors.New("stopping")
	default:
		return s.r.Read(p)
	}
}
