package ed2k

import (
	"crypto/sha1"
	"encoding/base32"
	"encoding/binary"
	"errors"
	"hash"
	"strings"
)

// AICH is eMule's second hash of a file: a tree of SHA-1 hashes that goes
// down to blocks of 180 KB. With the root from a source that can be
// trusted, a part that fails its check is repaired block by block instead
// of being downloaded again as a whole.
//
// The tree splits a file into parts and each part into blocks. A node
// with more than one piece gives the left child half of the pieces,
// rounded up when the node is itself a left child and down otherwise.

// AICHHash is one hash of the tree. In links and logs it is written in
// base32.
type AICHHash [sha1.Size]byte

var aichText = base32.StdEncoding.WithPadding(base32.NoPadding)

func (h AICHHash) String() string { return aichText.EncodeToString(h[:]) }

// ParseAICH reads a hash written in base32.
func ParseAICH(s string) (AICHHash, error) {
	var h AICHHash
	b, err := aichText.DecodeString(strings.ToUpper(s))
	if err != nil || len(b) != len(h) {
		return h, errors.New("not an AICH hash")
	}
	copy(h[:], b)
	return h, nil
}

type aichNode struct {
	size int64
	left bool
}

func aichRoot(size int64) aichNode { return aichNode{size, true} }

// unit is the size of the pieces the node is made of.
func (n aichNode) unit() int64 {
	if n.size <= PartSize {
		return BlockSize
	}
	return PartSize
}

func (n aichNode) split() (l, r aichNode) {
	u := n.unit()
	pieces := (n.size + u - 1) / u
	if n.left {
		pieces++
	}
	l = aichNode{pieces / 2 * u, true}
	return l, aichNode{n.size - l.size, false}
}

func aichPair(l, r AICHHash) AICHHash {
	var buf [2 * sha1.Size]byte
	copy(buf[:], l[:])
	copy(buf[sha1.Size:], r[:])
	return sha1.Sum(buf[:])
}

// combine gives the node's hash from the hashes of its pieces of the given
// size: blocks inside a part, parts above.
func (n aichNode) combine(pieces []AICHHash, unit int64) AICHHash {
	if n.size <= unit {
		return pieces[0]
	}
	l, r := n.split()
	k := int(l.size / unit)
	return aichPair(l.combine(pieces[:k], unit), r.combine(pieces[k:], unit))
}

// AICHSet is what is kept of a complete file's tree: the root and the hash
// of each part. The block hashes of a part are computed from the file
// when someone asks for them.
type AICHSet struct {
	Root  AICHHash   `json:"root"`
	Parts []AICHHash `json:"parts"`
}

// AICHBlockHasher collects the block hashes of one part as its data is
// written to it.
type AICHBlockHasher struct {
	h      hash.Hash
	n      int64
	Blocks []AICHHash
}

func (b *AICHBlockHasher) Write(p []byte) (int, error) {
	total := len(p)
	for len(p) > 0 {
		if b.h == nil {
			b.h = sha1.New()
		}
		k := int(min(int64(len(p)), BlockSize-b.n))
		b.h.Write(p[:k])
		b.n += int64(k)
		p = p[k:]
		if b.n == BlockSize {
			b.flush()
		}
	}
	return total, nil
}

func (b *AICHBlockHasher) flush() {
	var h AICHHash
	copy(h[:], b.h.Sum(nil))
	b.Blocks = append(b.Blocks, h)
	b.h, b.n = nil, 0
}

// Done returns the block hashes, the last block included when it is short.
func (b *AICHBlockHasher) Done() []AICHHash {
	if b.h != nil {
		b.flush()
	}
	return b.Blocks
}

// AICHBlocks hashes the blocks of one part's data.
func AICHBlocks(part []byte) []AICHHash {
	var b AICHBlockHasher
	b.Write(part)
	return b.Done()
}

// NewAICHSet builds the tree of a file from the block hashes of each part.
func NewAICHSet(size int64, blocks [][]AICHHash) (*AICHSet, error) {
	if size <= 0 || len(blocks) != PartCount(size) {
		return nil, errors.New("AICH: wrong number of parts")
	}
	for i, b := range blocks {
		if int64(len(b)) != (min(PartSize, size-int64(i)*PartSize)+BlockSize-1)/BlockSize {
			return nil, errors.New("AICH: wrong number of blocks")
		}
	}
	s := &AICHSet{Parts: make([]AICHHash, len(blocks))}
	var build func(n aichNode, first int) AICHHash
	build = func(n aichNode, first int) AICHHash {
		if n.size <= PartSize {
			s.Parts[first] = n.combine(blocks[first], BlockSize)
			return s.Parts[first]
		}
		l, r := n.split()
		return aichPair(build(l, first), build(r, first+int(l.size/PartSize)))
	}
	s.Root = build(aichRoot(size), 0)
	return s, nil
}

// aichPath walks from the root to a part. It returns the part's node and
// its place in the tree, and for each level above it the place of the
// node next to the path and whether that node is the left one.
type aichSide struct {
	ident        uint32
	left         bool
	first, count int // the parts the node covers
	node         aichNode
}

func aichPath(size int64, part int) (n aichNode, ident uint32, sides []aichSide) {
	n, ident = aichRoot(size), 1
	first := 0
	for n.size > PartSize {
		count := int((n.size + PartSize - 1) / PartSize)
		l, r := n.split()
		k := int(l.size / PartSize)
		if part < first+k {
			sides = append(sides, aichSide{ident << 1, false, first + k, count - k, r})
			n, ident = l, ident<<1|1
		} else {
			sides = append(sides, aichSide{ident<<1 | 1, true, first, k, l})
			n, ident, first = r, ident<<1, first+k
		}
	}
	return n, ident, sides
}

// aichLeaves lists the places of a node's blocks, left to right.
func aichLeaves(n aichNode, ident uint32, out []uint32) []uint32 {
	if n.size <= BlockSize {
		return append(out, ident)
	}
	l, r := n.split()
	return aichLeaves(r, ident<<1, aichLeaves(l, ident<<1|1, out))
}

// AICHRecoverable says whether recovery data exists for a part: not for
// files or last parts of a single block.
func AICHRecoverable(size int64, part int) bool {
	return part >= 0 && part < PartCount(size) && size-int64(part)*PartSize > BlockSize
}

// Recovery writes the recovery data of a part: the hashes next to the path
// from the root to the part, then the part's block hashes. Whoever holds
// the root can check all of it.
func (s *AICHSet) Recovery(size int64, part int, blocks []AICHHash) ([]byte, error) {
	if !AICHRecoverable(size, part) || len(s.Parts) != PartCount(size) {
		return nil, errors.New("AICH: no recovery data for this part")
	}
	n, ident, sides := aichPath(size, part)
	leaves := aichLeaves(n, ident, nil)
	if len(leaves) != len(blocks) {
		return nil, errors.New("AICH: wrong number of blocks")
	}
	wide := size > 4290048000 // large files, as eMule counts them, number the places with 32 bits
	var out []byte
	put := func(ident uint32, h AICHHash) {
		if wide {
			out = binary.LittleEndian.AppendUint32(out, ident)
		} else {
			out = binary.LittleEndian.AppendUint16(out, uint16(ident))
		}
		out = append(out, h[:]...)
	}
	if wide {
		out = binary.LittleEndian.AppendUint16(out, 0) // nothing in the 16-bit list
	}
	out = binary.LittleEndian.AppendUint16(out, uint16(len(sides)+len(leaves)))
	for _, sd := range sides {
		put(sd.ident, sd.node.combine(s.Parts[sd.first:sd.first+sd.count], PartSize))
	}
	for i, id := range leaves {
		put(id, blocks[i])
	}
	if !wide {
		out = binary.LittleEndian.AppendUint16(out, 0) // nothing in the 32-bit list
	}
	return out, nil
}

// AICHVerifyRecovery checks a part's recovery data against the file's
// root and returns the part's block hashes. Nothing in the data is
// believed unless the hashes add up to the root.
func AICHVerifyRecovery(size int64, part int, root AICHHash, data []byte) ([]AICHHash, error) {
	if !AICHRecoverable(size, part) {
		return nil, errors.New("AICH: no recovery data for this part")
	}
	bad := errors.New("AICH: malformed recovery data")
	got := map[uint32]AICHHash{}
	read := func(identSize int) error {
		if len(data) < 2 {
			return bad
		}
		count := int(binary.LittleEndian.Uint16(data))
		data = data[2:]
		if len(data) < count*(identSize+sha1.Size) {
			return bad
		}
		for i := 0; i < count; i++ {
			var id uint32
			if identSize == 2 {
				id = uint32(binary.LittleEndian.Uint16(data))
			} else {
				id = binary.LittleEndian.Uint32(data)
			}
			var h AICHHash
			copy(h[:], data[identSize:])
			got[id] = h
			data = data[identSize+sha1.Size:]
		}
		return nil
	}
	if err := read(2); err != nil {
		return nil, err
	}
	if len(data) >= 2 {
		if err := read(4); err != nil {
			return nil, err
		}
	}
	n, ident, sides := aichPath(size, part)
	ids := aichLeaves(n, ident, nil)
	blocks := make([]AICHHash, len(ids))
	for i, id := range ids {
		h, ok := got[id]
		if !ok {
			return nil, errors.New("AICH: recovery data lacks block hashes")
		}
		blocks[i] = h
	}
	h := n.combine(blocks, BlockSize)
	for i := len(sides) - 1; i >= 0; i-- {
		other, ok := got[sides[i].ident]
		if !ok {
			return nil, errors.New("AICH: recovery data lacks tree hashes")
		}
		if sides[i].left {
			h = aichPair(other, h)
		} else {
			h = aichPair(h, other)
		}
	}
	if h != root {
		return nil, errors.New("AICH: recovery data does not match the file's hash")
	}
	return blocks, nil
}
