package ed2k

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
)

// Protocol bytes that start every packet.
const (
	ProtoEdonkey = 0xE3
	ProtoEmule   = 0xC5
	ProtoPacked  = 0xD4
)

// MaxPacket bounds what is accepted from the network. The largest legitimate
// packets are data blocks and big search results.
const MaxPacket = 2 << 20

// Opcodes, client to server and back (protocol 0xE3).
const (
	OpLoginRequest  = 0x01
	OpOfferFiles    = 0x15
	OpSearchRequest = 0x16
	OpGetSources    = 0x19
	OpGetSrcObfu    = 0x23
	OpCallbackReqd  = 0x35
	OpServerList    = 0x32
	OpSearchResult  = 0x33
	OpServerStatus  = 0x34
	OpServerMessage = 0x38
	OpIDChange      = 0x40
	OpServerIdent   = 0x41
	OpFoundSources  = 0x42
	OpFoundSrcObfu  = 0x44
	OpReject        = 0x05
)

// Opcodes between clients (protocol 0xE3).
const (
	OpHello            = 0x01
	OpSendingPart      = 0x46
	OpRequestParts     = 0x47
	OpFileReqAnsNoFile = 0x48
	OpEndOfDownload    = 0x49
	OpHelloAnswer      = 0x4C
	OpSetReqFileID     = 0x4F
	OpFileStatus       = 0x50
	OpHashsetRequest   = 0x51
	OpHashsetAnswer    = 0x52
	OpStartUploadReq   = 0x54
	OpAcceptUploadReq  = 0x55
	OpCancelTransfer   = 0x56
	OpOutOfPartReqs    = 0x57
	OpRequestFilename  = 0x58
	OpReqFilenameAns   = 0x59
	OpQueueRank        = 0x5C
)

// Opcodes between clients (protocol 0xC5, eMule extensions).
const (
	OpEmuleInfo        = 0x01
	OpEmuleInfoAnswer  = 0x02
	OpCompressedPart   = 0x40
	OpQueueRanking     = 0x60
	OpCompressedPart64 = 0xA1
	OpSendingPart64    = 0xA2
	OpRequestParts64   = 0xA3
)

// Tag names used in hello and file descriptions.
const (
	TagName        = 0x01
	TagSize        = 0x02
	TagType        = 0x03
	TagVersion     = 0x11
	TagSources     = 0x15
	TagServerFlags = 0x20
	TagComplete    = 0x30
	TagSizeHi      = 0x3A
	TagUDPPorts    = 0xF9
	TagMiscOpts1   = 0xFA
	TagEmuleVer    = 0xFB
	TagMiscOpts2   = 0xFE
)

// Packet is one protocol message.
type Packet struct {
	Proto  byte
	Opcode byte
	Data   []byte
}

// ReadPacket reads one packet, inflating packed ones.
func ReadPacket(r io.Reader) (Packet, error) {
	var hdr [6]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		return Packet{}, err
	}
	p := Packet{Proto: hdr[0], Opcode: hdr[5]}
	size := binary.LittleEndian.Uint32(hdr[1:5])
	if p.Proto != ProtoEdonkey && p.Proto != ProtoEmule && p.Proto != ProtoPacked {
		return p, fmt.Errorf("unknown protocol byte 0x%02x", p.Proto)
	}
	if size == 0 || size > MaxPacket {
		return p, fmt.Errorf("packet size %d out of range", size)
	}
	p.Data = make([]byte, size-1)
	if _, err := io.ReadFull(r, p.Data); err != nil {
		return p, err
	}
	if p.Proto == ProtoPacked {
		zr, err := zlib.NewReader(bytes.NewReader(p.Data))
		if err != nil {
			return p, err
		}
		out, err := io.ReadAll(io.LimitReader(zr, MaxPacket+1))
		if err != nil {
			return p, err
		}
		if len(out) > MaxPacket {
			return p, errors.New("packed packet too large")
		}
		// Packed packets carry eMule opcodes between clients and eDonkey
		// opcodes from servers; the caller knows which side it talks to.
		p.Data = out
	}
	return p, nil
}

// Bytes encodes the packet for the wire.
func (p Packet) Bytes() []byte {
	out := make([]byte, 6+len(p.Data))
	out[0] = p.Proto
	binary.LittleEndian.PutUint32(out[1:], uint32(len(p.Data)+1))
	out[5] = p.Opcode
	copy(out[6:], p.Data)
	return out
}

// Writer builds packet payloads.
type Writer struct{ bytes.Buffer }

func (w *Writer) U8(v uint8)   { w.WriteByte(v) }
func (w *Writer) U16(v uint16) { w.Write(binary.LittleEndian.AppendUint16(nil, v)) }
func (w *Writer) U32(v uint32) { w.Write(binary.LittleEndian.AppendUint32(nil, v)) }
func (w *Writer) U64(v uint64) { w.Write(binary.LittleEndian.AppendUint64(nil, v)) }
func (w *Writer) Hash(h Hash)  { w.Write(h[:]) }
func (w *Writer) Str(s string) { w.U16(uint16(len(s))); w.WriteString(s) }

// TagStr and TagU32 write old-style tags with a one-byte name.
func (w *Writer) TagStr(name byte, v string) {
	w.U8(0x02)
	w.U16(1)
	w.U8(name)
	w.Str(v)
}
func (w *Writer) TagU32(name byte, v uint32) {
	w.U8(0x03)
	w.U16(1)
	w.U8(name)
	w.U32(v)
}

// Reader parses packet payloads. After any failed read Err is set and all
// further reads return zero values, so callers check Err once at the end.
type Reader struct {
	b   []byte
	Err error
}

func NewReader(b []byte) *Reader { return &Reader{b: b} }

func (r *Reader) take(n int) []byte {
	if r.Err != nil || n < 0 || len(r.b) < n {
		if r.Err == nil {
			r.Err = io.ErrUnexpectedEOF
		}
		return make([]byte, max(n, 0))
	}
	out := r.b[:n]
	r.b = r.b[n:]
	return out
}

func (r *Reader) Len() int           { return len(r.b) }
func (r *Reader) Rest() []byte       { return r.take(len(r.b)) }
func (r *Reader) U8() uint8          { return r.take(1)[0] }
func (r *Reader) U16() uint16        { return binary.LittleEndian.Uint16(r.take(2)) }
func (r *Reader) U32() uint32        { return binary.LittleEndian.Uint32(r.take(4)) }
func (r *Reader) U64() uint64        { return binary.LittleEndian.Uint64(r.take(8)) }
func (r *Reader) Bytes(n int) []byte { return r.take(n) }
func (r *Reader) Hash() (h Hash)     { copy(h[:], r.take(16)); return }
func (r *Reader) Str() string {
	n := int(r.U16())
	if n > len(r.b) {
		r.Err = io.ErrUnexpectedEOF
		return ""
	}
	return string(r.take(n))
}

// Tag is a decoded tag. Only the value kinds that matter are kept.
type Tag struct {
	ID    byte   // one-byte name, 0 when the name is a string
	Name  string // string name, when ID is 0
	Str   string
	Int   uint64
	IsStr bool
}

// Tag reads one tag in either the old or the compact format.
func (r *Reader) Tag() Tag {
	var t Tag
	typ := r.U8()
	if typ&0x80 != 0 {
		typ &= 0x7f
		t.ID = r.U8()
	} else {
		n := int(r.U16())
		if n == 1 {
			t.ID = r.U8()
		} else {
			t.Name = string(r.Bytes(min(n, len(r.b)+1)))
		}
	}
	switch {
	case typ == 0x01:
		r.Bytes(16)
	case typ == 0x02:
		t.Str, t.IsStr = r.Str(), true
	case typ == 0x03:
		t.Int = uint64(r.U32())
	case typ == 0x04:
		t.Int = uint64(math.Float32frombits(r.U32()))
	case typ == 0x05:
		t.Int = uint64(r.U8())
	case typ == 0x06:
		r.Bytes(int(r.U16())/8 + 1)
	case typ == 0x07:
		n := r.U32()
		if uint64(n) > uint64(len(r.b)) {
			r.Err = io.ErrUnexpectedEOF
			return t
		}
		r.Bytes(int(n))
	case typ == 0x08:
		t.Int = uint64(r.U16())
	case typ == 0x09:
		t.Int = uint64(r.U8())
	case typ == 0x0A:
		r.Bytes(int(r.U8()))
	case typ == 0x0B:
		t.Int = r.U64()
	case typ >= 0x11 && typ <= 0x20:
		t.Str, t.IsStr = string(r.Bytes(int(typ-0x10))), true
	default:
		if r.Err == nil {
			r.Err = fmt.Errorf("unknown tag type 0x%02x", typ)
		}
	}
	return t
}

// Tags reads a counted list of tags.
func (r *Reader) Tags() []Tag {
	n := r.U32()
	if uint64(n) > uint64(len(r.b)) { // every tag takes at least a byte
		r.Err = io.ErrUnexpectedEOF
		return nil
	}
	tags := make([]Tag, 0, n)
	for i := uint32(0); i < n && r.Err == nil; i++ {
		tags = append(tags, r.Tag())
	}
	return tags
}
