package ed2k

import "testing"

func TestExpr(t *testing.T) {
	tree := AllOf([][]byte{WordTerm("Silent"), WordTerm("harbor"), AnyOf([]string{"s01e02", "1x02", "s01e03"})})
	e := ParseExpr(NewReader(tree))
	if e == nil {
		t.Fatal("not parsed")
	}
	for name, want := range map[string]bool{
		"Silent.Harbor.S01E02.ITA.mkv": true, "silent harbor 1x02 [DVDRip].avi": true, "Silent Harbor S01E03": true,
		"Silent.Harbor.S01E04.mkv": false, "Harbor 1x02.avi": false, "Silent Harbors 1x02.avi": false,
	} {
		if e.Match(WordSet(name)) != want {
			t.Errorf("%q: want %v", name, want)
		}
	}
	if ParseExpr(NewReader(tree[:len(tree)-3])) != nil {
		t.Error("a cut expression was accepted")
	}
	many := make([]string, 64)
	for i := range many {
		many[i] = "w"
	}
	if ParseExpr(NewReader(AnyOf(many))) == nil {
		t.Error("64 alternatives are too deep")
	}
}
