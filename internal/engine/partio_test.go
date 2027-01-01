package engine

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"kmule/internal/ed2k"
)

// likeWindows refuses to delete a file that any program, this one included,
// still has open, which is what Windows does.
func likeWindows(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("looks at the open files in /proc")
	}
	removeFile = func(path string) error {
		fds, _ := filepath.Glob("/proc/self/fd/*")
		for _, fd := range fds {
			if to, err := os.Readlink(fd); err == nil && to == path {
				return &os.PathError{Op: "remove", Path: path, Err: errors.New("the file is being used by another process")}
			}
		}
		return os.Remove(path)
	}
	t.Cleanup(func() { removeFile = os.Remove })
}

func partsIn(t *testing.T, dir string) string {
	t.Helper()
	list, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, f := range list {
		names = append(names, f.Name())
	}
	return strings.Join(names, " ")
}

const testLink = "ed2k://|file|film.mkv|30000000|0123456789ABCDEF0123456789ABCDEF|/"

// The desktop client stops and starts KMule inside one process: the first
// one must let go of everything.
func TestRemoveAfterRestartInProcess(t *testing.T) {
	likeWindows(t)
	dir := t.TempDir()
	temp := filepath.Join(dir, "temp")
	os.MkdirAll(temp, 0o755)
	first, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := first.AddLink(testLink); err != nil {
		t.Fatal(err)
	}
	var old *Download
	for _, d := range first.downloads {
		old = d
	}
	first.Stop()
	if err := old.write(0, []byte("late")); err == nil {
		t.Error("a block was written after the stop")
	}

	e, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	e.cleanTemp()
	e.loadDownloads()
	if len(e.downloads) != 1 {
		t.Fatal("downloads after the restart:", len(e.downloads))
	}
	if err := e.Remove(old.Hash); err != nil {
		t.Fatal(err)
	}
	old.mu.Lock()
	old.save() // a source of the stopped KMule that is a little late
	old.mu.Unlock()
	if got := partsIn(t, temp); got != "" || len(e.trash) != 0 {
		t.Errorf("left behind: %q, to try again %v", got, e.trash)
	}
}

func TestRemoveWhileReadAndWritten(t *testing.T) {
	likeWindows(t)
	dir := t.TempDir()
	e, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	h, err := e.SyntheticPartial("film.mkv", make([]byte, 30_000_000), []bool{true, true, true, false})
	if err != nil {
		t.Fatal(err)
	}
	d := e.downloads[h]
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			buf := make([]byte, 4<<20)
			for {
				_, err := d.file.ReadAt(buf, 0)
				if i%2 == 0 {
					err = d.write(0, buf)
				}
				if err != nil {
					return
				}
			}
		}()
	}
	time.Sleep(30 * time.Millisecond)
	e.Remove(h)
	if got := partsIn(t, e.set.TempDir); got != "" {
		t.Error("left behind:", got)
	}
	wg.Wait()
}

// Another program holds the file: it goes at the next try, or at the next
// start, unless the download was added again.
func TestRemoveHeldByOthers(t *testing.T) {
	likeWindows(t)
	dir := t.TempDir()
	temp := filepath.Join(dir, "temp")
	os.MkdirAll(temp, 0o755)
	e, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	h, _ := ed2k.ParseHash("0123456789abcdef0123456789abcdef")
	part := filepath.Join(temp, h.String()+".part")
	hold := func() *os.File {
		if err := e.AddLink(testLink); err != nil {
			t.Fatal(err)
		}
		f, err := os.Open(part)
		if err != nil {
			t.Fatal(err)
		}
		e.Remove(h)
		if got := partsIn(t, temp); got != h.String()+".part "+h.String()+".part.removed" {
			t.Fatal("while held:", got)
		}
		return f
	}
	f := hold()
	e.emptyTrashLocked()
	if len(e.trash) != 1 {
		t.Error("given up too early")
	}
	f.Close()
	e.emptyTrashLocked()
	if got := partsIn(t, temp); got != "" || len(e.trash) != 0 {
		t.Error("after the file was let go:", got)
	}

	f = hold()
	if err := e.AddLink(testLink); err != nil {
		t.Fatal(err)
	}
	f.Close()
	e.emptyTrashLocked()
	if got := partsIn(t, temp); got != h.String()+".part "+h.String()+".part.json" || len(e.trash) != 0 {
		t.Error("added again:", got)
	}

	f = hold()
	f.Close()
	next, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	next.cleanTemp()
	if got := partsIn(t, temp); got != "" {
		t.Error("after the next start:", got)
	}
}

func TestCleanTemp(t *testing.T) {
	dir := t.TempDir()
	temp := filepath.Join(dir, "temp")
	os.MkdirAll(temp, 0o755)
	e, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	name := func(c string) string { return strings.Repeat(c, 32) + ".part" }
	put := func(name string, old bool) {
		p := filepath.Join(temp, name)
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		if old {
			os.Chtimes(p, time.Now(), time.Now().Add(-time.Hour))
		}
	}
	put(name("a"), true) // left by a version that did not take notes
	put(name("b"), false)
	put(name("c"), true)
	put(name("c")+".json", true) // unreadable, and still a download's
	put(name("d"), true)
	put(name("d")+".json.tmp", true)
	put(name("e"), false)
	put(name("e")+removedMark, false)
	put(name("f")+removedMark, false)
	put("001.part", true) // eMule's
	put("notes.txt", true)
	e.cleanTemp()
	want := strings.Join([]string{"001.part", name("b"), name("c"), name("c") + ".json", name("d"), name("d") + ".json.tmp", "notes.txt"}, " ")
	if got := partsIn(t, temp); got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}

// A file copied by hand into a shared folder is noticed without reading
// every file again.
func TestShareNotices(t *testing.T) {
	dir := t.TempDir()
	e, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	in := e.set.IncomingDir
	sub := filepath.Join(dir, "films", "old")
	os.MkdirAll(in, 0o755)
	os.MkdirAll(sub, 0o755)
	e.set.Shares = []Share{{Path: filepath.Join(dir, "films"), Recursive: true}}
	if e.scanShares() || e.sharesMoved() {
		t.Fatal("something to do in empty folders")
	}
	for i, d := range []string{in, sub} {
		time.Sleep(20 * time.Millisecond) // folder times can be coarse
		os.WriteFile(filepath.Join(d, "film.mkv"), []byte{1, 2, byte(i)}, 0o644)
		if !e.sharesMoved() {
			t.Error("not noticed in", d)
		}
		if e.scanShares() || e.sharesMoved() || len(e.shared) != i+1 {
			t.Error("after reading again:", len(e.shared))
		}
	}
}

func TestShareLoopNotices(t *testing.T) {
	was := shareGlance
	shareGlance = 50 * time.Millisecond
	dir := t.TempDir()
	e, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	os.MkdirAll(e.set.IncomingDir, 0o755)
	over := make(chan struct{})
	go func() { e.shareLoop(); close(over) }()
	defer func() { close(e.stop); <-over; shareGlance = was }()
	time.Sleep(200 * time.Millisecond)
	os.WriteFile(filepath.Join(e.set.IncomingDir, "film.mkv"), []byte("film"), 0o644)
	for i := 0; i < 100; i++ {
		if _, files := e.Shared(); len(files) == 1 {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Error("a new file was never shared")
}
