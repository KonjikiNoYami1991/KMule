package arr

import (
	"testing"

	"kmule/internal/engine"
)

func TestMagnetRoundTrip(t *testing.T) {
	s := New(nil)
	r := engine.SearchResult{Hash: "a1d0adf364b1542ce350c788e2af4869", Name: "Some Show 1x02 È qui [ITA] & more.avi", Size: 5 << 30}
	l, err := s.linkFromMagnet(magnet(r))
	if err != nil {
		t.Fatal(err)
	}
	if l.Hash.String() != r.Hash || l.Name != r.Name || l.Size != r.Size {
		t.Fatalf("got %v %q %d", l.Hash, l.Name, l.Size)
	}
	for _, bad := range []string{
		"magnet:?xt=urn:btih:c12fe1c06bba254a9dc9f519b335aa7c1367a88a&dn=a+real+torrent&xl=5", // not one of ours
		"magnet:?xt=urn:btih:" + btih(placeholderHash) + "&dn=x&xl=1",
		"magnet:?xt=urn:btih:" + btih(r.Hash), // name and size lost, and never offered
		"http://example.com/file.torrent",
	} {
		if _, err := s.linkFromMagnet(bad); err == nil {
			t.Errorf("accepted %s", bad)
		}
	}
	// A link that lost its name and size is completed from what was offered.
	s.offers[r.Hash] = offered{name: r.Name, size: r.Size}
	if l, err := s.linkFromMagnet("magnet:?xt=urn:btih:" + btih(r.Hash)); err != nil || l.Size != r.Size {
		t.Errorf("offer not used: %v", err)
	}
}

func TestEpisodeNames(t *testing.T) {
	ep := episodeMatch(1, 2)
	for name, want := range map[string]bool{
		"Show.S01E02.ITA.mkv": true, "Show 1x02 Titolo.avi": true, "Show s1e2.mkv": true, "Show - S01 E02.mkv": true, "Show 01x02.avi": true,
		"Show.S01E20.mkv": false, "Show 11x02.avi": false, "Show 1x021.avi": false, "Show.S01E01.mkv": false, "Show 2001x02.mkv": false,
	} {
		if ep.MatchString(name) != want {
			t.Errorf("episode %q: want %v", name, want)
		}
	}
	season := seasonMatch(1)
	for name, want := range map[string]bool{
		"Show.S01E07.mkv": true, "Show 1x07.avi": true, "Show Stagione 1 completa.rar": true, "Show.S01.COMPLETE.mkv": true,
		"Show.S10E01.mkv": false, "Show 11x07.avi": false, "Show Stagione 12.rar": false, "Show.S02E01.mkv": false,
	} {
		if season.MatchString(name) != want {
			t.Errorf("season %q: want %v", name, want)
		}
	}
}

func TestKindsAndCategories(t *testing.T) {
	kinds, family := kindsFor("tvsearch", []int{5030, 5040})
	if len(kinds) != 1 || kinds[0] != "video" || family != 5000 {
		t.Errorf("tv: %v %d", kinds, family)
	}
	if kinds, _ := kindsFor("search", nil); len(kinds) < 4 {
		t.Errorf("plain search: %v", kinds)
	}
	for _, k := range func() []string { k, _ := kindsFor("search", []int{2000, 5000, 3000, 7000}); return k }() {
		if k == "program" {
			t.Error("programs offered for media categories")
		}
	}
	got := categoriesOf(engine.SearchResult{Name: "Film (2010) 1080p BluRay.mkv", Type: "video"}, 2000)
	if len(got) != 2 || got[0] != 2000 || got[1] != 2040 {
		t.Errorf("categories: %v", got)
	}
	if got := categoriesOf(engine.SearchResult{Name: "Show 1x02.avi", Type: "video"}, 0); got[0] != 5000 {
		t.Errorf("episode without a family: %v", got)
	}
	if w := words("Cat's in the Bag... (2008)"); len(w) != 6 || w[0] != "cat" || w[5] != "2008" {
		t.Errorf("words: %v", w)
	}
}
