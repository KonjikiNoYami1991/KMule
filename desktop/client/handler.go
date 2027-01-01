package client

import (
	"bytes"
	"context"
	"embed"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"kmule/internal/web"
)

//go:embed page
var pageFiles embed.FS

// connHeader names the KMule a request of the page is meant for. The page
// says it on every call, so that an action started while the user switches
// can never land on another KMule.
const connHeader = "X-KMule-Conn"

// Handler serves the window: the interface of KMule with the client's own
// script, the client's calls under /desktop/, and /api/ passed to the KMule
// named by the request. It is called inside the process only.
func (a *App) Handler() http.Handler {
	mux := http.NewServeMux()
	static := http.FileServerFS(web.Static())
	page, _ := fs.Sub(pageFiles, "page")
	mux.Handle("/", static)
	index := func(w http.ResponseWriter, r *http.Request) {
		b, _ := fs.ReadFile(web.Static(), "index.html")
		b = bytes.Replace(b, []byte(`<link rel="stylesheet" href="style.css">`), []byte(`<link rel="stylesheet" href="style.css"><link rel="stylesheet" href="desktop.css">`), 1)
		b = bytes.Replace(b, []byte(`<script src="app.js"></script>`), []byte(`<script src="desktop.js"></script><script src="app.js"></script>`), 1)
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write(b)
	}
	mux.HandleFunc("/{$}", index)
	mux.HandleFunc("/index.html", index)
	// The interface follows the system's light or dark choice; here the user
	// may fix one. The rules are the same, the condition before them is not.
	mux.HandleFunc("/style.css", func(w http.ResponseWriter, r *http.Request) {
		b, _ := fs.ReadFile(web.Static(), "style.css")
		if th := a.conf.get().Theme; th != "system" {
			when := "not all"
			if th == "light" {
				when = "all"
			}
			b = bytes.ReplaceAll(b, []byte("(prefers-color-scheme: light)"), []byte(when))
			b = append(b, []byte("\n:root { color-scheme: "+map[bool]string{true: "light", false: "dark"}[th == "light"]+"; }\n")...)
		}
		w.Header().Set("Content-Type", "text/css; charset=utf-8")
		w.Write(b)
	})
	mux.Handle("/desktop.js", http.FileServerFS(page))
	mux.Handle("/desktop.css", http.FileServerFS(page))
	mux.HandleFunc("/api/", a.pass2kmule)
	a.calls(mux)
	a.mediaCalls(mux)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", "default-src 'self'; media-src 'self' http://127.0.0.1:*; img-src 'self' http://127.0.0.1:*; frame-ancestors 'none'; base-uri 'none'; form-action 'self'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Cache-Control", "no-store")
		if r.Method != http.MethodGet && r.Header.Get("X-KMule") != "1" {
			fail(w, 403, "missing X-KMule header", "")
			return
		}
		mux.ServeHTTP(w, r)
	})
}

func reply(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	if v == nil {
		v = map[string]bool{"ok": true}
	}
	json.NewEncoder(w).Encode(v)
}

func fail(w http.ResponseWriter, code int, msg, kind string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(map[string]any{"error": msg, "code": kind, "lost": kind == "lost" || kind == "pin" || kind == "off"})
}

// pass2kmule hands a call of the page to the KMule it names.
func (a *App) pass2kmule(w http.ResponseWriter, r *http.Request) {
	id := r.Header.Get(connHeader)
	if id == LocalID {
		h := a.local.handler()
		if h == nil {
			fail(w, 503, "KMule is not running on this computer", "off")
			return
		}
		h.ServeHTTP(w, r)
		return
	}
	if r.Method == http.MethodGet && dataPath.MatchString(r.URL.Path) { // the start of a text file
		a.stream(w, r, id, r.URL.Path, "application/octet-stream")
		return
	}
	s, err := a.session(id)
	if err != nil {
		fail(w, 404, err.Error(), "lost")
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20+1))
	if err != nil || len(body) > 1<<20 {
		fail(w, 413, "the request is too large", "")
		return
	}
	path := r.URL.EscapedPath()
	if r.URL.RawQuery != "" {
		path += "?" + r.URL.RawQuery
	}
	ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
	defer cancel()
	ans, err := s.call(ctx, r.Method, path, body)
	if err != nil {
		var pe errPin
		if errors.As(err, &pe) {
			fail(w, 502, pe.Error(), "pin")
			return
		}
		fail(w, 502, plainError(err).Error(), "lost")
		return
	}
	if ans.code == 200 && r.Method == http.MethodPost {
		a.notePassword(s, r.URL.Path, body)
	}
	kind := "application/json"
	if !strings.HasPrefix(ans.kind, kind) { // a proxy's error page, for example: never shown as a page
		fail(w, 502, "the server did not answer as KMule does (HTTP "+http.StatusText(ans.code)+")", "lost")
		return
	}
	w.Header().Set("Content-Type", kind)
	w.WriteHeader(ans.code)
	w.Write(ans.body)
}

// notePassword keeps the password that has just been accepted, for the next
// sign-in: in memory, and in the system's key store if the user wants.
func (a *App) notePassword(s *session, path string, body []byte) {
	var in struct {
		Password string
		New      string
		Remember *bool
	}
	json.Unmarshal(body, &in)
	switch path {
	case "/api/login", "/api/setup":
	case "/api/password":
		in.Password = in.New
	case "/api/logout":
		s.forget()
		a.lookSoon()
		return
	default:
		return
	}
	s.accepted(in.Password)
	a.lookSoon()
	r, ok := a.remote(s.r.ID)
	if !ok {
		return
	}
	remember := r.Remember
	if in.Remember != nil {
		remember = *in.Remember
	}
	if remember {
		if err := a.pass.Set(r.ID, in.Password); err != nil {
			remember = false
			a.mu.Lock()
			a.linkErrs = append(a.linkErrs, a.Text("desk_nostore"))
			a.mu.Unlock()
			a.changed()
		}
	} else if r.Remember {
		a.pass.Delete(r.ID)
	}
	a.conf.update(func(c *Config) {
		for i := range c.Remotes {
			if c.Remotes[i].ID == r.ID {
				c.Remotes[i].Remember = remember
			}
		}
	})
}

type remoteView struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	URL      string `json:"url"`
	Secure   bool   `json:"secure"`
	Pin      string `json:"pin"`
	Remember bool   `json:"remember"`
}

func (a *App) state() map[string]any {
	c := a.conf.get()
	remotes := []remoteView{}
	for _, r := range c.Remotes {
		remotes = append(remotes, remoteView{r.ID, r.Name, r.URL, strings.HasPrefix(r.URL, "https:"), r.Pin, r.Remember})
	}
	sup, ours := a.desk.Ed2k()
	tray, auto, local := a.desk.HasTray(), a.desk.AutostartOn(), a.local.status()
	a.mu.Lock()
	defer a.mu.Unlock()
	notes := a.linkErrs
	a.linkErrs = nil
	return map[string]any{"rev": a.rev, "platform": Platform(), "active": c.Active, "remotes": remotes, "local_run": c.LocalRun, "local": local,
		"web_on": c.WebOn, "web_lan": c.WebLAN, "web_port": c.WebPort, "keep_open": c.KeepOpen, "notify": c.Notify, "theme": c.Theme, "tray": tray,
		"autostart": auto, "start_quiet": c.StartQuiet, "ed2k": sup, "ed2k_ours": ours, "links": append([]Link{}, a.links...), "notes": append([]string{}, notes...)}
}

func (a *App) calls(mux *http.ServeMux) {
	type input struct {
		ID, Name, URL, Pin, Address, Title, Path, Hash, Language string
		On, Open, LAN                                            bool
		Port                                                     int
		Key                                                      string
		Links                                                    []string
	}
	post := func(path string, f func(ctx context.Context, in input) (any, error)) {
		mux.HandleFunc("POST /desktop/"+path, func(w http.ResponseWriter, r *http.Request) {
			var in input
			if err := json.NewDecoder(io.LimitReader(r.Body, 8<<20)).Decode(&in); err != nil && !errors.Is(err, io.EOF) {
				fail(w, 400, "bad request", "")
				return
			}
			v, err := f(r.Context(), in)
			if err != nil {
				fail(w, 400, err.Error(), "")
				return
			}
			reply(w, v)
		})
	}
	mux.HandleFunc("GET /desktop/state", func(w http.ResponseWriter, r *http.Request) { reply(w, a.state()) })
	// wait answers when something changed, or after a while.
	mux.HandleFunc("GET /desktop/wait", func(w http.ResponseWriter, r *http.Request) {
		a.mu.Lock()
		rev, c := a.rev, a.revc
		a.mu.Unlock()
		if r.URL.Query().Get("rev") == itoa(rev) {
			select {
			case <-c:
			case <-r.Context().Done():
			case <-time.After(20 * time.Second):
			}
		}
		reply(w, a.state())
	})
	post("probe", func(ctx context.Context, in input) (any, error) { return Probe(ctx, in.Address) })
	post("remotes/add", func(_ context.Context, in input) (any, error) {
		urls, err := ParseAddress(in.URL)
		if err != nil || len(urls) != 1 || urls[0] != in.URL {
			return nil, errors.New("the address is not valid")
		}
		name := strings.Join(strings.Fields(cut(in.Name, 60)), " ")
		if name == "" {
			name = hostOf(in.URL)
		}
		r := Remote{ID: newID(), Name: name, URL: in.URL, Pin: in.Pin}
		err = a.conf.update(func(c *Config) { c.Remotes = append(c.Remotes, r) })
		return map[string]string{"id": r.ID}, err
	})
	post("remotes/remove", func(_ context.Context, in input) (any, error) {
		a.pass.Delete(in.ID)
		err := a.conf.update(func(c *Config) {
			var keep []Remote
			for _, r := range c.Remotes {
				if r.ID != in.ID {
					keep = append(keep, r)
				}
			}
			c.Remotes = keep
			if c.Active == in.ID {
				c.Active = ""
				if c.LocalRun {
					c.Active = LocalID
				}
			}
		})
		a.dropSession(in.ID)
		a.desk.SetTitle(a.Title())
		return nil, err
	})
	// trust accepts the certificate a known server shows now.
	post("remotes/trust", func(_ context.Context, in input) (any, error) {
		err := a.conf.update(func(c *Config) {
			for i := range c.Remotes {
				if c.Remotes[i].ID == in.ID {
					c.Remotes[i].Pin = in.Pin
				}
			}
		})
		a.dropSession(in.ID)
		return nil, err
	})
	post("active", func(_ context.Context, in input) (any, error) { return nil, a.setActive(in.ID) })
	post("local", func(_ context.Context, in input) (any, error) {
		if err := a.conf.update(func(c *Config) { c.LocalRun = in.On }); err != nil {
			return nil, err
		}
		if !in.On {
			a.local.stop()
			a.changed()
			return nil, nil
		}
		err := a.local.start(a.conf.get())
		a.changed()
		return nil, err
	})
	post("web", func(_ context.Context, in input) (any, error) {
		if in.Port < 1 || in.Port > 65535 {
			return nil, errors.New("the port must be between 1 and 65535")
		}
		if err := a.conf.update(func(c *Config) { c.WebOn, c.WebLAN, c.WebPort = in.On, in.LAN, in.Port }); err != nil {
			return nil, err
		}
		a.local.applyWeb(a.conf.get())
		if st := a.local.status(); st.WebErr != "" {
			return nil, errors.New(st.WebErr)
		}
		return nil, nil
	})
	post("pref", func(_ context.Context, in input) (any, error) {
		switch in.Key {
		case "keep_open":
			return nil, a.conf.update(func(c *Config) { c.KeepOpen = in.On })
		case "notify":
			return nil, a.conf.update(func(c *Config) { c.Notify = in.On })
		case "start_quiet":
			return nil, a.conf.update(func(c *Config) { c.StartQuiet = in.On })
		case "autostart":
			return nil, a.desk.Autostart(in.On)
		case "ed2k":
			old, err := a.desk.SetEd2k(in.On, a.conf.get().OldEd2k)
			if err != nil {
				return nil, err
			}
			return nil, a.conf.update(func(c *Config) { c.OldEd2k = old })
		}
		return nil, errors.New("unknown setting")
	})
	post("language", func(_ context.Context, in input) (any, error) {
		if !codeForm.MatchString(in.Language) {
			return nil, errors.New("unknown language")
		}
		err := a.conf.update(func(c *Config) { c.Language = in.Language })
		a.desk.SetTitle(a.Title())
		return nil, err
	})
	post("theme", func(_ context.Context, in input) (any, error) {
		if in.Key != "dark" && in.Key != "light" && in.Key != "system" {
			return nil, errors.New("unknown theme")
		}
		return nil, a.conf.update(func(c *Config) { c.Theme = in.Key })
	})
	post("pick", func(_ context.Context, in input) (any, error) {
		p, err := a.desk.PickFolder(cut(in.Title, 200), a.pickFrom(in.Path))
		return map[string]string{"path": p}, err
	})
	// file shows a finished file of the local KMule in its folder, or opens
	// it if it is of a kind that cannot run anything.
	post("file", func(_ context.Context, in input) (any, error) {
		eng := a.local.engine()
		if eng == nil {
			return nil, errors.New("KMule is not running on this computer")
		}
		_, files := eng.Shared()
		for _, f := range files {
			if f.Hash == in.Hash {
				if in.Open && Openable(f.Path) {
					return nil, a.desk.Open(f.Path)
				}
				return nil, a.desk.Reveal(f.Path)
			}
		}
		return nil, errors.New("this file is no longer there")
	})
	post("folder", func(_ context.Context, in input) (any, error) {
		eng := a.local.engine()
		if eng == nil {
			return nil, errors.New("KMule is not running on this computer")
		}
		set := eng.GetSettings()
		if in.Key == "temp" {
			return nil, a.desk.Open(set.TempDir)
		}
		return nil, a.desk.Open(set.IncomingDir)
	})
	// links closes the question about links from outside. The page adds the
	// ones accepted itself, to the KMule the user chose.
	post("links", func(_ context.Context, in input) (any, error) {
		done := map[string]bool{}
		for _, l := range in.Links {
			done[l] = true
		}
		a.mu.Lock()
		keep := a.links[:0]
		for _, l := range a.links {
			if !done[l.Link] {
				keep = append(keep, l)
			}
		}
		a.links = keep
		a.mu.Unlock()
		return nil, nil
	})
	// offer takes links dropped on the window or pasted into it.
	post("offer", func(_ context.Context, in input) (any, error) {
		if len(in.Links) > maxLinks {
			in.Links = in.Links[:maxLinks]
		}
		a.OfferLinks(in.Links...)
		return nil, nil
	})
	post("quit", func(_ context.Context, in input) (any, error) {
		go func() { time.Sleep(100 * time.Millisecond); a.desk.Quit() }()
		return nil, nil
	})
}

func itoa(n int) string { b, _ := json.Marshal(n); return string(b) }

// Openable tells the kinds of file that open in a viewer or a player.
// Anything else, programs and scripts above all, is only shown in its
// folder: a name on this network proves nothing about what is inside.
func Openable(path string) bool {
	switch strings.ToLower(strings.TrimPrefix(filepath.Ext(path), ".")) {
	case "mkv", "mp4", "m4v", "avi", "mov", "mpg", "mpeg", "ts", "webm", "ogv", "mp3", "flac", "ogg", "oga", "opus", "m4a", "aac", "wav",
		"jpg", "jpeg", "png", "gif", "webp", "bmp", "tif", "tiff", "pdf", "epub", "txt", "srt", "nfo", "cbz", "cbr", "zip", "rar", "7z":
		return true
	}
	return false
}
