package ed2k

import (
	"crypto/sha1"
	"encoding/binary"
	"testing"
)

// fakeBlocks gives made-up block hashes for a file of the given size: the
// tree's shape depends only on sizes.
func fakeBlocks(size int64) [][]AICHHash {
	out := make([][]AICHHash, PartCount(size))
	for p := range out {
		n := (min(PartSize, size-int64(p)*PartSize) + BlockSize - 1) / BlockSize
		for b := int64(0); b < n; b++ {
			var seed [16]byte
			binary.LittleEndian.PutUint64(seed[:], uint64(p))
			binary.LittleEndian.PutUint64(seed[8:], uint64(b))
			out[p] = append(out[p], sha1.Sum(seed[:]))
		}
	}
	return out
}

func TestAICHRecovery(t *testing.T) {
	sizes := []int64{BlockSize + 1, 3 * BlockSize, PartSize - 1, PartSize, PartSize + 1, 2*PartSize + BlockSize + 5,
		7 * PartSize, 13*PartSize + 77, 100*PartSize + 12345, 5 << 30}
	for _, size := range sizes {
		blocks := fakeBlocks(size)
		set, err := NewAICHSet(size, blocks)
		if err != nil {
			t.Fatal(size, err)
		}
		seen := map[uint32]bool{}
		for part := 0; part < len(blocks); part++ {
			if !AICHRecoverable(size, part) {
				continue
			}
			data, err := set.Recovery(size, part, blocks[part])
			if err != nil {
				t.Fatal(size, part, err)
			}
			got, err := AICHVerifyRecovery(size, part, set.Root, data)
			if err != nil {
				t.Fatalf("size %d part %d: %v", size, part, err)
			}
			for i := range got {
				if got[i] != blocks[part][i] {
					t.Fatalf("size %d part %d: block %d differs", size, part, i)
				}
			}
			// Every block has its own place in the tree.
			n, ident, _ := aichPath(size, part)
			for _, id := range aichLeaves(n, ident, nil) {
				if seen[id] {
					t.Fatalf("size %d: place %d used twice", size, id)
				}
				seen[id] = true
			}
			// One changed byte anywhere is noticed.
			if part%7 == 0 {
				for _, at := range []int{len(data) / 3, len(data) - 10} {
					data[at] ^= 1
					if _, err := AICHVerifyRecovery(size, part, set.Root, data); err == nil {
						t.Fatalf("size %d part %d: changed data accepted", size, part)
					}
					data[at] ^= 1
				}
			}
		}
	}
}

func TestAICHBlocks(t *testing.T) {
	data := make([]byte, 2*BlockSize+100)
	for i := range data {
		data[i] = byte(i * 7)
	}
	var h AICHBlockHasher
	for off := 0; off < len(data); off += 4097 { // written in odd pieces
		h.Write(data[off:min(off+4097, len(data))])
	}
	got := h.Done()
	want := []AICHHash{sha1.Sum(data[:BlockSize]), sha1.Sum(data[BlockSize : 2*BlockSize]), sha1.Sum(data[2*BlockSize:])}
	if len(got) != 3 || got[0] != want[0] || got[1] != want[1] || got[2] != want[2] {
		t.Fatal("block hashes differ")
	}
	// A file of one block: its hash is the root.
	set, err := NewAICHSet(100, [][]AICHHash{{want[2]}})
	if err != nil || set.Root != want[2] {
		t.Fatal("single block file", err)
	}
	s := set.Root.String()
	back, err := ParseAICH(s)
	if err != nil || back != set.Root || len(s) != 32 {
		t.Fatal("base32", s, err)
	}
}
