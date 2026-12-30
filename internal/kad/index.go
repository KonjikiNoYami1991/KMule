package kad

import (
	"sync"
	"time"
)

const (
	sourceLife     = 5 * time.Hour
	keywordLife    = 24 * time.Hour
	maxSources     = 1000  // per file
	maxPerKeyword  = 5000  // files per keyword
	maxIndexTotal  = 60000 // entries in all
	searchPacketMx = 1200  // rough size of a results packet
)

// entry is something another node asked us to remember.
type entry struct {
	id      ID // the source's ID, or the file's ID for a keyword
	tags    []Tag
	size    uint64
	expires time.Time
}

// index holds what the network stores on this node: who has which file,
// and which files match which keyword.
type index struct {
	mu    sync.Mutex
	src   map[ID]map[ID]entry
	key   map[ID]map[ID]entry
	total int
}

func newIndex() *index { return &index{src: map[ID]map[ID]entry{}, key: map[ID]map[ID]entry{}} }

func (x *index) size() int {
	x.mu.Lock()
	defer x.mu.Unlock()
	return x.total
}

func (x *index) put(m map[ID]map[ID]entry, key, id ID, e entry, max int) (load byte, ok bool) {
	x.mu.Lock()
	defer x.mu.Unlock()
	set := m[key]
	if set == nil {
		set = map[ID]entry{}
		m[key] = set
	}
	if _, known := set[id]; !known {
		if len(set) >= max || x.total >= maxIndexTotal {
			return 100, false
		}
		x.total++
	}
	set[id] = e
	return byte(len(set) * 100 / max), true
}

func (x *index) addSource(file, source ID, tags []Tag, size uint64) (byte, bool) {
	return x.put(x.src, file, source, entry{id: source, tags: tags, size: size, expires: time.Now().Add(sourceLife)}, maxSources)
}

func (x *index) addKeyword(key, file ID, tags []Tag) (byte, bool) {
	return x.put(x.key, key, file, entry{id: file, tags: tags, expires: time.Now().Add(keywordLife)}, maxPerKeyword)
}

func (x *index) sources(file ID, size uint64) []entry {
	x.mu.Lock()
	defer x.mu.Unlock()
	var out []entry
	for _, e := range x.src[file] {
		if size == 0 || e.size == 0 || e.size == size {
			out = append(out, e)
		}
	}
	return out
}

func (x *index) keywords(key ID) []entry {
	x.mu.Lock()
	defer x.mu.Unlock()
	out := make([]entry, 0, len(x.key[key]))
	for _, e := range x.key[key] {
		out = append(out, e)
	}
	return out
}

func (x *index) expire() {
	x.mu.Lock()
	defer x.mu.Unlock()
	now := time.Now()
	for _, m := range []map[ID]map[ID]entry{x.src, x.key} {
		for k, set := range m {
			for id, e := range set {
				if now.After(e.expires) {
					delete(set, id)
					x.total--
				}
			}
			if len(set) == 0 {
				delete(m, k)
			}
		}
	}
}
