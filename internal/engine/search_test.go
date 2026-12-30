package engine

import (
	"bytes"
	"testing"
)

func TestSearchFilters(t *testing.T) {
	p := SearchParams{Type: "video", MinSize: 100, MaxSize: 1000, MinSources: 2, Ext: "mkv"}
	ok := SearchResult{Name: "A film.MKV", Size: 500, Sources: 3}
	ok.Type = fileKind(ok.Name)
	if !p.matches(&ok) {
		t.Fatal("a matching result was refused")
	}
	for _, r := range []SearchResult{
		{Name: "a.mp4", Size: 500, Sources: 3}, {Name: "a.mkv", Size: 50, Sources: 3},
		{Name: "a.mkv", Size: 5000, Sources: 3}, {Name: "a.mkv", Size: 500, Sources: 1}, {Name: "a.zip", Size: 500, Sources: 3},
	} {
		r.Type = fileKind(r.Name)
		if p.matches(&r) {
			t.Errorf("%+v passed the filters", r)
		}
	}
}

func TestSearchExpression(t *testing.T) {
	p := SearchParams{Type: "audio", MinSize: 1001}
	got := p.serverExpr([]string{"ab", "c"})
	want := []byte{0, 0, 1, 2, 0, 'a', 'b', 0, 0, 1, 1, 0, 'c', 0, 0,
		2, 5, 0, 'A', 'u', 'd', 'i', 'o', 1, 0, 3,
		3, 0xE8, 3, 0, 0, 1, 1, 0, 2}
	if !bytes.Equal(got, want) {
		t.Fatalf("got  % x\nwant % x", got, want)
	}
}

func TestSearchMerge(t *testing.T) {
	s := &Search{index: map[string]int{}}
	s.addResultLocked(SearchResult{Hash: "aa", Name: "x.iso", Size: 1, Sources: 2, Network: "ed2k"})
	s.addResultLocked(SearchResult{Hash: "aa", Name: "x.iso", Size: 1, Sources: 5, Network: "kad"})
	if len(s.Results) != 1 || s.Results[0].Sources != 5 || s.Results[0].Network != "both" || s.Results[0].Type != "iso" {
		t.Fatalf("%+v", s.Results)
	}
}

func TestPartMap(t *testing.T) {
	d := &Download{Done: []bool{true, false, false, false}, blocks: map[int][]uint8{1: {}},
		sources: map[string]*source{"a": {parts: []bool{true, true, true, false}}}}
	if got := d.partMapLocked(); got != "dp10" {
		t.Fatalf("got %q", got)
	}
}
