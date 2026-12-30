// Package kad is a Kademlia node for the eMule Kad network (Kad2): it keeps
// a table of contacts, looks nodes up, finds and publishes the sources of
// files, and searches and publishes keywords.
package kad

import (
	"bytes"
	"encoding/binary"
	"math/bits"
	"net"

	"kmule/internal/ed2k"
)

// ID is a 128-bit Kad identifier in the order it has on the wire: four
// 32-bit little-endian words, most significant word first.
type ID [16]byte

// swap4 reverses each group of four bytes, which turns the wire order into
// plain big-endian and back.
func swap4(b [16]byte) (out [16]byte) {
	for i := 0; i < 16; i += 4 {
		out[i], out[i+1], out[i+2], out[i+3] = b[i+3], b[i+2], b[i+1], b[i]
	}
	return
}

// FromHash turns an MD4 hash (a file hash, a user hash, a keyword hash)
// into the ID that Kad uses for it.
func FromHash(h ed2k.Hash) ID { return ID(swap4(h)) }

// Hash is the reverse of FromHash.
func (id ID) Hash() ed2k.Hash { return ed2k.Hash(swap4(id)) }

func (id ID) IsZero() bool { return id == ID{} }

// distance is the XOR of two IDs as a big-endian number.
func distance(a, b ID) (d [16]byte) {
	x, y := swap4(a), swap4(b)
	for i := range d {
		d[i] = x[i] ^ y[i]
	}
	return
}

func closer(a, b [16]byte) bool { return bytes.Compare(a[:], b[:]) < 0 }

// bucketOf is the number of leading bits two IDs share, 0 to 128.
func bucketOf(d [16]byte) int {
	for i, v := range d {
		if v != 0 {
			return i*8 + bits.LeadingZeros8(v)
		}
	}
	return 128
}

// tolerance is how far from a target a node may be and still store or
// answer for it: the top eight bits must match.
func inTolerance(d [16]byte) bool { return binary.BigEndian.Uint32(d[:4]) <= 1<<24 }

// Kad writes IPv4 addresses as a host-order number, so the bytes on the
// wire are the address backwards.
func putIP(w *ed2k.Writer, ip net.IP) { w.Write([]byte{ip[3], ip[2], ip[1], ip[0]}) }

func getIP(r *ed2k.Reader) net.IP {
	b := r.Bytes(4)
	return net.IPv4(b[3], b[2], b[1], b[0]).To4()
}

func ipNumber(ip net.IP) uint32 { return binary.BigEndian.Uint32(ip.To4()) }

func ipFromNumber(n uint32) net.IP {
	return net.IPv4(byte(n>>24), byte(n>>16), byte(n>>8), byte(n)).To4()
}
