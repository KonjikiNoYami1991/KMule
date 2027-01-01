package engine

import "testing"

// A file that Kad knows keeps Kad's minimum of sources when a server
// reports it as well: more evidence must not hide it.
func TestArrFilterKeepsKadFiles(t *testing.T) {
	e := &Engine{}
	e.set.Arr.MinSources = 2
	in := []SearchResult{
		{Hash: "a1", Name: "one.avi", Size: 300 << 20, Sources: 1, Type: "video", Network: "kad"},
		{Hash: "a2", Name: "two.avi", Size: 300 << 20, Sources: 1, Type: "video", Network: "both"},
		{Hash: "a3", Name: "three.avi", Size: 300 << 20, Sources: 1, Type: "video", Network: "ed2k"},
	}
	out := e.ArrFilter(in, []string{"video"})
	if len(out) != 2 || out[0].Hash != "a1" || out[1].Hash != "a2" {
		t.Fatalf("got %+v", out)
	}
}
