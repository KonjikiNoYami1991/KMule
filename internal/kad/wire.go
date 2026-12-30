package kad

import (
	"bytes"
	"compress/zlib"
	"crypto/md5"
	"crypto/rand"
	"crypto/rc4"
	"encoding/binary"
	"errors"
	"io"
	"net"

	"kmule/internal/ed2k"
)

// Protocol bytes and opcodes.
const (
	protoKad       = 0xE4
	protoKadPacked = 0xE5
	protoClient    = 0xC5 // the emule protocol, for packets between clients

	opBootstrapReq  = 0x01
	opBootstrapRes  = 0x09
	opHelloReq      = 0x11
	opHelloRes      = 0x19
	opReq           = 0x21
	opHelloResAck   = 0x22
	opRes           = 0x29
	opSearchKeyReq  = 0x33
	opSearchSrcReq  = 0x34
	opSearchRes     = 0x3B
	opPublishKeyReq = 0x43
	opPublishSrcReq = 0x44
	opPublishRes    = 0x4B
	opPublishResAck = 0x4C
	opFirewalledReq = 0x50
	opFindBuddyReq  = 0x51
	opCallbackReq   = 0x52
	opFirewalled2   = 0x53
	opFirewalledRes = 0x58
	opFirewalledAck = 0x59
	opFindBuddyRes  = 0x5A
	opPing          = 0x60
	opPong          = 0x61

	version = 8 // the Kad version we speak (eMule 0.49b)

	findValue = 0x02 // contacts wanted per answer when searching
	findStore = 0x04 // when publishing
	findNode  = 0x0B // when looking for nodes
)

// Tag names.
const (
	tagFileName   = "\x01"
	tagFileSize   = "\x02"
	tagSources    = "\x15"
	tagEncryption = "\xF3"
	tagMiscOpts   = "\xF2"
	tagBuddyHash  = "\xF8"
	tagServerPort = "\xFA" // UDP port of a firewalled source's buddy
	tagServerIP   = "\xFB" // address of that buddy
	tagSourceUDP  = "\xFC"
	tagSourcePort = "\xFD"
	tagSourceIP   = "\xFE"
	tagSourceType = "\xFF"
)

// Tag is one named value of a Kad entry.
type Tag struct {
	Name  string
	Str   string
	Int   uint64
	IsStr bool
	raw   []byte // types we carry along without understanding them
	typ   byte
}

func intTag(name string, v uint64) Tag { return Tag{Name: name, Int: v} }
func strTag(name, v string) Tag        { return Tag{Name: name, Str: v, IsStr: true} }

func writeTags(w *ed2k.Writer, tags []Tag) {
	w.U8(uint8(len(tags)))
	for _, t := range tags {
		switch {
		case t.raw != nil:
			w.U8(t.typ)
			w.Str(t.Name)
			w.Write(t.raw)
		case t.IsStr:
			w.U8(0x02)
			w.Str(t.Name)
			w.Str(t.Str)
		case t.Int > 0xFFFFFFFF:
			w.U8(0x0B)
			w.Str(t.Name)
			w.U64(t.Int)
		case t.Int > 0xFFFF:
			w.U8(0x03)
			w.Str(t.Name)
			w.U32(uint32(t.Int))
		case t.Int > 0xFF:
			w.U8(0x08)
			w.Str(t.Name)
			w.U16(uint16(t.Int))
		default:
			w.U8(0x09)
			w.Str(t.Name)
			w.U8(uint8(t.Int))
		}
	}
}

func readTags(r *ed2k.Reader) []Tag {
	n := int(r.U8())
	tags := make([]Tag, 0, n)
	for i := 0; i < n && r.Err == nil; i++ {
		typ := r.U8()
		t := Tag{Name: r.Str(), typ: typ}
		switch typ {
		case 0x01:
			t.raw = append([]byte{}, r.Bytes(16)...)
		case 0x02:
			t.Str, t.IsStr = r.Str(), true
		case 0x03:
			t.Int = uint64(r.U32())
		case 0x04:
			t.raw = append([]byte{}, r.Bytes(4)...)
		case 0x05:
			t.raw = append([]byte{}, r.Bytes(1)...)
		case 0x07: // a short blob: one length byte
			n := r.U8()
			t.raw = append([]byte{n}, r.Bytes(int(n))...)
		case 0x08:
			t.Int = uint64(r.U16())
		case 0x09:
			t.Int = uint64(r.U8())
		case 0x0B:
			t.Int = r.U64()
		default:
			r.Err = errors.New("unknown tag type")
		}
		if r.Err == nil {
			tags = append(tags, t)
		}
	}
	return tags
}

func tagInt(tags []Tag, name string) uint64 {
	for _, t := range tags {
		if t.Name == name && !t.IsStr && t.raw == nil {
			return t.Int
		}
	}
	return 0
}

func tagStr(tags []Tag, name string) string {
	for _, t := range tags {
		if t.Name == name && t.IsStr {
			return t.Str
		}
	}
	return ""
}

// --- obfuscation of UDP packets ---

const magicUDP = 0x395F2EC1

func isPlainMarker(b byte) bool {
	switch b {
	case 0xC5, 0xE4, 0xE5, 0xA3, 0xB2, 0xD4:
		return true
	}
	return false
}

func udpCipher(key []byte) *rc4.Cipher {
	sum := md5.Sum(key)
	c, _ := rc4.NewCipher(sum[:])
	return c
}

// encrypt wraps a Kad packet. With the receiver's ID the key comes from
// that ID; without it, from the verify key the receiver gave us earlier.
func encrypt(packet []byte, target ID, receiverKey, senderKey uint32) []byte {
	var head [3]byte
	rand.Read(head[:])
	var key []byte
	if !target.IsZero() {
		key = append(target[:], head[1:3]...)
		head[0] &= 0xFC // marker bits 00: keyed by Kad ID
	} else {
		key = append(binary.LittleEndian.AppendUint32(nil, receiverKey), head[1:3]...)
		head[0] = head[0]&0xFC | 0x02 // marker bits 10: keyed by verify key
	}
	for isPlainMarker(head[0]) {
		head[0] += 4 // keeps the marker bits
	}
	body := binary.LittleEndian.AppendUint32(nil, magicUDP)
	body = append(body, 0) // no padding
	body = binary.LittleEndian.AppendUint32(body, receiverKey)
	body = binary.LittleEndian.AppendUint32(body, senderKey)
	body = append(body, packet...)
	udpCipher(key).XORKeyStream(body, body)
	return append(head[:], body...)
}

// decrypt undoes encrypt. It returns the packet and the two verify keys;
// a plain packet comes back as it is with both keys zero.
func decrypt(b []byte, own ID, ownVerifyKey uint32) (packet []byte, receiverKey, senderKey uint32, ok bool) {
	if len(b) < 2 {
		return nil, 0, 0, false
	}
	if isPlainMarker(b[0]) {
		return b, 0, 0, true
	}
	if len(b) < 3+4+1+8+2 {
		return nil, 0, 0, false
	}
	keys := [][]byte{
		append(append([]byte{}, own[:]...), b[1:3]...),
		append(binary.LittleEndian.AppendUint32(nil, ownVerifyKey), b[1:3]...),
	}
	if b[0]&0x03 == 2 {
		keys[0], keys[1] = keys[1], keys[0]
	}
	for _, key := range keys {
		c := udpCipher(key)
		out := make([]byte, len(b)-3)
		c.XORKeyStream(out, b[3:])
		if binary.LittleEndian.Uint32(out) != magicUDP {
			continue
		}
		pad := int(out[4])
		if len(out) < 5+pad+8+2 {
			return nil, 0, 0, false
		}
		out = out[5+pad:]
		return out[8:], binary.LittleEndian.Uint32(out), binary.LittleEndian.Uint32(out[4:]), true
	}
	return nil, 0, 0, false
}

// unpack returns opcode and payload of a decrypted Kad packet.
func unpack(b []byte) (opcode byte, data []byte, err error) {
	if len(b) < 2 {
		return 0, nil, errors.New("short packet")
	}
	switch b[0] {
	case protoKad:
		return b[1], b[2:], nil
	case protoKadPacked:
		zr, err := zlib.NewReader(bytes.NewReader(b[2:]))
		if err != nil {
			return 0, nil, err
		}
		out, err := io.ReadAll(io.LimitReader(zr, 256*1024))
		return b[1], out, err
	}
	return 0, nil, errors.New("not a Kad packet")
}

// Packets between clients (not Kad ones) share the socket. Obfuscated, they
// are keyed by the receiver's user hash and the sender's public address.
const magicClientUDP = 91

func clientKey(userHash ed2k.Hash, senderIP net.IP, random []byte) []byte {
	key := append([]byte{}, userHash[:]...)
	key = append(key, senderIP.To4()...)
	key = append(key, magicClientUDP)
	return append(key, random...)
}

// decryptClient undoes the obfuscation of a packet a client sent to us.
func decryptClient(b []byte, own ed2k.Hash, senderIP net.IP) ([]byte, bool) {
	if len(b) < 3+4+1+2 || senderIP.To4() == nil {
		return nil, false
	}
	out := make([]byte, len(b)-3)
	udpCipher(clientKey(own, senderIP, b[1:3])).XORKeyStream(out, b[3:])
	if binary.LittleEndian.Uint32(out) != magicUDP {
		return nil, false
	}
	pad := int(out[4])
	if len(out) < 5+pad+2 {
		return nil, false
	}
	return out[5+pad:], true
}

// encryptClient obfuscates a packet for the client with the given user
// hash. ownIP is our public address, as that client sees it.
func encryptClient(packet []byte, peer ed2k.Hash, ownIP net.IP) []byte {
	var head [3]byte
	rand.Read(head[:])
	head[0] |= 0x01 // marker bit: a client packet, not a Kad one
	for isPlainMarker(head[0]) {
		head[0] += 2 // keeps the marker bit
	}
	body := binary.LittleEndian.AppendUint32(nil, magicUDP)
	body = append(body, 0) // no padding
	body = append(body, packet...)
	udpCipher(clientKey(peer, ownIP, head[1:3])).XORKeyStream(body, body)
	return append(head[:], body...)
}
