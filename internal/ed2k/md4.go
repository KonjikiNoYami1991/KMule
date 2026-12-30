// Package ed2k implements the wire formats of the eDonkey2000 network:
// hashes, links, packets and tags.
package ed2k

import (
	"encoding/binary"
	"hash"
	"math/bits"
)

// MD4 (RFC 1320). The eD2K network identifies files by MD4, so it is needed
// for compatibility only; it is not used for anything security related.
type md4 struct {
	s   [4]uint32
	buf [64]byte
	n   int
	len uint64
}

// NewMD4 returns a new MD4 hash.
func NewMD4() hash.Hash { d := &md4{}; d.Reset(); return d }

func (d *md4) Reset() {
	d.s = [4]uint32{0x67452301, 0xefcdab89, 0x98badcfe, 0x10325476}
	d.n, d.len = 0, 0
}
func (d *md4) Size() int      { return 16 }
func (d *md4) BlockSize() int { return 64 }

func (d *md4) Write(p []byte) (int, error) {
	total := len(p)
	d.len += uint64(total)
	if d.n > 0 {
		c := copy(d.buf[d.n:], p)
		d.n += c
		p = p[c:]
		if d.n == 64 {
			d.block(d.buf[:])
			d.n = 0
		}
	}
	for len(p) >= 64 {
		d.block(p[:64])
		p = p[64:]
	}
	if len(p) > 0 {
		d.n = copy(d.buf[:], p)
	}
	return total, nil
}

func (d *md4) Sum(in []byte) []byte {
	c := *d
	var pad [72]byte
	pad[0] = 0x80
	padLen := 56 - int(c.len%64)
	if padLen <= 0 {
		padLen += 64
	}
	bitLen := c.len << 3
	binary.LittleEndian.PutUint64(pad[padLen:], bitLen)
	c.Write(pad[:padLen+8])
	var out [16]byte
	for i, v := range c.s {
		binary.LittleEndian.PutUint32(out[i*4:], v)
	}
	return append(in, out[:]...)
}

var md4Shift = [3][4]int{{3, 7, 11, 19}, {3, 5, 9, 13}, {3, 9, 11, 15}}
var md4Idx2 = [16]int{0, 4, 8, 12, 1, 5, 9, 13, 2, 6, 10, 14, 3, 7, 11, 15}
var md4Idx3 = [16]int{0, 8, 4, 12, 2, 10, 6, 14, 1, 9, 5, 13, 3, 11, 7, 15}

func (d *md4) block(p []byte) {
	var x [16]uint32
	for i := range x {
		x[i] = binary.LittleEndian.Uint32(p[i*4:])
	}
	a, b, c, dd := d.s[0], d.s[1], d.s[2], d.s[3]
	for i := 0; i < 16; i++ {
		f := (b & c) | (^b & dd)
		a, b, c, dd = dd, bits.RotateLeft32(a+f+x[i], md4Shift[0][i%4]), b, c
	}
	for i := 0; i < 16; i++ {
		g := (b & c) | (b & dd) | (c & dd)
		a, b, c, dd = dd, bits.RotateLeft32(a+g+x[md4Idx2[i]]+0x5a827999, md4Shift[1][i%4]), b, c
	}
	for i := 0; i < 16; i++ {
		h := b ^ c ^ dd
		a, b, c, dd = dd, bits.RotateLeft32(a+h+x[md4Idx3[i]]+0x6ed9eba1, md4Shift[2][i%4]), b, c
	}
	d.s[0] += a
	d.s[1] += b
	d.s[2] += c
	d.s[3] += dd
}

// MD4Sum is the MD4 hash of b.
func MD4Sum(b []byte) (h Hash) {
	d := NewMD4()
	d.Write(b)
	copy(h[:], d.Sum(nil))
	return
}
