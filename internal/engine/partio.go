package engine

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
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

// removedMark is the end of the name of a note beside a part file: the
// download was removed, but the system did not let the file go. Whoever
// finds it deletes the file.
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
	err := removeFile(metaPath)
	if os.IsNotExist(err) {
		err = nil
	}
	if err2 := removeFile(part); err2 != nil && !os.IsNotExist(err2) {
		os.WriteFile(part+removedMark, nil, 0o644)
		return err2
	}
	if err == nil {
		os.Remove(part + removedMark)
	}
	return err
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

var partName = regexp.MustCompile(`^[0-9a-f]{32}\.part$`)

// orphanAge keeps away from a part file that is just being made.
const orphanAge = 10 * time.Minute

// cleanTemp deletes, before the downloads are opened, the part files left
// behind by downloads that were removed. A part file belongs to a download
// as long as its .part.json is there, readable or not.
func (e *Engine) cleanTemp() {
	list, err := os.ReadDir(e.set.TempDir)
	if err != nil {
		return
	}
	there := map[string]bool{}
	for _, f := range list {
		there[f.Name()] = true
	}
	n := 0
	for _, f := range list {
		name := f.Name()
		if !partName.MatchString(name) || !f.Type().IsRegular() || there[name+".json"] || there[name+".json.tmp"] {
			continue
		}
		if fi, err := f.Info(); err != nil || !there[name+removedMark] && time.Since(fi.ModTime()) < orphanAge {
			continue
		}
		if err := removeParts(filepath.Join(e.set.TempDir, name+".json")); err != nil {
			e.Logf("%v; it belongs to no download", err)
			continue
		}
		n++
	}
	if n > 0 {
		e.Logf("deleted %d part files left by removed downloads", n)
	}
	for name := range there { // notes with nothing beside them
		if part := strings.TrimSuffix(name, removedMark); part != name && partName.MatchString(part) && !there[part] {
			os.Remove(filepath.Join(e.set.TempDir, name))
		}
	}
}
