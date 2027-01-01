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

func tempEngine(t *testing.T) (*Engine, string) {
	t.Helper()
	dir := t.TempDir()
	e, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	os.MkdirAll(e.set.TempDir, 0o755)
	return e, e.set.TempDir
}

func putFile(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
	os.Chtimes(path, time.Now(), time.Now().Add(-time.Hour))
}

// At the start only what the user removed goes, and files of ours that
// never held anything. The folder can be one that eMule or aMule use.
func TestCleanTemp(t *testing.T) {
	e, temp := tempEngine(t)
	name := func(c string) string { return strings.Repeat(c, 32) + ".part" }
	data := []byte("good data")
	keep := map[string][]byte{}
	put := func(name string, data []byte, kept bool) {
		putFile(t, filepath.Join(temp, name), data)
		if kept {
			keep[name] = data
		}
	}
	put("001.part", data, true) // eMule's and aMule's
	put("001.part.met", data, true)
	put("001.part.met.bak", data, true)
	put("002.part", nil, true)
	put("003.part", data, true)
	put("003.part.removed", nil, true)
	put("notes.txt", data, true)
	put(name("A"), nil, true)  // not how KMule writes it
	put(name("a"), data, true) // lost its .part.json
	put(name("b"), data, true) // the .part.json did not make it to the disk
	put(name("b")+".json.tmp", []byte("{"), true)
	put(name("c"), data, true) // the disk was full
	put(name("c")+".json", nil, true)
	put(name("d"), data, false) // removed by the user
	put(name("d")+removedMark, nil, false)
	put(name("e")+removedMark, nil, false)
	put(name("f"), nil, false) // never held anything
	blank, err := os.Create(filepath.Join(temp, name("0")))
	if err != nil {
		t.Fatal(err)
	}
	blank.Truncate(20_000_000)
	blank.Close()
	os.Chtimes(blank.Name(), time.Now(), time.Now().Add(-time.Hour))
	put(name("1"), nil, true)
	os.Chtimes(filepath.Join(temp, name("1")), time.Now(), time.Now()) // just being made

	e.cleanTemp()
	e.loadDownloads()
	list, _ := os.ReadDir(temp)
	for _, f := range list {
		want, ok := keep[f.Name()]
		if !ok {
			t.Error("still there:", f.Name())
			continue
		}
		if got, _ := os.ReadFile(filepath.Join(temp, f.Name())); string(got) != string(want) {
			t.Errorf("%s was changed", f.Name())
		}
		delete(keep, f.Name())
	}
	for name := range keep {
		t.Error("deleted:", name)
	}
	var told []string
	for _, o := range e.orphans {
		told = append(told, o.Name[:1])
		if o.Size <= 0 && o.Name != name("1") || o.Damaged != (o.Name == name("c")) {
			t.Errorf("%+v", o)
		}
	}
	if got := strings.Join(told, ""); got != "1abc" {
		t.Error("reported:", got)
	}

	for _, n := range []string{"001.part", "../engine.json", name("d")} {
		if e.DeleteOrphan(n) == nil {
			t.Error("deleted by hand:", n)
		}
	}
	if err := e.DeleteOrphan(name("c")); err != nil || len(e.orphans) != 3 {
		t.Error(err, e.orphans)
	}
	if got := partsIn(t, temp); strings.Contains(got, name("c")) || !strings.Contains(got, name("a")) {
		t.Error("after deleting one by hand:", got)
	}
}

// A file that reads as zeros is blank, one with a single other byte is not,
// whatever the system says it takes on the disk.
func TestIsBlank(t *testing.T) {
	path := filepath.Join(t.TempDir(), "x")
	f, _ := os.Create(path)
	defer f.Close()
	f.Truncate(30_000_000)
	soon := time.Now().Add(time.Minute)
	if !isBlank(path, soon) || isBlank(path, time.Now().Add(-time.Second)) {
		t.Error("a file of holes")
	}
	f.WriteAt([]byte{1}, 20_000_000)
	f.Sync()
	if isBlank(path, soon) {
		t.Error("a file with one byte in it")
	}
}

// waitFor gives a check in the background the time to finish.
func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for i := 0; i < 200; i++ {
		if ok() {
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatal("never happened:", what)
}

// The .part.json is lost; the link is added again: the good parts stay, and
// nothing is asked for or written until that is known.
func TestOrphanTakenOver(t *testing.T) {
	e, temp := tempEngine(t)
	data := make([]byte, 2*int(ed2k.PartSize)+5000)
	for i := range data {
		data[i] = byte(i*7 + i>>12)
	}
	var set []ed2k.Hash
	for p := 0; p < 3; p++ {
		set = append(set, ed2k.HashPart(data[p*int(ed2k.PartSize):min(len(data), (p+1)*int(ed2k.PartSize))]))
	}
	hash := ed2k.FileHash(set)
	part := filepath.Join(temp, hash.String()+".part")
	broken := append([]byte(nil), data...)
	broken[ed2k.PartSize+10] ^= 1
	putFile(t, part, broken)
	putFile(t, part+".json", []byte("{\"na"))
	e.cleanTemp()
	e.loadDownloads()
	if len(e.orphans) != 1 || !e.orphans[0].Damaged {
		t.Fatal(e.orphans)
	}
	if err := e.AddLink(ed2k.Link{Name: "film.mkv", Size: int64(len(data)), Hash: hash}.String()); err != nil {
		t.Fatal(err)
	}
	d := e.downloads[hash]
	d.mu.Lock()
	recheck := d.Recheck
	d.mu.Unlock()
	if len(e.orphans) != 0 || !recheck {
		t.Error("not taken over:", e.orphans, recheck)
	}
	if err := d.setHashset(set); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(part); string(got) != string(broken) {
		t.Error("the file was changed")
	}
	e.recheck(d)
	waitFor(t, "the end of the check", func() bool { d.mu.Lock(); defer d.mu.Unlock(); return !d.Recheck }) // the one begun with the link may be at work
	if !d.Done[0] || d.Done[1] || !d.Done[2] || d.Recheck {
		t.Error("good parts:", d.Done, d.Recheck)
	}
	if got := d.reserve(nil, 1, nil); len(got) != 1 || got[0].part != 1 {
		t.Error("then asks for", got)
	}
}

func TestNothingAskedBeforeCheck(t *testing.T) {
	e, _ := tempEngine(t)
	h, err := e.SyntheticPartial("film.mkv", make([]byte, 1000), []bool{false})
	if err != nil {
		t.Fatal(err)
	}
	d := e.downloads[h]
	d.Paused, d.Recheck = false, true
	if got := d.reserve(nil, 3, nil); got != nil {
		t.Error("asked for", got)
	}
	d.Recheck = false
	if got := d.reserve(nil, 3, nil); len(got) != 1 {
		t.Error("then asked for", got)
	}
}

// A whole file that had only lost its record is finished at once.
func TestOrphanWhole(t *testing.T) {
	e, temp := tempEngine(t)
	os.MkdirAll(e.set.IncomingDir, 0o755)
	data := []byte("a small file, whole")
	hash := ed2k.HashPart(data)
	putFile(t, filepath.Join(temp, hash.String()+".part"), data)
	e.cleanTemp()
	if err := e.AddLink(ed2k.Link{Name: "small.txt", Size: int64(len(data)), Hash: hash}.String()); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the file in the incoming folder", func() bool {
		got, _ := os.ReadFile(filepath.Join(e.set.IncomingDir, "small.txt"))
		return string(got) == string(data)
	})
}

// Something else already has the name KMule needs.
func TestPartNameTaken(t *testing.T) {
	e, temp := tempEngine(t)
	h, _ := ed2k.ParseHash("0123456789abcdef0123456789abcdef")
	part := filepath.Join(temp, h.String()+".part")
	putFile(t, part, []byte("something else"))
	if err := e.AddLink(testLink); err != nil {
		t.Fatal(err)
	}
	aside := h.String() + " (1).part"
	if got, _ := os.ReadFile(filepath.Join(temp, aside)); string(got) != "something else" {
		t.Errorf("the file that was there: %q", got)
	}
	if len(e.orphans) != 1 || e.orphans[0].Name != aside {
		t.Error("not reported:", e.orphans)
	}
	e.Stop()

	// The same at a start, with the file changed behind KMule's back.
	putFile(t, part, make([]byte, 30000001))
	next, err := Open(e.dataDir)
	if err != nil {
		t.Fatal(err)
	}
	next.cleanTemp()
	next.loadDownloads()
	if fi, err := os.Stat(filepath.Join(temp, h.String()+" (2).part")); err != nil || fi.Size() != 30000001 {
		t.Error("cut or lost:", fi, err)
	}
	if len(next.orphans) != 2 {
		t.Error("reported:", next.orphans)
	}
}

// A record without its file must not pass for a finished download.
func TestPartGone(t *testing.T) {
	e, temp := tempEngine(t)
	h, err := e.SyntheticPartial("film.mkv", make([]byte, 1000), []bool{true})
	if err != nil {
		t.Fatal(err)
	}
	e.Stop()
	os.Remove(filepath.Join(temp, h.String()+".part"))
	next, err := Open(e.dataDir)
	if err != nil {
		t.Fatal(err)
	}
	next.loadDownloads()
	if d := next.downloads[h]; d == nil || d.Done[0] {
		t.Error("taken for finished:", d)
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
