package engine

import (
	"encoding/json"
	"os"
	"testing"

	"kmule/internal/ed2k"
)

// Blocks received of a part that is not finished survive a restart.
func TestBlocksSurviveRestart(t *testing.T) {
	dir := t.TempDir()
	size := int64(ed2k.PartSize + 500000)
	d := &Download{Hash: ed2k.Hash{1}, Name: "a", Size: size, Hashset: make([]ed2k.Hash, 3)}
	if err := openDownload(dir, d); err != nil {
		t.Fatal(err)
	}
	refs := d.reserve(nil, 5, nil)
	if len(refs) != 5 {
		t.Fatalf("reserved %d blocks", len(refs))
	}
	for _, r := range refs[:3] { // two stay requested: they must be free again later
		rg := blockRange(size, r.part, r.block)
		if err := d.write(rg.start, make([]byte, rg.len())); err != nil {
			t.Fatal(err)
		}
		if _, err := d.blockArrived(r); err != nil {
			t.Fatal(err)
		}
	}
	want := d.progress()
	if want != 3*ed2k.BlockSize {
		t.Fatalf("progress %d", want)
	}
	d.mu.Lock()
	d.save()
	d.mu.Unlock()
	d.close(false)

	b, err := os.ReadFile(d.metaPath)
	if err != nil {
		t.Fatal(err)
	}
	again := &Download{}
	if err := json.Unmarshal(b, again); err != nil {
		t.Fatal(err)
	}
	if err := openDownload(dir, again); err != nil {
		t.Fatal(err)
	}
	defer again.close(false)
	if got := again.progress(); got != want {
		t.Fatalf("after the restart %d bytes are known, %d were received", got, want)
	}
	next := again.reserve(nil, 1, nil)
	if len(next) != 1 || next[0] != refs[3] {
		t.Fatalf("next block handed out is %v, want %v", next, refs[3])
	}
}
