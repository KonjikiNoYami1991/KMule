package engine

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"kmule/internal/ed2k"
)

// partIO is a part file on disk. Closing it waits for the reads and writes
// in progress, so that afterwards this program holds nothing of it: Windows
// does not delete or move a file that is still open.
type partIO struct {
	mu sync.RWMutex
	f  *os.File // nil once closed
}

func (p *partIO) ReadAt(b []byte, off int64) (int, error) {
	p.mu.RLock()
	defer p.mu.RUnlock()
	if p.f == nil {
		return 0, os.ErrClosed
	}
	return p.f.ReadAt(b, off)
}

func (p *partIO) WriteAt(b []byte, off int64) (int, error) {
	p.mu.RLock()
	defer p.mu.RUnlock()
	if p.f == nil {
		return 0, os.ErrClosed
	}
	return p.f.WriteAt(b, off)
}

func (p *partIO) Close() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.f != nil {
		p.f.Sync()
		p.f.Close()
		p.f = nil
	}
}

// removedMark is the end of the name of a note beside a part file: the user
// removed the download. It is written before anything is deleted and goes
// last, so if the system does not let the file go, or KMule ends halfway,
// whoever finds the note can finish. Nothing else allows a part file with
// data in it to be deleted without asking.
const removedMark = ".removed"

// removeFile is a variable so that a test can refuse as Windows does.
var removeFile = os.Remove

// discard deletes the files of a closed download. If another program holds
// one, an antivirus for example, it is noted down and tried again later.
func (e *Engine) discard(metaPath string) {
	if metaPath == "" {
		return
	}
	e.mu.Lock()
	var err error
	if !e.partInUseLocked(metaPath) {
		if err = removeParts(metaPath); err != nil {
			e.trash = append(e.trash, metaPath)
		}
	}
	e.mu.Unlock()
	if err != nil {
		e.Logf("%v; it will be tried again", err)
	}
}

// partInUseLocked says whether a download has these files: it can have been
// added again in the meantime.
func (e *Engine) partInUseLocked(metaPath string) bool {
	for _, d := range e.downloads {
		if d.metaPath == metaPath {
			return true
		}
	}
	return false
}

func removeParts(metaPath string) error {
	part := strings.TrimSuffix(metaPath, ".json")
	if _, err := os.Lstat(part); err == nil {
		os.WriteFile(part+removedMark, nil, 0o644)
	}
	var bad error
	for _, path := range []string{metaPath, part} {
		if err := removeFile(path); err != nil && !os.IsNotExist(err) {
			bad = err
		}
	}
	if bad == nil {
		os.Remove(part + removedMark)
	}
	return bad
}

// emptyTrashLocked tries again the files that could not be deleted. The caller
// holds e.mu, as does whoever adds a download: a file that belongs to one
// again is left alone.
func (e *Engine) emptyTrashLocked() {
	var left []string
	for _, meta := range e.trash {
		if !e.partInUseLocked(meta) && removeParts(meta) != nil {
			left = append(left, meta)
		}
	}
	e.trash = left
}

// partName is how KMule names part files; a number is added when a file
// that was already there had to make room.
var partName = regexp.MustCompile(`^[0-9a-f]{32}( \(\d+\))?\.part$`)

// Orphan is a part file in the temporary folder that no download uses: the
// file that describes the download is lost or damaged. KMule leaves it
// alone and says so; the user can delete it, or add the link again.
type Orphan struct {
	Name    string `json:"name"`
	Size    int64  `json:"size"`    // bytes it takes on the disk
	Damaged bool   `json:"damaged"` // the .part.json is there and cannot be read
}

// blankAge keeps away from a part file that is just being made.
const blankAge = 10 * time.Minute

// cleanTemp goes through the temporary folder before the downloads are
// opened. It deletes the files of downloads the user removed, and files of
// its own that hold no data at all; other orphans are only listed.
func (e *Engine) cleanTemp() {
	dir := e.set.TempDir
	list, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	there := map[string]bool{}
	for _, f := range list {
		there[f.Name()] = true
	}
	deadline := time.Now().Add(5 * time.Second)
	n := 0
	var orphans []Orphan
	for _, f := range list {
		name := f.Name()
		if !partName.MatchString(name) || !f.Type().IsRegular() || there[name+".json"] {
			continue
		}
		path := filepath.Join(dir, name)
		fi, err := f.Info()
		if err != nil {
			continue
		}
		if there[name+removedMark] || !there[name+".json.tmp"] && time.Since(fi.ModTime()) > blankAge && isBlank(path, deadline) {
			if err := removeParts(path + ".json"); err != nil {
				e.Logf("%v; its download was removed", err)
				continue
			}
			n++
			continue
		}
		orphans = append(orphans, Orphan{Name: name, Size: diskUse(path, fi)})
	}
	if n > 0 {
		e.Logf("deleted %d part files left by removed downloads", n)
	}
	for name := range there { // notes with nothing beside them
		if part := strings.TrimSuffix(name, removedMark); part != name && partName.MatchString(part) && !there[part] {
			os.Remove(filepath.Join(dir, name))
		}
	}
	for _, o := range orphans {
		e.addOrphan(o)
	}
}

func (e *Engine) addOrphan(o Orphan) {
	why := "its .part.json is missing"
	if o.Damaged {
		why = "its .part.json is damaged"
	}
	e.Logf("%s (%d bytes on disk) belongs to no download: %s. It is left as it is; adding the link again keeps the parts that are good, or it can be deleted from the Overview page", filepath.Join(e.set.TempDir, o.Name), o.Size, why)
	e.mu.Lock()
	e.orphans = append(e.orphans, o)
	e.mu.Unlock()
}

// diskUse is what a file takes on the disk, without the holes.
func diskUse(path string, fi os.FileInfo) int64 {
	if n := allocated(path, fi); n > 0 {
		return n
	}
	return fi.Size()
}

// isBlank says whether a part file never received anything. The system's
// count comes first, because it is quick, and is not taken at its word:
// some file systems always answer zero, so the file is read as well. What
// cannot be made sure of in time is not blank.
func isBlank(path string, deadline time.Time) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil || fi.Size() > 0 && allocated(path, fi) != 0 {
		return false
	}
	buf, zero := make([]byte, 1<<20), make([]byte, 1<<20)
	for {
		n, err := f.Read(buf)
		if !bytes.Equal(buf[:n], zero[:n]) || time.Now().After(deadline) {
			return false
		}
		if err == io.EOF {
			return true
		}
		if err != nil {
			return false
		}
	}
}

// DeleteOrphan deletes one of the files listed as belonging to no download,
// because the user says so.
func (e *Engine) DeleteOrphan(name string) error {
	e.mu.Lock()
	i := slices.IndexFunc(e.orphans, func(o Orphan) bool { return o.Name == name })
	meta := filepath.Join(e.set.TempDir, name+".json")
	if i < 0 || e.partInUseLocked(meta) {
		e.mu.Unlock()
		return errors.New("no such file")
	}
	e.orphans = slices.Delete(e.orphans, i, i+1)
	e.mu.Unlock()
	e.Logf("deleting %s, which belongs to no download", name)
	e.discard(meta)
	return nil
}

// takeOrphanLocked looks, before a download is made, at the part file that
// may already have its name. With the right size it is taken over, and its
// parts are checked before anything is written in it. With another size it
// cannot be this file: it is moved aside, never cut or written over.
func (e *Engine) takeOrphanLocked(d *Download) error {
	name := d.Hash.String() + ".part"
	path := filepath.Join(e.set.TempDir, name)
	fi, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	gone := func(o Orphan) bool { return o.Name == name }
	if _, err := os.Lstat(path + removedMark); err == nil && fi.Mode().IsRegular() {
		return nil // removed by the user: its data is not wanted
	}
	if fi.Mode().IsRegular() && fi.Size() == d.Size {
		d.Recheck = true
		e.orphans = slices.DeleteFunc(e.orphans, gone)
		return nil
	}
	aside := uniquePath(path)
	if err := os.Rename(path, aside); err != nil {
		return err
	}
	for i, o := range e.orphans {
		if gone(o) {
			e.orphans[i].Name = filepath.Base(aside)
			return nil
		}
	}
	e.orphans = append(e.orphans, Orphan{Name: filepath.Base(aside), Size: diskUse(aside, fi)})
	return nil
}

// trustPart compares a download's record with its part file before opening
// it. When they do not fit, the record is not believed: a missing file holds
// nothing, a shorter one is checked, a longer one is another's.
func (e *Engine) trustPart(d *Download) {
	path := filepath.Join(e.set.TempDir, d.Hash.String()+".part")
	fi, err := os.Lstat(path)
	if err != nil && !os.IsNotExist(err) || err == nil && fi.Mode().IsRegular() && fi.Size() == d.Size {
		return
	}
	e.Logf("the part file of %s is missing or has another size: what is there is checked again", d.Name)
	d.Done, d.Kept = nil, nil
	if err != nil {
		return
	}
	if fi.Mode().IsRegular() && fi.Size() < d.Size {
		d.Recheck = true
		return
	}
	aside := uniquePath(path)
	if os.Rename(path, aside) == nil {
		e.addOrphan(Orphan{Name: filepath.Base(aside), Size: diskUse(aside, fi)})
	}
}

// recheck finds the good parts of a part file whose record was lost, by
// comparing them with the file's hashes. Nothing is written in the file
// until it is over.
func (e *Engine) recheck(d *Download) {
	d.mu.Lock()
	if !d.Recheck || d.checking || d.needsHashset() {
		d.mu.Unlock()
		return
	}
	d.checking = true
	d.mu.Unlock()
	e.Logf("checking the data already there for %s", d.Name)
	good := 0
	buf := make([]byte, min(d.Size, ed2k.PartSize))
	for part := range d.Done {
		b := buf[:partLen(d.Size, part)]
		if _, err := d.file.ReadAt(b, int64(part)*ed2k.PartSize); err != nil {
			if errors.Is(err, os.ErrClosed) { // stopped or removed: the check is still to be done
				return
			}
			continue
		}
		want := d.Hash
		if d.Size >= ed2k.PartSize {
			want = d.Hashset[part]
		}
		if ed2k.HashPart(b) == want {
			good++
			d.mu.Lock()
			d.Done[part] = true
			delete(d.blocks, part)
			d.mu.Unlock()
		}
	}
	d.mu.Lock()
	d.Recheck, d.checking = false, false
	d.save()
	d.mu.Unlock()
	e.Logf("%s: %d of %d parts were already there", d.Name, good, len(d.Done))
	if d.allDone() {
		e.completeDownload(d)
	}
}
