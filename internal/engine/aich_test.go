package engine

import (
	"bytes"
	"crypto/rand"
	"testing"

	"kmule/internal/ed2k"
)

// A part with one damaged block fails its check; with the block hashes
// only that block is given back for download.
func TestRepairPart(t *testing.T) {
	size := int64(ed2k.PartSize + 3*ed2k.BlockSize + 100)
	data := make([]byte, size)
	rand.Read(data)
	hash, hashset, aich, _, err := ed2k.HashReaderAICH(bytes.NewReader(data), nil)
	if err != nil {
		t.Fatal(err)
	}
	d := &Download{Hash: hash, Name: "x", Size: size, Hashset: hashset, AICH: &aich.Root, AICHTrusted: true}
	if err := openDownload(t.TempDir(), d); err != nil {
		t.Fatal(err)
	}
	defer d.close(true)
	damaged := append([]byte{}, data...)
	damaged[5*ed2k.BlockSize+17] ^= 1 // inside block 5 of part 0
	if err := d.write(0, damaged); err != nil {
		t.Fatal(err)
	}
	refs := d.reserve(nil, 1000, nil)
	var failed bool
	for _, r := range refs {
		if _, err := d.blockArrived(r); err != nil {
			failed = true
		}
	}
	if !failed || !d.isRecovering(0) || !d.Done[1] {
		t.Fatalf("part 0 should wait for recovery data, part 1 should be done: failed=%v", failed)
	}
	if got := d.reserve(nil, 10, nil); len(got) != 0 {
		t.Fatal("blocks handed out while the part waits for recovery data")
	}
	rec, err := aich.Recovery(size, 0, ed2k.AICHBlocks(data[:ed2k.PartSize]))
	if err != nil {
		t.Fatal(err)
	}
	blocks, err := ed2k.AICHVerifyRecovery(size, 0, aich.Root, rec)
	if err != nil {
		t.Fatal(err)
	}
	bad, total, ok := d.repair(0, blocks)
	if !ok || bad != 1 || total != 53 {
		t.Fatalf("repair: bad=%d total=%d ok=%v", bad, total, ok)
	}
	again := d.reserve(nil, 10, nil)
	if len(again) != 1 || again[0] != (blockRef{0, 5}) {
		t.Fatalf("only block 5 should be asked again, got %v", again)
	}
	rng := blockRange(size, 0, 5)
	d.write(rng.start, data[rng.start:rng.end])
	if ok, err := d.blockArrived(again[0]); !ok || err != nil || !d.allDone() {
		t.Fatalf("the repaired part should pass: %v %v", ok, err)
	}
	if d.Saved != ed2k.PartSize-ed2k.BlockSize {
		t.Fatalf("saved %d", d.Saved)
	}
}
