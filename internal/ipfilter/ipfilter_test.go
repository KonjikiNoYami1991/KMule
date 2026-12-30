package ipfilter

import (
	"archive/zip"
	"bytes"
	"net"
	"path/filepath"
	"testing"
)

const sample = `# comment
001.002.003.000 - 001.002.003.255 , 000 , Some company
010.000.000.005 - 010.000.000.009 , 150 , Trusted enough
1.2.3.200 - 1.2.4.10 , 100 , Overlapping
Some list:5.6.7.8-5.6.7.9
not a line
9.9.9.9 - 9.9.9.1 , 0 , backwards
`

func TestParseAndBlock(t *testing.T) {
	ranges, err := Parse([]byte(sample))
	if err != nil || len(ranges) != 4 {
		t.Fatalf("%v %v", ranges, err)
	}
	var f Filter
	f.Set(ranges, 127)
	if f.Ranges() != 2 { // two overlapping ranges become one; level 150 is not blocked
		t.Fatalf("active ranges: %d", f.Ranges())
	}
	for ip, want := range map[string]bool{"1.2.3.0": true, "1.2.4.10": true, "1.2.4.11": false, "1.2.2.255": false,
		"10.0.0.7": false, "5.6.7.8": true, "5.6.7.10": false, "0.0.0.0": false, "255.255.255.255": false} {
		if got := f.Blocked(net.ParseIP(ip)); got != want {
			t.Errorf("%s: blocked=%v, want %v", ip, got, want)
		}
	}
	if !f.BlockedAddr("1.2.3.4:4662") || f.BlockedAddr("example.org:80") {
		t.Error("BlockedAddr")
	}
	if f.Hits() != 4 {
		t.Errorf("hits: %d", f.Hits())
	}
	f.Set(ranges, 200)
	if !f.Blocked(net.ParseIP("10.0.0.7")) {
		t.Error("a higher level must block more")
	}
	path := filepath.Join(t.TempDir(), "list")
	if err := f.Save(path); err != nil {
		t.Fatal(err)
	}
	back, err := Load(path)
	if err != nil || len(back) != 4 || back[1] != ranges[1] {
		t.Fatalf("%v %v", back, err)
	}
}

func TestUnpack(t *testing.T) {
	var buf bytes.Buffer
	z := zip.NewWriter(&buf)
	w, _ := z.Create("guarding.p2p")
	w.Write([]byte(sample))
	z.Close()
	got, err := Unpack(buf.Bytes())
	if err != nil || string(got) != sample {
		t.Fatalf("%q %v", got, err)
	}
	if _, err := Parse([]byte("<html>not a list</html>")); err == nil {
		t.Error("a web page was accepted as a list")
	}
}
