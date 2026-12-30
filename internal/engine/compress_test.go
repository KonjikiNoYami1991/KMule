package engine

import (
	"bytes"
	"compress/zlib"
	"crypto/rand"
	"io"
	"testing"
)

func TestCompressBlock(t *testing.T) {
	text := bytes.Repeat([]byte("the quick brown fox jumps over the lazy dog\n"), 4000)
	z := compressBlock("notes.txt", text)
	if z == nil || len(z) >= len(text) {
		t.Fatal("text was not packed")
	}
	zr, err := zlib.NewReader(bytes.NewReader(z))
	if err != nil {
		t.Fatal(err)
	}
	if back, _ := io.ReadAll(zr); !bytes.Equal(back, text) {
		t.Fatal("the packed block does not unpack to the original")
	}
	if compressBlock("film.MKV", text) != nil {
		t.Fatal("a kind of file that is already packed was packed again")
	}
	noise := make([]byte, 180000)
	rand.Read(noise)
	if compressBlock("data.bin", noise) != nil {
		t.Fatal("a block that got bigger was sent packed")
	}
}
