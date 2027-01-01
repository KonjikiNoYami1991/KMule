package client

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"kmule/internal/ed2k"
	"kmule/internal/engine"
	"kmule/internal/web"
)

type fakeDesk struct {
	notes  []string
	opened []string
}

func (f *fakeDesk) PickFolder(_, from string) (string, error) { return from, nil }
func (f *fakeDesk) Reveal(p string) error                     { f.opened = append(f.opened, "reveal "+p); return nil }
func (f *fakeDesk) Open(p string) error                       { f.opened = append(f.opened, p); return nil }
func (f *fakeDesk) Show()                                     {}
func (f *fakeDesk) Quit()                                     {}
func (f *fakeDesk) Notify(t, b string)                        { f.notes = append(f.notes, t+": "+b) }
func (f *fakeDesk) SetTitle(string)                           {}
func (f *fakeDesk) Autostart(bool) error                      { return nil }
func (f *fakeDesk) AutostartOn() bool                         { return false }
func (f *fakeDesk) Ed2k() (bool, bool)                        { return true, false }
func (f *fakeDesk) SetEd2k(bool, string) (string, error)      { return "", nil }
func (f *fakeDesk) HasTray() bool                             { return true }

type fakeKeys map[string]string

func (k fakeKeys) Get(id string) (string, error) {
	if p, ok := k[id]; ok {
		return p, nil
	}
	return "", errors.New("none")
}
func (k fakeKeys) Set(id, p string) error { k[id] = p; return nil }
func (k fakeKeys) Delete(id string) error { delete(k, id); return nil }

// server is a KMule with a password, on a port of its own. Its engine is
// open but not started: nothing goes to the network.
func server(t *testing.T, dir, password, addr string) (*web.Server, *web.Listener, *engine.Engine) {
	t.Helper()
	eng, err := engine.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	ui, err := web.New(eng, dir)
	if err != nil {
		t.Fatal(err)
	}
	l, err := ui.Listen(addr, ui.Handler())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(l.Close)
	if code := ui.SetupCode(); code != "" {
		b, _ := json.Marshal(map[string]string{"code": code, "password": password})
		req, _ := http.NewRequest("POST", "http://"+l.Addr().String()+"/api/setup", bytes.NewReader(b))
		req.Header.Set("X-KMule", "1")
		if r, err := http.DefaultClient.Do(req); err != nil || r.StatusCode != 200 {
			t.Fatal("setup:", err, r)
		}
	}
	return ui, l, eng
}

func testApp(t *testing.T, keys fakeKeys) (*App, *fakeDesk) {
	t.Helper()
	d := &fakeDesk{}
	a, err := New(t.TempDir(), true, d, keys)
	if err != nil {
		t.Fatal(err)
	}
	return a, d
}

func do(a *App, method, path, conn, body string) (int, map[string]any) {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.Header.Set("X-KMule", "1")
	r.Header.Set(connHeader, conn)
	w := httptest.NewRecorder()
	a.Handler().ServeHTTP(w, r)
	out := map[string]any{}
	json.Unmarshal(w.Body.Bytes(), &out)
	return w.Code, out
}

func trayAfterLook(a *App) string {
	a.look(context.Background(), map[string]int64{})
	return strings.Join(a.TrayLines(), "|")
}

func TestRemote(t *testing.T) {
	srvDir := t.TempDir()
	ui, l, _ := server(t, srvDir, "a long password", "127.0.0.1:0")
	addr := l.Addr().String()
	keys := fakeKeys{}
	a, _ := testApp(t, keys)

	f, err := Probe(context.Background(), addr)
	if err != nil || !f.Secure || f.Trusted || f.Fingerprint != ui.Fingerprint() {
		t.Fatalf("probe: %+v %v", f, err)
	}
	b, _ := json.Marshal(map[string]string{"name": "NAS", "url": f.URL, "pin": f.Fingerprint})
	_, out := do(a, "POST", "/desktop/remotes/add", "", string(b))
	id, _ := out["id"].(string)
	if id == "" {
		t.Fatal("add:", out)
	}
	if code, _ := do(a, "GET", "/api/settings", id, ""); code != 401 {
		t.Error("before signing in:", code)
	}
	a.setActive(id)
	if got := strings.Join(a.TrayLines(), "|"); got != "NAS: …" {
		t.Error("tray, not asked yet:", got)
	}
	if got := trayAfterLook(a); got != "NAS: password needed" {
		t.Error("tray, before signing in:", got)
	}
	select { // setActive's own request
	case <-a.lookc:
	default:
	}
	if code, _ := do(a, "POST", "/api/login", id, `{"password":"wrong password","remember":true}`); code != 403 || len(keys) != 0 {
		t.Error("wrong password:", code, keys)
	}
	if code, out := do(a, "POST", "/api/login", id, `{"password":"a long password","remember":true}`); code != 200 {
		t.Fatal("login:", code, out)
	}
	if keys[id] != "a long password" {
		t.Error("the password was not remembered:", keys)
	}
	if code, _ := do(a, "GET", "/api/settings", id, ""); code != 200 {
		t.Error("after signing in:", code)
	}
	if raw, _ := os.ReadFile(filepath.Join(a.local.dir, "desktop.json")); bytes.Contains(raw, []byte("a long password")) {
		t.Error("the password is in the client's own file")
	}

	select {
	case <-a.lookc: // the tray does not wait for its turn
	default:
		t.Error("signing in did not refresh the tray")
	}
	if got := trayAfterLook(a); !strings.Contains(got, "↓") {
		t.Error("tray, signed in:", got)
	}

	// The server restarts and forgets its sessions: the client signs in
	// again by itself.
	l.Close()
	if code, out := do(a, "GET", "/api/settings", id, ""); code != 502 || out["lost"] != true {
		t.Error("server down:", code, out)
	}
	_, l, _ = server(t, srvDir, "", addr)
	if code, _ := do(a, "GET", "/api/settings", id, ""); code != 200 {
		t.Error("after a restart of the server:", code)
	}

	// Something else answers at the address: it gets nothing.
	l.Close()
	_, _, _ = server(t, t.TempDir(), "another password", addr)
	a.dropSession(id)
	if code, out := do(a, "POST", "/api/login", id, `{"password":"a long password"}`); code != 502 || out["code"] != "pin" {
		t.Error("another certificate:", code, out)
	}
	do(a, "POST", "/desktop/remotes/remove", "", `{"id":"`+id+`"}`)
	if len(keys) != 0 || len(a.Config().Remotes) != 0 {
		t.Error("something is left of a removed server:", keys, a.Config().Remotes)
	}
}

// A server saved as encrypted is never spoken to in clear text, and a
// redirect is not followed with the password.
func TestNoDowngrade(t *testing.T) {
	got := make(chan string, 10)
	plain := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		got <- string(b)
		http.Redirect(w, r, "/elsewhere", http.StatusTemporaryRedirect)
	}))
	defer plain.Close()
	host := strings.TrimPrefix(plain.URL, "http://")
	s := newSession(Remote{ID: "x", URL: "https://" + host, Pin: "AAAA"}, "secret password")
	if _, err := s.call(context.Background(), "GET", "/api/overview", nil); err == nil {
		t.Error("a plain server answered an encrypted call")
	}
	select {
	case b := <-got:
		t.Error("the plain server received", b)
	default:
	}
	s = newSession(Remote{ID: "x", URL: plain.URL}, "")
	if a, err := s.send(context.Background(), "POST", "/api/login", []byte("once")); err != nil || a.code != 307 || len(got) != 1 {
		t.Error("redirect:", a.code, err, len(got))
	}
}

func TestLocalCallsNameTheirKMule(t *testing.T) {
	a, _ := testApp(t, fakeKeys{})
	if code, out := do(a, "GET", "/api/settings", LocalID, ""); code != 503 || out["code"] != "off" {
		t.Error("local KMule not running:", code, out)
	}
	if code, _ := do(a, "GET", "/api/settings", "", ""); code == 200 {
		t.Error("a call that names no KMule was answered")
	}
	r := httptest.NewRequest("POST", "/desktop/quit", nil)
	w := httptest.NewRecorder()
	a.Handler().ServeHTTP(w, r)
	if w.Code != 403 {
		t.Error("a call without the header:", w.Code)
	}
}

func TestLinks(t *testing.T) {
	const good = "ed2k://|file|Some%20file.iso|1024|31D6CFE0D16AE931B73C59D7E0C089C0|/"
	for _, s := range []string{good, strings.ReplaceAll(good, "|", "%7C"), "ed2k:///" + strings.TrimPrefix(good, "ed2k://"), strings.ReplaceAll(good, "%20", " ")} {
		l, err := ParseLink(s)
		if err != nil || l.Name != "Some file.iso" || l.Size != 1024 || strings.ContainsAny(l.Link, " \n") {
			t.Errorf("%s: %+v %v", s, l, err)
		}
	}
	for _, s := range []string{"ed2k://|server|1.2.3.4|4661|/", "ed2k://|serverlist|http://x/server.met|/", "http://x", ""} {
		if _, err := ParseLink(s); err == nil {
			t.Error("accepted:", s)
		}
	}
	// What follows --link is never read as an option.
	link, rest := LinkFromArgs([]string{"--hidden", "--link", `ed2k://|file|x" --data`, `\\evil\share`, `"`})
	if len(rest) != 1 || rest[0] != "--hidden" || !strings.Contains(link, `\\evil\share`) {
		t.Errorf("%q %q", link, rest)
	}
}

func TestParseAddress(t *testing.T) {
	for in, want := range map[string]string{
		"nas": "https://nas:4711 http://nas:4711", "10.0.0.2:5000": "https://10.0.0.2:5000 http://10.0.0.2:5000",
		"https://kmule.example.org/": "https://kmule.example.org:443", "http://10.0.0.2": "http://10.0.0.2:80",
		"[fd00::2]:4711": "https://[fd00::2]:4711 http://[fd00::2]:4711", "fd00::2": "https://[fd00::2]:4711 http://[fd00::2]:4711",
		"ftp://x": "", "": "", "x/path": "", "user@host": "", "host:99999": "", "https://a b": "",
	} {
		got, err := ParseAddress(in)
		if s := strings.Join(got, " "); s != want || (want == "") != (err != nil) {
			t.Errorf("%q: %q %v, want %q", in, s, err, want)
		}
	}
}

// A preview of a server's file: a player on this computer reads pieces of
// it with no password, and only of that file.
func TestMedia(t *testing.T) {
	dir := t.TempDir()
	content := bytes.Repeat([]byte("0123456789"), 5000)
	os.MkdirAll(filepath.Join(dir, "incoming"), 0o755)
	os.WriteFile(filepath.Join(dir, "incoming", "film \"1\".mkv"), content, 0o644)
	t.Setenv("KMULE_TCP_PORT", "47662")
	t.Setenv("KMULE_UDP_PORT", "47672")
	a, d := testApp(t, fakeKeys{"r": "a long password"})
	_, l, eng := server(t, dir, "a long password", "127.0.0.1:0")
	hash := shareFile(t, eng)
	a.conf.update(func(c *Config) {
		c.Remotes = []Remote{{ID: "r", Name: "NAS", URL: "http://" + l.Addr().String(), Remember: true}}
	})

	code, out := do(a, "POST", "/desktop/media", "r", `{"hash":"`+hash+`"}`)
	link, _ := out["url"].(string)
	if code != 200 || !strings.HasPrefix(link, "http://127.0.0.1:") {
		t.Fatal(code, out)
	}
	req, _ := http.NewRequest("GET", link+"?r=2-1700000000", nil) // the page adds a number when it opens the player again
	req.Header.Set("Range", "bytes=100-119")
	r, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(r.Body)
	r.Body.Close()
	if r.StatusCode != 206 || string(b) != "01234567890123456789" || r.Header.Get("Content-Range") != "bytes 100-119/50000" {
		t.Error(r.StatusCode, string(b), r.Header)
	}
	bad := strings.Replace(link, "127.0.0.1", "localhost", 1)
	for _, u := range []string{bad, link[:strings.LastIndex(link, "/")-3] + "/x"} {
		if r, err := http.Get(u); err == nil && r.StatusCode != 404 {
			t.Error(u, r.StatusCode)
		}
	}
	if code, out := do(a, "POST", "/desktop/play", "r", `{"hash":"`+hash+`"}`); code != 200 || len(d.opened) != 1 {
		t.Fatal(code, out, d.opened)
	}
	if list, _ := os.ReadFile(d.opened[0]); !strings.Contains(string(list), link) {
		t.Error(string(list))
	}
}

func shareFile(t *testing.T, eng *engine.Engine) string {
	t.Helper()
	if err := eng.Start(); err != nil {
		t.Skip("the test ports are taken:", err)
	}
	t.Cleanup(eng.Stop)
	for i := 0; i < 100; i++ {
		if _, files := eng.Shared(); len(files) > 0 {
			if _, err := ed2k.ParseHash(files[0].Hash); err == nil {
				return files[0].Hash
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatal("the file was never shared")
	return ""
}

func TestAnnounce(t *testing.T) {
	a, d := testApp(t, fakeKeys{})
	a.conf.update(func(c *Config) { c.Language = "en" })
	ev := func(n int) (out []engine.Event) {
		for i := 0; i < n; i++ {
			out = append(out, engine.Event{Kind: "completed", Name: "a.iso"})
		}
		return
	}
	a.announce(a.Config(), "", ev(1))
	a.announce(a.Config(), "NAS", ev(9))
	if strings.Join(d.notes, "\n") != "Download complete: a.iso\nDownload complete · NAS: 9 files" {
		t.Errorf("%q", d.notes)
	}
}

func TestPickFrom(t *testing.T) {
	a, _ := testApp(t, fakeKeys{})
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	there := filepath.Join(home, "a", "b")
	os.MkdirAll(there, 0o755)
	for path, want := range map[string]string{there: there, filepath.Join(there, "gone", "too"): there, "": home, "relative": home} {
		b, _ := json.Marshal(map[string]string{"path": path})
		if _, out := do(a, "POST", "/desktop/pick", "", string(b)); out["path"] != want {
			t.Errorf("%q opens on %v, not %s", path, out["path"], want)
		}
	}
}
