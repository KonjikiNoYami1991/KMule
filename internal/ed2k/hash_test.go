package ed2k

import (
	"bytes"
	"encoding/hex"
	"testing"
)

func TestMD4(t *testing.T) {
	cases := map[string]string{
		"":               "31d6cfe0d16ae931b73c59d7e0c089c0",
		"a":              "bde52cb31de33e46245e05fbdbd6fb24",
		"abc":            "a448017aaf21d8525fc10ae87aa6729d",
		"message digest": "d9130a8164549fe818874806e1c7014b",
		"12345678901234567890123456789012345678901234567890123456789012345678901234567890": "e33b4ddc9c38f2199c3e7b164fcc0536",
	}
	for in, want := range cases {
		d := NewMD4()
		d.Write([]byte(in))
		if got := hex.EncodeToString(d.Sum(nil)); got != want {
			t.Errorf("MD4(%q) = %s, want %s", in, got, want)
		}
	}
}

func TestHashsetCount(t *testing.T) {
	for size, want := range map[int64]int{1: 0, PartSize - 1: 0, PartSize: 2, PartSize + 1: 2, 2 * PartSize: 3} {
		if got := HashsetCount(size); got != want {
			t.Errorf("HashsetCount(%d) = %d, want %d", size, got, want)
		}
	}
}

func TestHashReaderMultiPart(t *testing.T) {
	data := bytes.Repeat([]byte{7}, PartSize+10)
	h, parts, n, err := HashReader(bytes.NewReader(data), nil)
	if err != nil || n != int64(len(data)) || len(parts) != 2 {
		t.Fatalf("n=%d parts=%d err=%v", n, len(parts), err)
	}
	if h != FileHash([]Hash{HashPart(data[:PartSize]), HashPart(data[PartSize:])}) {
		t.Error("file hash does not match the part hashes")
	}
}

func TestLink(t *testing.T) {
	l, err := ParseLink("ed2k://|file|My%20File.iso|734003200|0123456789ABCDEF0123456789ABCDEF|/|sources,192.0.2.1:4662|/")
	if err != nil {
		t.Fatal(err)
	}
	if l.Name != "My File.iso" || l.Size != 734003200 || len(l.Sources) != 1 {
		t.Errorf("unexpected link: %+v", l)
	}
	if _, err := ParseLink("ed2k://|file|x|0|zz|/"); err == nil {
		t.Error("bad link accepted")
	}
	if got := SafeName("../../etc/passwd"); got != "_.._etc_passwd" {
		t.Errorf("SafeName = %q", got)
	}
}
