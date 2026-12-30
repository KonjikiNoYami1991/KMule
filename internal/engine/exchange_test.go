package engine

import (
	"testing"

	"kmule/internal/ed2k"
	"kmule/internal/ipfilter"
)

func TestSourceExchangeIDs(t *testing.T) {
	// 11.0.0.13:4662 as aMule writes it: hybrid 0x0B00000D, eD2K 0x0D00000B.
	if addr, ok := sxAddr(0x0B00000D, 4662, true); !ok || addr != "11.0.0.13:4662" {
		t.Fatalf("hybrid: %q %v", addr, ok)
	}
	if addr, ok := sxAddr(0x0D00000B, 4662, false); !ok || addr != "11.0.0.13:4662" {
		t.Fatalf("ed2k order: %q %v", addr, ok)
	}
	if _, ok := sxAddr(1001, 4662, true); ok {
		t.Fatal("a Low ID must not become an address")
	}
	for _, hybrid := range []bool{true, false} {
		id, port, ok := sxID("203.0.113.7:4662", hybrid)
		if addr, ok2 := sxAddr(id, port, hybrid); !ok || !ok2 || addr != "203.0.113.7:4662" {
			t.Fatalf("round trip (hybrid %v): %q", hybrid, addr)
		}
	}
	if sxEntrySize(1) != 12 || sxEntrySize(3) != 28 || sxEntrySize(4) != 29 {
		t.Fatal("entry sizes")
	}
}

func TestSourceExchangeAnswer(t *testing.T) {
	e := &Engine{downloads: map[ed2k.Hash]*Download{}}
	e.set.AllowLAN = true
	d := &Download{Hash: ed2k.Hash{1}, Size: 1000, sources: map[string]*source{}}
	e.downloads[d.Hash] = d
	e.ipf = &ipfilter.Filter{}
	p := &peer{e: e, dl: d, src: &source{}, ip: "198.18.0.1", port: 4662}
	var w ed2k.Writer
	w.U8(4)
	w.Hash(d.Hash)
	w.U16(2)
	w.U32(0xC6120005) // 198.18.0.5, hybrid
	w.U16(4662)
	w.U32(0)
	w.U16(0)
	w.Hash(ed2k.Hash{9})
	w.U8(0x03)
	w.U32(1001) // Low ID: skipped
	w.U16(4662)
	w.U32(0)
	w.U16(0)
	w.Hash(ed2k.Hash{8})
	w.U8(0)
	p.onSourceAnswer(ed2k.NewReader(w.Bytes()), true)
	s := d.sources["198.18.0.5:4662"]
	if len(d.sources) != 1 || s == nil || s.origin != "exchange" || s.crypt != 3 || s.userHash != (ed2k.Hash{9}) {
		t.Fatalf("sources after the answer: %+v", d.sources)
	}
	// A packet whose size does not match its count is ignored.
	bad := append(w.Bytes(), 0)
	p.onSourceAnswer(ed2k.NewReader(bad), true)
	if len(d.sources) != 1 {
		t.Fatal("a malformed answer added sources")
	}
}
