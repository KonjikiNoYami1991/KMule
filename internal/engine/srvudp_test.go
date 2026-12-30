package engine

import (
	"testing"

	"kmule/internal/ed2k"
	"kmule/internal/ipfilter"
)

func TestSourceRequestShapes(t *testing.T) {
	small := &Download{Hash: ed2k.Hash{1}, Size: 1000}
	big := &Download{Hash: ed2k.Hash{2}, Size: 5 << 30}
	files := []*Download{small, big}

	// A server we know nothing of gets one file per request.
	op, data := sourceRequest(files, 0, 0)
	if op != opGlobGetSources || len(data) != 16 {
		t.Fatalf("plain request: op %x, %d bytes", op, len(data))
	}
	if _, data = sourceRequest(files, 0, 1); ed2k.Hash(data) != big.Hash {
		t.Fatal("the offset does not move on to the next file")
	}
	// Several files in one request.
	if op, data = sourceRequest(files, srvUDPGetSources, 0); op != opGlobGetSources || len(data) != 32 {
		t.Fatalf("multi request: op %x, %d bytes", op, len(data))
	}
	// With sizes: 20 bytes for a small file, 28 for a large one, which only
	// a server that knows large files is asked about.
	if op, data = sourceRequest(files, srvUDPGetSources2, 0); op != opGlobGetSources2 || len(data) != 20 {
		t.Fatalf("sized request: op %x, %d bytes", op, len(data))
	}
	if _, data = sourceRequest(files, srvUDPGetSources2|srvUDPLargeFiles, 0); len(data) != 48 {
		t.Fatalf("sized request with a large file: %d bytes", len(data))
	}
	// Many files never overflow a datagram.
	var many []*Download
	for i := 0; i < 200; i++ {
		many = append(many, &Download{Hash: ed2k.Hash{byte(i)}, Size: 5 << 30})
	}
	if _, data = sourceRequest(many, srvUDPGetSources2|srvUDPLargeFiles, 0); len(data) > srvUDPMaxData {
		t.Fatalf("request of %d bytes", len(data))
	}
}

func TestGlobalSourcesSeveralLists(t *testing.T) {
	e := &Engine{downloads: map[ed2k.Hash]*Download{}, ipf: &ipfilter.Filter{}}
	e.set.AllowLAN = true
	a := &Download{Hash: ed2k.Hash{0xA}, sources: map[string]*source{}}
	b := &Download{Hash: ed2k.Hash{0xB}, sources: map[string]*source{}}
	e.downloads[a.Hash], e.downloads[b.Hash] = a, b
	var w ed2k.Writer
	w.Hash(a.Hash)
	w.U8(2)
	w.U32(0x0A00120B) // 11.18.0.10, a High ID
	w.U16(4662)
	w.U32(1234) // a Low ID from a server we are not on: useless
	w.U16(4662)
	w.U8(ed2k.ProtoEdonkey) // a second list in the same datagram
	w.U8(opGlobFoundSrc)
	w.Hash(b.Hash)
	w.U8(1)
	w.U32(0x0B00120B)
	w.U16(4663)
	e.onGlobalSources(ed2k.NewReader(w.Bytes()))
	if len(a.sources) != 1 || a.sources["11.18.0.10:4662"] == nil {
		t.Fatalf("first list: %v", a.sources)
	}
	if len(b.sources) != 1 || b.sources["11.18.0.11:4663"] == nil {
		t.Fatalf("second list: %v", b.sources)
	}
	// A cut-off datagram adds nothing and does not panic.
	e.onGlobalSources(ed2k.NewReader(w.Bytes()[:20]))
}
