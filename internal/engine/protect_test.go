package engine

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"kmule/internal/ed2k"
)

func TestAskingTooOften(t *testing.T) {
	e := &Engine{}
	q := &upEntry{ip: "11.0.0.9", name: "x"}
	e.upQueue = []*upEntry{q}
	now := time.Now()
	// On time, every half hour: never a strike.
	for i := 0; i < 10; i++ {
		now = now.Add(30 * time.Minute)
		if !e.askedLocked(q, now) || q.strikes != 0 {
			t.Fatal("a client asking on time got a strike")
		}
	}
	// One early ask is forgiven by the next one on time.
	e.askedLocked(q, now.Add(time.Minute))
	if q.strikes != 1 {
		t.Fatal("an early ask is a strike")
	}
	now = now.Add(31 * time.Minute)
	e.askedLocked(q, now)
	if q.strikes != 0 {
		t.Fatal("an ask on time should take the strike away")
	}
	// Hammering every ten seconds: banned at the fourth.
	banned := 0
	for i := 1; i <= 4; i++ {
		if !e.askedLocked(q, now.Add(time.Duration(i)*10*time.Second)) {
			banned = i
		}
	}
	if banned != 4 || !e.bannedLocked("11.0.0.9") || len(e.upQueue) != 0 {
		t.Fatalf("banned at ask %d, queue %d", banned, len(e.upQueue))
	}
	// With protection off nobody is banned.
	e2 := &Engine{}
	e2.set.ProtectionOff = true
	q2 := &upEntry{ip: "11.0.0.9"}
	for i := 1; i <= 10; i++ {
		if !e2.askedLocked(q2, now.Add(time.Duration(i)*time.Second)) {
			t.Fatal("banned with protection off")
		}
	}
}

func TestHelloCheck(t *testing.T) {
	e := &Engine{}
	e.set.UserHash = ed2k.Hash{9, 9}
	if e.helloCheck(&peer{ip: "11.0.0.5", userHash: e.set.UserHash}, 4662) || !e.bannedLocked("11.0.0.5") {
		t.Fatal("a client with our own user hash was let in")
	}
	// The same client reconnecting, and a second client behind the same
	// address on another port, are fine.
	for i := 0; i < 20; i++ {
		if !e.helloCheck(&peer{ip: "11.0.0.6", userHash: ed2k.Hash{1}}, 4662) || !e.helloCheck(&peer{ip: "11.0.0.6", userHash: ed2k.Hash{2}}, 4663) {
			t.Fatal("refused")
		}
	}
	if e.bannedLocked("11.0.0.6") {
		t.Fatal("two clients behind one address were taken for a hash changer")
	}
	// A new user hash at every connection from the same port is not.
	for i := 0; i < 5; i++ {
		e.helloCheck(&peer{ip: "11.0.0.7", userHash: ed2k.Hash{byte(10 + i)}}, 4662)
	}
	if !e.bannedLocked("11.0.0.7") {
		t.Fatal("a hash changer was not caught")
	}
}

func TestCorruptSenders(t *testing.T) {
	e := &Engine{}
	d := &Download{sources: map[string]*source{"11.0.0.8:4662": {addr: "11.0.0.8:4662"}, "11.0.0.9:4662": {addr: "11.0.0.9:4662"}}}
	// .8 sent 50 blocks, one damaged: an accident. .9 sent 3, all damaged.
	e.corruptSenders(d, map[string]int{"11.0.0.8": 50, "11.0.0.9": 3}, map[string]int{"11.0.0.8": 1, "11.0.0.9": 3})
	if e.bannedLocked("11.0.0.8") || !e.bannedLocked("11.0.0.9") {
		t.Fatal("wrong sender blamed")
	}
	if d.sources["11.0.0.9:4662"].state != srcFailed || d.sources["11.0.0.8:4662"].state == srcFailed {
		t.Fatal("the sender of damaged data is still used as a source")
	}
}

func TestBansSurviveRestart(t *testing.T) {
	dir := t.TempDir()
	e := &Engine{dataDir: dir}
	e.banLocked("11.0.0.9", "x", "aggressive")
	e.bansDirty = true
	e.saveBans()
	again := &Engine{dataDir: dir}
	again.loadBans()
	if !again.bannedLocked("11.0.0.9") || again.bans["11.0.0.9"].reason != "aggressive" {
		t.Fatal("the ban was lost at the restart")
	}
	again.Unban("11.0.0.9")
	third := &Engine{dataDir: dir}
	third.loadBans()
	if third.bannedLocked("11.0.0.9") {
		t.Fatal("a lifted ban came back")
	}
}

// A file that ends exactly on a part boundary has one more, empty part in
// the maps that go on the wire.
func TestPartMapOnBoundary(t *testing.T) {
	for _, size := range []int64{2 * ed2k.PartSize, 2*ed2k.PartSize + 5} {
		have := []bool{true, false}
		if size%ed2k.PartSize != 0 {
			have = append(have, true)
		}
		var w ed2k.Writer
		writeParts(&w, have, size)
		wantCount := int(size/ed2k.PartSize) + 1
		if got := int(w.Bytes()[0]); got != wantCount {
			t.Fatalf("size %d: count %d on the wire, want %d", size, got, wantCount)
		}
		r := ed2k.NewReader(w.Bytes())
		back, ok := readParts(r, size)
		if !ok || len(back) != len(have) || back[0] != have[0] || back[1] != have[1] {
			t.Fatalf("size %d: map does not come back: %v %v", size, back, ok)
		}
	}
}

// A settings file from before the built-in lists keeps its meaning: the
// old default address becomes the built-in list, another address stays.
func TestServerListMigration(t *testing.T) {
	old := Settings{ServerMetURL: "https://upd.emule-security.org/server.met"}
	migrateServerLists(&old)
	if urls := serverListURLs(&old); len(urls) != 1 || old.ServerMetURL != "" || len(old.ServerLists) != 1 {
		t.Fatalf("old default: %v %v %q", urls, old.ServerLists, old.ServerMetURL)
	}
	own := Settings{ServerMetURL: "https://example.org/server.met"}
	migrateServerLists(&own)
	if urls := serverListURLs(&own); len(urls) != 1 || urls[0] != "https://example.org/server.met" {
		t.Fatalf("own address: %v", urls)
	}
	none := Settings{ServerLists: []string{}}
	migrateServerLists(&none)
	if urls := serverListURLs(&none); len(urls) != 0 {
		t.Fatalf("no list chosen: %v", urls)
	}
}

// The servers of the lists last fetched are used while none can be fetched,
// and only for the same lists.
func TestServerListsKept(t *testing.T) {
	met := []byte{0x0E, 1, 0, 0, 0, 203, 0, 113, 7, 0x35, 0x12, 0, 0, 0, 0}
	up := true
	web := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !up {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.Write(met)
	}))
	defer web.Close()
	e := &Engine{dataDir: t.TempDir()}
	e.netOK.Store(true)
	e.set = Settings{ServerLists: []string{}, ServerMetURL: web.URL + "/a"}
	if got := e.serverList(); len(got) != 1 || got[0] != "203.0.113.7:4661" {
		t.Fatalf("fetched: %v", got)
	}
	up, e.srvCache = false, srvCache{}
	if got := e.serverList(); len(got) != 1 {
		t.Fatalf("kept: %v", got)
	}
	e.set.ServerMetURL, e.srvCache = web.URL+"/b", srvCache{}
	if got := e.serverList(); len(got) != 0 {
		t.Fatalf("another list: %v", got)
	}
}
