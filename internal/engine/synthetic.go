package engine

import (
	"fmt"
	"math/rand"
	"time"

	"kmule/internal/ed2k"
)

// SyntheticLoad fills the engine with made-up downloads and sources, and
// SyntheticTick makes some of them change. They exist for cmd/kmule-loadtest,
// which measures how the interface holds up under thousands of downloads;
// nothing else calls them and no data is written to the temp folder.
func (e *Engine) SyntheticLoad(downloads, sourcesEach int) {
	rng := rand.New(rand.NewSource(1))
	states := []string{srcQueued, srcQueued, srcQueued, srcQueued, srcNew, srcFailed, srcQueueFull, srcNoParts, srcTransferring}
	soft := []string{"eMule 0.50a", "eMule 0.72a", "aMule 3.2.0", "eMule 0.50a [MorphXT 12.7]", "KMule 0.1.0", "MLDonkey 3.1.7"}
	kinds := []string{"mkv", "iso", "flac", "zip", "pdf", "mp4"}
	never := time.Now().Add(1000 * time.Hour)
	e.mu.Lock()
	defer e.mu.Unlock()
	for i := 0; i < downloads; i++ {
		d := &Download{Name: fmt.Sprintf("Synthetic.File.%05d.%s", i, kinds[i%len(kinds)]), Size: 50<<20 + rng.Int63n(4<<30),
			Added: time.Now().Add(-time.Duration(i) * time.Minute), Paused: i%17 == 0, Category: []string{"", "", "Film", "Linux", "Music"}[i%5],
			Priority: []string{"", "", "", "high", "low"}[i%5], sources: map[string]*source{}, blocks: map[int][]uint8{}}
		rng.Read(d.Hash[:])
		parts := ed2k.PartCount(d.Size)
		d.Done = make([]bool, parts)
		for p := range d.Done {
			d.Done[p] = rng.Intn(3) == 0
		}
		for s := 0; s < sourcesEach; s++ {
			src := &source{addr: fmt.Sprintf("%d.%d.%d.%d:4662", 11+rng.Intn(180), rng.Intn(256), rng.Intn(256), 1+rng.Intn(254)),
				origin: []string{"server", "kad"}[s%2], state: states[rng.Intn(len(states))], name: fmt.Sprintf("user%d", rng.Intn(1e6)),
				software: soft[rng.Intn(len(soft))], obf: s%3 != 0, nextTry: never, busy: true}
			if src.state == srcQueued {
				src.rank = 1 + rng.Intn(3000)
			}
			if s%4 == 0 {
				src.full = true
			} else {
				src.parts = make([]bool, parts)
				for p := range src.parts {
					src.parts[p] = rng.Intn(2) == 0
				}
			}
			d.sources[src.addr] = src
		}
		e.downloads[d.Hash] = d
	}
}

// SyntheticTick changes about one download in twenty, as a busy second would.
func (e *Engine) SyntheticTick() {
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, d := range e.downloads {
		if rand.Intn(20) != 0 {
			continue
		}
		d.mu.Lock()
		d.speed = rand.Int63n(900 << 10)
		for _, s := range d.sources {
			if s.state == srcQueued && s.rank > 1 {
				s.rank--
			}
		}
		d.mu.Unlock()
	}
}
