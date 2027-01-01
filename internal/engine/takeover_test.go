package engine

import (
	"crypto/rand"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"kmule/internal/ed2k"
)

// TestTakeOverFromSlowSource downloads one file from a fast and a very slow
// source. Without taking blocks over, the last ones stay with the slow
// source for about a minute; with it the fast source finishes the file.
func TestTakeOverFromSlowSource(t *testing.T) {
	if testing.Short() {
		t.Skip("takes about fifteen seconds")
	}
	data := make([]byte, 4<<20)
	rand.Read(data)
	start := func(port, limitKB int, share bool) *Engine {
		dir := t.TempDir()
		if share {
			os.MkdirAll(filepath.Join(dir, "share"), 0o755)
			if err := os.WriteFile(filepath.Join(dir, "share", "film.bin"), data, 0o644); err != nil {
				t.Fatal(err)
			}
		}
		e, err := Open(dir)
		if err != nil {
			t.Fatal(err)
		}
		e.set.AllowLAN, e.set.TCPPort, e.set.UDPPort, e.set.ServerMetURL, e.set.ServerLists = true, port, port+10, "", []string{}
		e.set.KadDisabled, e.set.UploadLimitKB = true, limitKB
		e.limiter.set(limitKB)
		if share {
			e.set.Shares = []Share{{Path: filepath.Join(dir, "share")}}
		}
		if err := e.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(e.Stop)
		return e
	}
	fast, slow := start(47621, 400, true), start(47622, 10, true)
	hash := ed2k.Hash{}
	deadline := time.Now().Add(20 * time.Second)
	for {
		_, a := fast.Shared()
		_, b := slow.Shared()
		if len(a) == 1 && len(b) == 1 {
			hash, _ = ed2k.ParseHash(a[0].Hash)
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the sources never finished hashing")
		}
		time.Sleep(100 * time.Millisecond)
	}
	dl := start(47623, 0, false)
	// The slow source first, so that it is sending when the fast one runs out.
	link := fmt.Sprintf("ed2k://|file|film.bin|%d|%s|/|sources,127.0.0.1:47622,127.0.0.1:47621|/", len(data), hash)
	if err := dl.AddLink(link); err != nil {
		t.Fatal(err)
	}
	began := time.Now()
	for len(dl.Downloads()) > 0 {
		if time.Since(began) > 35*time.Second {
			d := dl.Downloads()[0]
			t.Fatalf("not finished after %v: %d of %d, states %v", time.Since(began).Round(time.Second), d.Done, d.Size, d.States)
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Logf("finished in %v", time.Since(began).Round(100*time.Millisecond))
}
