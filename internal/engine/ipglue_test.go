package engine

import (
	"testing"

	"kmule/internal/ed2k"
	"kmule/internal/ipfilter"
)

func TestIPFilterRefusesSources(t *testing.T) {
	e, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if e.set.IPFilterLevel != 127 || e.set.IPFilterDays != 7 || e.set.IPFilterURL == "" {
		t.Fatalf("defaults: %+v", e.set)
	}
	ranges, _ := ipfilter.Parse([]byte("045.000.000.000 - 045.000.000.255 , 000 , test\n"))
	e.ipRanges = ranges
	e.applyIPFilter()
	d := &Download{sources: map[string]*source{}}
	e.addSource(d, "45.0.0.7:4662", 0, "server", 0, ed2k.Hash{})
	e.addSource(d, "46.0.0.7:4662", 0, "server", 0, ed2k.Hash{})
	if len(d.sources) != 1 || d.sources["46.0.0.7:4662"] == nil {
		t.Fatalf("sources: %v", d.sources)
	}
	if !e.blocked("45.0.0.9:1") || e.blocked("46.0.0.9:1") {
		t.Fatal("blocked")
	}
	if err := e.UpdateSettings(func(s *Settings) { s.IPFilterOff = true }); err != nil {
		t.Fatal(err)
	}
	if e.blocked("45.0.0.9:1") {
		t.Fatal("a filter that is switched off still blocks")
	}
}
