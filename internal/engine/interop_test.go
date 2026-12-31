package engine

import (
	"crypto/sha256"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestInteropDownload downloads real files from another eD2K client (aMule
// in our tests) running on this machine. It runs only when asked to:
//
//	KMULE_INTEROP_LINKS="ed2k://...|sources,127.0.0.1:4662|/ ed2k://..." \
//	KMULE_INTEROP_ORIGINALS=/path/to/the/shared/folder go test -run Interop ./internal/engine/
func TestInteropDownload(t *testing.T) {
	links := strings.Fields(os.Getenv("KMULE_INTEROP_LINKS"))
	if len(links) == 0 {
		t.Skip("KMULE_INTEROP_LINKS not set")
	}
	dir := t.TempDir()
	e, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	e.set.AllowLAN, e.set.TCPPort, e.set.ServerMetURL, e.set.ServerLists = true, 4762, "", []string{}
	if err := e.Start(); err != nil {
		t.Fatal(err)
	}
	defer e.Stop()
	for _, l := range links {
		if err := e.AddLink(l); err != nil {
			t.Fatalf("%s: %v", l, err)
		}
	}
	deadline := time.Now().Add(3 * time.Minute)
	for len(e.Downloads()) > 0 {
		if time.Now().After(deadline) {
			for _, d := range e.Downloads() {
				t.Errorf("not finished: %s %d/%d reason=%s states=%v", d.Name, d.Done, d.Size, d.Reason, d.States)
			}
			t.FailNow()
		}
		time.Sleep(200 * time.Millisecond)
	}
	originals := os.Getenv("KMULE_INTEROP_ORIGINALS")
	got, _ := filepath.Glob(filepath.Join(dir, "incoming", "*"))
	if len(got) != len(links) {
		t.Fatalf("%d files in incoming, want %d", len(got), len(links))
	}
	for _, path := range got {
		want := findFile(originals, filepath.Base(path))
		if want == "" {
			t.Errorf("no original for %s", path)
		} else if sum(path) != sum(want) {
			t.Errorf("%s differs from the original", filepath.Base(path))
		}
	}
}

func findFile(root, name string) (found string) {
	filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() && d.Name() == name {
			found = p
		}
		return nil
	})
	return
}

func sum(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return "unreadable " + path
	}
	defer f.Close()
	h := sha256.New()
	io.Copy(h, f)
	return string(h.Sum(nil))
}
