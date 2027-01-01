package engine

import (
	"bytes"
	"compress/zlib"
	"io"
	"path"
	"strings"

	"kmule/internal/ed2k"
)

// Blocks can travel compressed. The sender packs a whole requested block
// as one zlib stream and sends it in pieces; every piece names the start
// of the block and the size of the packed stream. It only does so when
// packing made the block smaller.

const (
	opCompressedPart   = 0x40 // emule protocol: hash, start (32 bit), packed size, data
	opCompressedPart64 = 0xA1 // the same with a 64-bit start
)

// onCompressed collects the pieces of a packed block and, once the stream
// is whole, unpacks it and hands it on like plain data.
func (p *peer) onCompressed(h ed2k.Hash, start int64, size int, piece []byte) error {
	if p.dl == nil || !p.active || h != p.dl.Hash || len(piece) == 0 {
		return errProtocol
	}
	if p.yielded() {
		return errProtocol
	}
	for _, pb := range p.pending {
		if pb.rng.start != start || pb.got != 0 {
			continue
		}
		// A packed block is smaller than the block, or it would have come plain.
		if size <= 0 || int64(size) > pb.rng.len()+1024 || len(pb.zbuf)+len(piece) > size {
			return errProtocol
		}
		pb.zbuf = append(pb.zbuf, piece...)
		if len(pb.zbuf) < size {
			return nil
		}
		zr, err := zlib.NewReader(bytes.NewReader(pb.zbuf))
		if err != nil {
			return errProtocol
		}
		data, err := io.ReadAll(io.LimitReader(zr, pb.rng.len()+1))
		pb.zbuf = nil
		if err != nil || int64(len(data)) != pb.rng.len() {
			return errProtocol
		}
		return p.onData(h, start, start+int64(len(data)), data)
	}
	return nil // not a block we wait for
}

// packed are the kinds of file that do not get smaller, so that trying
// would only cost processor time.
var packed = map[string]bool{}

func init() {
	for _, ext := range strings.Fields("zip rar 7z gz bz2 xz zst tgz ace cab cbz cbr jar apk mp3 mp4 m4a m4v aac ogg ogm opus flac wma wmv avi mkv mov webm mpg mpeg ts flv jpg jpeg png gif webp heic") {
		packed["."+ext] = true
	}
}

// compressBlock packs a block for a peer, or returns nil when it would not
// get smaller.
func compressBlock(name string, data []byte) []byte {
	if packed[strings.ToLower(path.Ext(name))] || len(data) < 1024 {
		return nil
	}
	var buf bytes.Buffer
	zw := zlib.NewWriter(&buf)
	zw.Write(data)
	zw.Close()
	if buf.Len() >= len(data) {
		return nil
	}
	return buf.Bytes()
}
