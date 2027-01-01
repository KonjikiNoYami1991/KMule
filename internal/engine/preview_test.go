package engine

import (
	"os"
	"path/filepath"
	"testing"
)

// A file that is shared and also being downloaded again is previewed from
// the finished copy, as long as that is there.
func TestPreviewOfBoth(t *testing.T) {
	dir := t.TempDir()
	e, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	h, err := e.SyntheticPartial("film.mkv", make([]byte, 1000), []bool{false})
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "film.mkv")
	if err := os.WriteFile(path, make([]byte, 1000), 0o600); err != nil {
		t.Fatal(err)
	}
	e.shared[h] = &SharedFile{Hash: h, Name: "film.mkv", Size: 1000, Path: path}
	if info, err := e.Preview(h); err != nil || !info.Complete || info.Available != 1000 {
		t.Errorf("finished copy: %+v %v", info, err)
	}
	os.Remove(path)
	if info, err := e.Preview(h); err != nil || info.Complete || info.Available != 0 {
		t.Errorf("finished copy gone: %+v %v", info, err)
	}
}
