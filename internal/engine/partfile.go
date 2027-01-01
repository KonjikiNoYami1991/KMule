package engine

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"kmule/internal/ed2k"
)

// blockSaveEvery is how often the blocks of unfinished parts are written down.
const blockSaveEvery = 5 * time.Second

// Block states inside a part that is being downloaded.
const (
	blockFree = iota
	blockRequested
	blockDone
)

// Download is a file being downloaded. The data lives in a sparse file in the
// temp folder. Verified parts are remembered across restarts, and so are
// the blocks received of the parts in progress.
type Download struct {
	Hash    ed2k.Hash   `json:"hash"`
	Name    string      `json:"name"`
	Size    int64       `json:"size"`
	Hashset []ed2k.Hash `json:"hashset,omitempty"`
	Done    []bool      `json:"done"`
	Paused  bool        `json:"paused"`
	Added   time.Time   `json:"added"`
	// Priority is "low", "normal" (also when empty) or "high": sources of
	// higher priorities are contacted first.
	Priority string `json:"priority,omitempty"`
	Category string `json:"category,omitempty"`
	// PreviewFirst fetches the first and the last part before the others,
	// so the file can be previewed early (eMule's "try to download
	// preview chunks first").
	PreviewFirst bool `json:"preview_first,omitempty"`
	// Arr marks a download that Sonarr, Radarr or a program like them asked
	// for: it is listed for them and lands in its category's folder.
	Arr bool `json:"arr,omitempty"`
	// AICH is the root of the file's AICH tree: from the link, or what most
	// sources report. Only a trusted one is used to repair parts.
	AICH        *ed2k.AICHHash `json:"aich,omitempty"`
	AICHTrusted bool           `json:"aich_trusted,omitempty"`
	Saved       int64          `json:"aich_saved,omitempty"` // bytes kept by repairing parts
	// Kept holds, for each part in progress, one character per block: "1"
	// for a block that is on disk. The part is still verified as a whole
	// when its last block arrives.
	Kept map[int]string `json:"blocks,omitempty"`

	mu       sync.Mutex
	file     *os.File
	metaPath string
	blocks   map[int][]uint8 // part -> block states, for parts in progress
	sources  map[string]*source
	received int64 // bytes received this session, for the speed figure
	lastRecv int64
	speed    int64
	corrupt  int // parts that failed verification

	aichVotes  map[string]ed2k.AICHHash // root reported by each source address
	recovering map[int]bool             // parts that failed and wait for recovery data
	repaired   map[int]bool             // parts repaired once already
	blockFrom  map[blockRef]string      // who sent each block of the parts in progress
	lastBlame  blame

	// The part map is drawn again only when something in it changed.
	availVer  int // bumped when a source's parts become known or a source goes
	mapKey    [3]int
	mapText   string
	finished  bool
	lastSave  time.Time
	lastAlive time.Time // when it last had a source

	srvAsked   *serverConn // the server connection that was last asked for sources
	srvAskedAt time.Time
	udpAskedAt time.Time // last time the other servers were asked
}

func partLen(size int64, part int) int64 {
	start := int64(part) * ed2k.PartSize
	return min(ed2k.PartSize, size-start)
}

func blockCount(size int64, part int) int {
	return int((partLen(size, part) + ed2k.BlockSize - 1) / ed2k.BlockSize)
}

// openDownload creates or reopens the part file.
func openDownload(tempDir string, d *Download) error {
	d.metaPath = filepath.Join(tempDir, d.Hash.String()+".part.json")
	f, err := os.OpenFile(filepath.Join(tempDir, d.Hash.String()+".part"), os.O_RDWR|os.O_CREATE, 0o644)
	if err != nil {
		return err
	}
	markSparse(f)
	if err := f.Truncate(d.Size); err != nil {
		f.Close()
		return err
	}
	d.file = f
	if len(d.Done) != ed2k.PartCount(d.Size) {
		d.Done = make([]bool, ed2k.PartCount(d.Size))
	}
	d.blocks = map[int][]uint8{}
	for part, bits := range d.Kept {
		if part < 0 || part >= len(d.Done) || d.Done[part] || len(bits) != blockCount(d.Size, part) {
			continue
		}
		states := make([]uint8, len(bits))
		for i := range bits {
			if bits[i] == '1' {
				states[i] = blockDone
			}
		}
		d.blocks[part] = states
	}
	if d.sources == nil {
		d.sources = map[string]*source{}
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.save()
}

// save writes the download's state. The caller holds d.mu.
func (d *Download) save() error {
	d.Kept = nil
	for part, states := range d.blocks {
		bits := make([]byte, len(states))
		any := false
		for i, s := range states {
			bits[i] = '0'
			if s == blockDone {
				bits[i], any = '1', true
			}
		}
		if any {
			if d.Kept == nil {
				d.Kept = map[int]string{}
			}
			d.Kept[part] = string(bits)
		}
	}
	d.lastSave = time.Now()
	b, err := json.Marshal(d)
	if err != nil {
		return err
	}
	tmp := d.metaPath + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, d.metaPath)
}

// completed is the number of verified bytes.
func (d *Download) completed() int64 {
	var n int64
	for i, ok := range d.Done {
		if ok {
			n += partLen(d.Size, i)
		}
	}
	return n
}

// progress also counts blocks received in parts not verified yet.
func (d *Download) progress() int64 {
	n := d.completed()
	for part, states := range d.blocks {
		for i, s := range states {
			if s == blockDone {
				n += blockRange(d.Size, part, i).len()
			}
		}
	}
	return n
}

func (d *Download) needsHashset() bool {
	return d.Size >= ed2k.PartSize && len(d.Hashset) == 0
}

// setHashset accepts a hashset only if it produces the file's hash.
func (d *Download) setHashset(set []ed2k.Hash) error {
	if len(set) != ed2k.HashsetCount(d.Size) || ed2k.FileHash(set) != d.Hash {
		return errors.New("hashset does not match the file hash")
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.Hashset = set
	return d.save()
}

type span struct{ start, end int64 }

func (s span) len() int64 { return s.end - s.start }

func blockRange(size int64, part, block int) span {
	start := int64(part)*ed2k.PartSize + int64(block)*ed2k.BlockSize
	end := min(start+ed2k.BlockSize, int64(part)*ed2k.PartSize+partLen(size, part))
	return span{start, end}
}

type blockRef struct{ part, block int }

// reserve hands out up to n free blocks from parts the peer has. Parts
// already in progress come first, so that parts get finished and verified.
func (d *Download) reserve(peerParts []bool, n int) []blockRef {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.needsHashset() || d.Paused || d.finished {
		return nil
	}
	var out []blockRef
	take := func(part int) {
		states := d.blocks[part]
		if states == nil {
			states = make([]uint8, blockCount(d.Size, part))
			d.blocks[part] = states
		}
		for i, s := range states {
			if len(out) == n {
				return
			}
			if s == blockFree {
				states[i] = blockRequested
				out = append(out, blockRef{part, i})
			}
		}
	}
	has := func(part int) bool { return len(peerParts) == 0 || (part < len(peerParts) && peerParts[part]) }
	for part := range d.Done {
		if !d.Done[part] && d.blocks[part] != nil && has(part) {
			take(part)
		}
	}
	if last := len(d.Done) - 1; d.PreviewFirst && last >= 0 {
		for _, part := range []int{0, last} {
			if len(out) < n && !d.Done[part] && d.blocks[part] == nil && has(part) {
				take(part)
			}
		}
	}
	for part := range d.Done {
		if len(out) < n && !d.Done[part] && d.blocks[part] == nil && has(part) {
			take(part)
		}
	}
	return out
}

// release gives back blocks that were requested but did not arrive.
func (d *Download) release(refs []blockRef) {
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, r := range refs {
		if s := d.blocks[r.part]; s != nil && s[r.block] == blockRequested {
			s[r.block] = blockFree
		}
	}
}

// write stores data and, when it completes a block, marks it. It returns
// whether the block's part is now complete and needs verifying.
func (d *Download) write(off int64, data []byte) error {
	if off < 0 || off+int64(len(data)) > d.Size {
		return errors.New("data outside the file")
	}
	_, err := d.file.WriteAt(data, off)
	d.mu.Lock()
	d.received += int64(len(data))
	d.mu.Unlock()
	return err
}

// blockArrived marks a block as received; when its part is full the part is
// verified against the hashset. A part that fails is downloaded again.
func (d *Download) blockArrived(r blockRef) (partVerified bool, err error) {
	d.mu.Lock()
	states := d.blocks[r.part]
	if states == nil {
		d.mu.Unlock()
		return false, nil
	}
	states[r.block] = blockDone
	for _, s := range states {
		if s != blockDone {
			// Blocks are written down now and then, so that stopping
			// KMule in the middle of a part loses a few seconds at most.
			if time.Since(d.lastSave) > blockSaveEvery {
				err = d.save()
			}
			d.mu.Unlock()
			return false, err
		}
	}
	d.mu.Unlock()

	buf := make([]byte, partLen(d.Size, r.part))
	if _, err := d.file.ReadAt(buf, int64(r.part)*ed2k.PartSize); err != nil {
		return false, err
	}
	want := d.Hash
	if d.Size >= ed2k.PartSize {
		want = d.Hashset[r.part]
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if ed2k.HashPart(buf) != want {
		d.corrupt++
		if d.keepForRecovery(r.part) {
			return false, fmt.Errorf("part %d failed verification, asking a source which blocks are damaged", r.part)
		}
		delete(d.blocks, r.part)
		delete(d.repaired, r.part)
		return false, fmt.Errorf("part %d failed verification and will be downloaded again", r.part)
	}
	delete(d.blocks, r.part)
	delete(d.repaired, r.part)
	for b := range d.blockFrom {
		if b.part == r.part {
			delete(d.blockFrom, b)
		}
	}
	d.Done[r.part] = true
	return true, d.save()
}

func (d *Download) allDone() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, ok := range d.Done {
		if !ok {
			return false
		}
	}
	return true
}

// completeSources counts the sources known to have the whole file.
func (d *Download) completeSources() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	n := 0
	for _, s := range d.sources {
		if s.full {
			n++
		}
	}
	return n
}

// partBits is what we can offer of this file to other peers.
func (d *Download) partBits() []bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]bool(nil), d.Done...)
}

func (d *Download) close(remove bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.file != nil {
		d.file.Sync()
		d.file.Close()
		d.file = nil
	}
	if remove && d.metaPath != "" {
		os.Remove(d.metaPath)
		os.Remove(strings.TrimSuffix(d.metaPath, ".json"))
	}
}
