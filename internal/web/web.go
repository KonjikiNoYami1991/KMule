// Package web serves KMule's interface and its JSON API.
package web

import (
	"bytes"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"kmule/internal/arr"
	"kmule/internal/ed2k"
	"kmule/internal/engine"
	"kmule/internal/vpn"
)

//go:embed static
var staticFiles embed.FS

const (
	sessionCookie = "kmule_session"
	sessionLife   = 30 * 24 * time.Hour
	pbkdfRounds   = 600_000
	// apiLevel grows when the calls of the interface change in a way that a
	// desktop client of another version has to know about.
	apiLevel = 1
)

type authFile struct {
	Salt      string `json:"salt,omitempty"`
	Hash      string `json:"hash,omitempty"`
	SetupCode string `json:"setup_code,omitempty"`
}

// Server is the HTTP side of KMule.
type Server struct {
	eng      *engine.Engine
	authPath string
	mu       sync.Mutex
	auth     authFile
	sessions map[string]time.Time
	failures map[string][]time.Time
	delta    deltas
	cert     *tls.Certificate // nil when none could be made: HTTP only
	links    previewLinks
}

// Static holds the files of the interface, for the desktop client.
func Static() fs.FS {
	f, _ := fs.Sub(staticFiles, "static")
	return f
}

// New loads the password state. On a fresh install it creates the one-time
// setup code that the first visitor must enter to choose the password.
func New(eng *engine.Engine, dataDir string) (*Server, error) {
	s := &Server{eng: eng, authPath: filepath.Join(dataDir, "auth.json"), sessions: map[string]time.Time{}, failures: map[string][]time.Time{}}
	if b, err := os.ReadFile(s.authPath); err == nil {
		if err := json.Unmarshal(b, &s.auth); err != nil {
			return nil, err
		}
	}
	if s.auth.Hash == "" && s.auth.SetupCode == "" {
		s.auth.SetupCode = randomString(5)
		if err := s.saveAuth(); err != nil {
			return nil, err
		}
	}
	cert, err := loadCert(dataDir)
	if err != nil {
		eng.Logf("no HTTPS for the web interface: %v", err)
	}
	s.cert = cert
	return s, nil
}

// SetupCode is the one-time code, or "" once a password exists.
func (s *Server) SetupCode() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.auth.SetupCode
}

func randomString(n int) string {
	b := make([]byte, n)
	rand.Read(b)
	return strings.ToLower(base64.RawURLEncoding.EncodeToString(b))
}

func (s *Server) saveAuth() error {
	b, _ := json.Marshal(s.auth)
	tmp := s.authPath + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.authPath)
}

func hashPassword(password, salt string) string {
	key, _ := pbkdf2.Key(sha256.New, password, []byte(salt), pbkdfRounds, 32)
	return base64.RawStdEncoding.EncodeToString(key)
}

func (s *Server) setPassword(password string) error {
	if len(password) < 8 {
		return errors.New("the password needs at least 8 characters")
	}
	s.auth.Salt = randomString(16)
	s.auth.Hash = hashPassword(password, s.auth.Salt)
	s.auth.SetupCode = ""
	s.sessions = map[string]time.Time{}
	return s.saveAuth()
}

func (s *Server) checkPassword(password string) bool {
	if s.auth.Hash == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(hashPassword(password, s.auth.Salt)), []byte(s.auth.Hash)) == 1
}

// Handler returns the HTTP handler.
func (s *Server) Handler() http.Handler { return s.handler(false) }

// OwnerHandler answers without a password. It is for the desktop client,
// which calls it inside its own process: it must never be put on a port.
func (s *Server) OwnerHandler() http.Handler { return s.handler(true) }

func (s *Server) handler(owner bool) http.Handler {
	mux := http.NewServeMux()
	mux.Handle("GET /", http.FileServerFS(Static()))
	arrHandler := arr.New(s.eng).Handler() // Sonarr, Radarr and the like: their own key, off by default
	mux.Handle("GET /arr/", arrHandler)
	mux.Handle("POST /arr/", arrHandler)

	mux.HandleFunc("GET /api/state", func(w http.ResponseWriter, r *http.Request) { s.state(w, r, owner) })
	mux.HandleFunc("POST /api/setup", s.setup)
	mux.HandleFunc("POST /api/login", s.login)
	mux.HandleFunc("POST /api/logout", s.logout)

	a := func(pattern string, h http.HandlerFunc) {
		if !owner {
			h = s.requireLogin(h)
		}
		mux.HandleFunc(pattern, h)
	}
	a("GET /api/events", func(w http.ResponseWriter, r *http.Request) {
		since, err := strconv.ParseInt(r.URL.Query().Get("since"), 10, 64)
		if err != nil {
			since = -1 // only where the events are now
		}
		last, events := s.eng.Events(since)
		reply(w, map[string]any{"last": last, "events": events})
	})
	a("GET /api/overview", func(w http.ResponseWriter, r *http.Request) { reply(w, s.eng.Overview()) })
	a("GET /api/downloads", s.downloads)
	a("POST /api/downloads", s.addDownloads)
	a("POST /api/downloads/bulk", s.downloadBulk)
	a("POST /api/downloads/{hash}/{action}", s.downloadAction)
	a("DELETE /api/downloads/{hash}", s.downloadAction)
	a("GET /api/shared", func(w http.ResponseWriter, r *http.Request) {
		folders, files := s.eng.Shared()
		reply(w, map[string]any{"folders": folders, "files": files})
	})
	a("POST /api/shared/bulk", s.sharedBulk)
	a("POST /api/bans/remove", func(w http.ResponseWriter, r *http.Request) {
		var in struct{ Address string }
		if json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(&in) != nil || in.Address == "" {
			fail(w, 400, "bad request")
			return
		}
		s.eng.Unban(in.Address)
		reply(w, nil)
	})
	a("GET /api/settings", func(w http.ResponseWriter, r *http.Request) { reply(w, s.eng.GetSettings()) })
	a("PUT /api/settings", s.putSettings)
	a("POST /api/orphans/delete", func(w http.ResponseWriter, r *http.Request) {
		var in struct{ Name string }
		if json.NewDecoder(r.Body).Decode(&in) != nil {
			fail(w, 400, "bad request")
			return
		}
		if err := s.eng.DeleteOrphan(in.Name); err != nil {
			fail(w, 404, err.Error())
			return
		}
		reply(w, nil)
	})
	a("POST /api/shares/rescan", func(w http.ResponseWriter, r *http.Request) {
		s.eng.RescanShares()
		reply(w, map[string]any{"ok": true})
	})
	a("POST /api/shares/add", s.changeShare(true))
	a("POST /api/shares/remove", s.changeShare(false))
	a("GET /api/serverlists", func(w http.ResponseWriter, r *http.Request) { reply(w, engine.ServerListSources) })
	a("POST /api/search", s.search)
	a("GET /api/search", func(w http.ResponseWriter, r *http.Request) { reply(w, s.eng.Searches()) })
	a("DELETE /api/search/{id}", func(w http.ResponseWriter, r *http.Request) {
		id, _ := strconv.Atoi(r.PathValue("id"))
		s.eng.CloseSearch(id)
		reply(w, nil)
	})
	a("POST /api/ipfilter/update", func(w http.ResponseWriter, r *http.Request) {
		go s.eng.UpdateIPFilter() // the list is large; the page follows the progress in the overview
		reply(w, nil)
	})
	a("GET /api/vpn", func(w http.ResponseWriter, r *http.Request) { reply(w, s.eng.VPN()) })
	a("PUT /api/vpn", s.vpnSettings)
	a("POST /api/vpn/profiles", func(w http.ResponseWriter, r *http.Request) {
		if !vpn.Supported {
			fail(w, 400, noVPN)
			return
		}
		var in struct{ Name, Ovpn, User, Password string }
		if json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&in) != nil {
			fail(w, 400, "bad request")
			return
		}
		p, err := s.eng.VPNStore().Import(in.Name, in.Ovpn, in.User, in.Password)
		if err != nil {
			fail(w, 400, err.Error())
			return
		}
		reply(w, p)
	})
	a("DELETE /api/vpn/profiles/{id}", func(w http.ResponseWriter, r *http.Request) {
		if err := s.eng.VPNStore().Remove(r.PathValue("id")); err != nil {
			fail(w, 404, err.Error())
			return
		}
		reply(w, nil)
	})
	a("POST /api/vpn/return", func(w http.ResponseWriter, r *http.Request) {
		s.eng.VPNStore().Update(func(set *vpn.Settings) error { set.ReturnNow = time.Now().UnixNano(); return nil })
		reply(w, nil)
	})
	a("POST /api/dns/test", func(w http.ResponseWriter, r *http.Request) {
		var in struct{ Name string }
		if json.NewDecoder(r.Body).Decode(&in) != nil || in.Name == "" || len(in.Name) > 253 {
			fail(w, 400, "give a host name")
			return
		}
		reply(w, s.eng.ResolveTest(strings.TrimSpace(in.Name)))
	})
	a("GET /api/transfers", func(w http.ResponseWriter, r *http.Request) { reply(w, s.eng.Transfers()) })
	a("GET /api/downloads/{hash}", func(w http.ResponseWriter, r *http.Request) {
		h, err := ed2k.ParseHash(r.PathValue("hash"))
		if err != nil {
			fail(w, 400, err.Error())
			return
		}
		d, err := s.eng.DownloadDetail(h)
		if err != nil {
			fail(w, 404, err.Error())
			return
		}
		reply(w, d)
	})
	a("POST /api/server/reconnect", func(w http.ResponseWriter, r *http.Request) { s.eng.Reconnect(); reply(w, nil) })
	a("POST /api/arr/key", func(w http.ResponseWriter, r *http.Request) { reply(w, map[string]string{"key": s.eng.NewArrKey()}) })
	a("POST /api/arr/apps/test", func(w http.ResponseWriter, r *http.Request) {
		var in struct{ URL, Key string }
		if json.NewDecoder(r.Body).Decode(&in) != nil {
			fail(w, 400, "bad request")
			return
		}
		st, err := s.eng.ArrTestApp(r.Context(), in.URL, in.Key)
		if err != nil {
			fail(w, 400, err.Error())
			return
		}
		reply(w, st)
	})
	a("POST /api/arr/apps/link", func(w http.ResponseWriter, r *http.Request) {
		var in struct{ URL, Key, Own string }
		if json.NewDecoder(r.Body).Decode(&in) != nil {
			fail(w, 400, "bad request")
			return
		}
		st, err := s.eng.ArrLinkApp(r.Context(), in.URL, in.Key, in.Own)
		if err != nil {
			fail(w, 400, err.Error())
			return
		}
		reply(w, st)
	})
	a("GET /api/arr/givenup", func(w http.ResponseWriter, r *http.Request) { reply(w, s.eng.ArrGivenUp()) })
	a("GET /api/log", func(w http.ResponseWriter, r *http.Request) { reply(w, s.eng.Log()) })
	a("POST /api/password", func(w http.ResponseWriter, r *http.Request) { s.changePassword(w, r, owner) })
	s.previewRoutes(mux, a)
	return secure(mux)
}

// secure adds the headers that keep the interface from being framed or fed
// foreign scripts, and requires a custom header on every change: browsers
// do not let other sites send it, which stops cross-site requests.
func secure(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", "default-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		if strings.HasPrefix(r.URL.Path, "/api/") {
			h.Set("Cache-Control", "no-store")
			if r.Method != http.MethodGet && r.Header.Get("X-KMule") != "1" {
				fail(w, http.StatusForbidden, "missing X-KMule header")
				return
			}
		}
		r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
		next.ServeHTTP(w, r)
	})
}

func reply(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	if v == nil {
		v = map[string]bool{"ok": true}
	}
	json.NewEncoder(w).Encode(v)
}

func fail(w http.ResponseWriter, code int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(map[string]string{"error": msg})
}

// cookieName keeps the sessions of HTTP and HTTPS apart: a browser refuses
// to let an HTTP page replace a cookie that HTTPS has marked as secure.
func cookieName(r *http.Request) string {
	if overTLS(r) {
		return sessionCookie + "_tls"
	}
	return sessionCookie
}

func overTLS(r *http.Request) bool {
	return r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https"
}

func (s *Server) loggedIn(r *http.Request) bool {
	c, err := r.Cookie(cookieName(r))
	if err != nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	exp, ok := s.sessions[c.Value]
	if ok && time.Now().After(exp) {
		delete(s.sessions, c.Value)
		return false
	}
	return ok
}

func (s *Server) requireLogin(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.loggedIn(r) {
			fail(w, http.StatusUnauthorized, "login required")
			return
		}
		h(w, r)
	}
}

func (s *Server) startSession(w http.ResponseWriter, r *http.Request) {
	token := randomString(32)
	s.sessions[token] = time.Now().Add(sessionLife)
	http.SetCookie(w, &http.Cookie{Name: cookieName(r), Value: token, Path: "/", HttpOnly: true,
		SameSite: http.SameSiteStrictMode, MaxAge: int(sessionLife.Seconds()),
		Secure: overTLS(r)})
}

func (s *Server) state(w http.ResponseWriter, r *http.Request, owner bool) {
	s.mu.Lock()
	setup := s.auth.Hash == ""
	s.mu.Unlock()
	out := map[string]any{"app": "kmule", "api": apiLevel, "setup_needed": setup && !owner, "logged_in": owner || s.loggedIn(r), "version": engine.Version}
	if out["logged_in"] == true {
		out["fingerprint"] = s.Fingerprint()
	}
	reply(w, out)
}

// throttled limits password and setup-code guesses per client address.
func (s *Server) throttled(r *http.Request) bool {
	ip, _, _ := net.SplitHostPort(r.RemoteAddr)
	now := time.Now()
	recent := s.failures[ip][:0]
	for _, t := range s.failures[ip] {
		if now.Sub(t) < 5*time.Minute {
			recent = append(recent, t)
		}
	}
	s.failures[ip] = recent
	return len(recent) >= 5
}

func (s *Server) noteFailure(r *http.Request) {
	ip, _, _ := net.SplitHostPort(r.RemoteAddr)
	s.failures[ip] = append(s.failures[ip], time.Now())
}

func (s *Server) setup(w http.ResponseWriter, r *http.Request) {
	var in struct{ Code, Password string }
	if json.NewDecoder(r.Body).Decode(&in) != nil {
		fail(w, 400, "bad request")
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case s.auth.Hash != "":
		fail(w, 409, "KMule is already set up")
	case s.throttled(r):
		fail(w, 429, "too many attempts, wait five minutes")
	case subtle.ConstantTimeCompare([]byte(strings.ToLower(strings.TrimSpace(in.Code))), []byte(s.auth.SetupCode)) != 1:
		s.noteFailure(r)
		fail(w, 403, "wrong setup code")
	default:
		if err := s.setPassword(in.Password); err != nil {
			fail(w, 400, err.Error())
			return
		}
		s.startSession(w, r)
		reply(w, nil)
	}
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	var in struct{ Password string }
	if json.NewDecoder(r.Body).Decode(&in) != nil {
		fail(w, 400, "bad request")
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case s.throttled(r):
		fail(w, 429, "too many attempts, wait five minutes")
	case !s.checkPassword(in.Password):
		s.noteFailure(r)
		fail(w, 403, "wrong password")
	default:
		s.startSession(w, r)
		reply(w, nil)
	}
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(cookieName(r)); err == nil {
		s.mu.Lock()
		delete(s.sessions, c.Value)
		s.mu.Unlock()
	}
	http.SetCookie(w, &http.Cookie{Name: cookieName(r), Path: "/", MaxAge: -1, HttpOnly: true, SameSite: http.SameSiteStrictMode, Secure: overTLS(r)})
	reply(w, nil)
}

// changePassword asks for the current password, except from the owner at
// the desktop client, who may be choosing the first one.
func (s *Server) changePassword(w http.ResponseWriter, r *http.Request, owner bool) {
	var in struct{ Old, New string }
	if json.NewDecoder(r.Body).Decode(&in) != nil {
		fail(w, 400, "bad request")
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !owner && s.throttled(r) {
		fail(w, 429, "too many attempts, wait five minutes")
		return
	}
	if !owner && !s.checkPassword(in.Old) {
		s.noteFailure(r)
		fail(w, 403, "wrong current password")
		return
	}
	if err := s.setPassword(in.New); err != nil {
		fail(w, 400, err.Error())
		return
	}
	if !owner {
		s.startSession(w, r)
	}
	reply(w, nil)
}

func (s *Server) addDownloads(w http.ResponseWriter, r *http.Request) {
	var in struct{ Links string }
	if json.NewDecoder(r.Body).Decode(&in) != nil {
		fail(w, 400, "bad request")
		return
	}
	added, errs := 0, []string{}
	for _, field := range strings.Fields(in.Links) {
		if !strings.HasPrefix(strings.ToLower(field), "ed2k://") {
			continue
		}
		if err := s.eng.AddLink(field); err != nil {
			errs = append(errs, err.Error())
		} else {
			added++
		}
	}
	if added == 0 && len(errs) == 0 {
		fail(w, 400, "no ed2k links found")
		return
	}
	reply(w, map[string]any{"added": added, "errors": errs})
}

// downloadBulk applies one action to many downloads in a single request,
// so that a selection of hundreds does not become hundreds of requests.
// sharedBulk sets the priority or PowerShare of shared files.
func (s *Server) sharedBulk(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Hashes     []string
		Priority   string
		PowerShare string
		Times      float64
	}
	if json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&in) != nil || len(in.Hashes) == 0 {
		fail(w, 400, "bad request")
		return
	}
	var hashes []ed2k.Hash
	for _, text := range in.Hashes {
		if h, err := ed2k.ParseHash(text); err == nil {
			hashes = append(hashes, h)
		}
	}
	if err := s.eng.SetSharePref(hashes, in.Priority, in.PowerShare, in.Times); err != nil {
		fail(w, 400, err.Error())
		return
	}
	reply(w, nil)
}

func (s *Server) downloadBulk(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Hashes []string
		Action string
		Value  string
	}
	if json.NewDecoder(r.Body).Decode(&in) != nil || len(in.Hashes) == 0 {
		fail(w, 400, "bad request")
		return
	}
	var do func(ed2k.Hash) error
	switch in.Action {
	case "pause":
		do = func(h ed2k.Hash) error { return s.eng.SetPaused(h, true) }
	case "resume":
		do = func(h ed2k.Hash) error { return s.eng.SetPaused(h, false) }
	case "priority":
		do = func(h ed2k.Hash) error { return s.eng.SetPriority(h, in.Value) }
	case "category":
		do = func(h ed2k.Hash) error { return s.eng.SetCategory(h, in.Value) }
	case "remove":
		do = s.eng.Remove
	default:
		fail(w, 400, "unknown action")
		return
	}
	done, errs := 0, []string{}
	for _, text := range in.Hashes {
		h, err := ed2k.ParseHash(text)
		if err == nil {
			err = do(h)
		}
		if err == nil {
			done++
		} else if len(errs) < 5 {
			errs = append(errs, err.Error())
		}
	}
	reply(w, map[string]any{"done": done, "errors": errs})
}

func (s *Server) downloadAction(w http.ResponseWriter, r *http.Request) {
	h, err := ed2k.ParseHash(r.PathValue("hash"))
	if err != nil {
		fail(w, 400, err.Error())
		return
	}
	switch {
	case r.Method == http.MethodDelete:
		err = s.eng.Remove(h)
	case r.PathValue("action") == "pause":
		err = s.eng.SetPaused(h, true)
	case r.PathValue("action") == "resume":
		err = s.eng.SetPaused(h, false)
	case r.PathValue("action") == "priority" || r.PathValue("action") == "category" || r.PathValue("action") == "previewfirst":
		var in struct{ Value string }
		if json.NewDecoder(r.Body).Decode(&in) != nil {
			fail(w, 400, "bad request")
			return
		}
		if r.PathValue("action") == "priority" {
			err = s.eng.SetPriority(h, in.Value)
		} else if r.PathValue("action") == "previewfirst" {
			err = s.eng.SetPreviewFirst(h, in.Value == "on")
		} else {
			err = s.eng.SetCategory(h, in.Value)
		}
	default:
		err = errors.New("unknown action")
	}
	if err != nil {
		fail(w, 404, err.Error())
		return
	}
	reply(w, nil)
}

func (s *Server) putSettings(w http.ResponseWriter, r *http.Request) {
	var in engine.Settings
	if json.NewDecoder(r.Body).Decode(&in) != nil {
		fail(w, 400, "bad request")
		return
	}
	clean := func(p string) (string, bool) {
		p = strings.TrimSpace(p)
		return filepath.Clean(p), filepath.IsAbs(p)
	}
	var ok1, ok2 bool
	in.TempDir, ok1 = clean(in.TempDir)
	in.IncomingDir, ok2 = clean(in.IncomingDir)
	if !ok1 || !ok2 {
		fail(w, 400, "folders must be absolute paths")
		return
	}
	// The shared folders have their own calls: a settings page that was
	// left open must not put back an old list.
	before := s.eng.GetSettings()
	in.Shares = before.Shares
	if err := s.eng.UpdateSettings(func(set *engine.Settings) { *set = in }); err != nil {
		fail(w, 400, err.Error())
		return
	}
	if before.Obfuscation != s.eng.GetSettings().Obfuscation {
		s.eng.Reconnect() // the server must learn the new crypt options
	}
	restart := before.UDPPort != s.eng.GetSettings().UDPPort || before.KadDisabled != in.KadDisabled || before.TCPPort != in.TCPPort || before.TempDir != in.TempDir || before.IncomingDir != in.IncomingDir || before.Nick != in.Nick
	reply(w, map[string]any{"ok": true, "restart_needed": restart})
}

// changeShare adds or removes one shared folder.
func (s *Server) changeShare(add bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var in engine.Share
		if json.NewDecoder(r.Body).Decode(&in) != nil {
			fail(w, 400, "bad request")
			return
		}
		in.Path = strings.TrimSpace(in.Path)
		if !filepath.IsAbs(in.Path) {
			fail(w, 400, "shared folders must be absolute paths: "+in.Path)
			return
		}
		in.Path = filepath.Clean(in.Path)
		err := s.eng.UpdateSettings(func(set *engine.Settings) {
			shares := []engine.Share{}
			for _, sh := range set.Shares {
				if sh.Path != in.Path {
					shares = append(shares, sh)
				}
			}
			if add {
				shares = append(shares, in)
			}
			set.Shares = shares
		})
		if err != nil {
			fail(w, 400, err.Error())
			return
		}
		reply(w, map[string]any{"ok": true})
	}
}

func (s *Server) search(w http.ResponseWriter, r *http.Request) {
	var in engine.SearchParams
	if json.NewDecoder(r.Body).Decode(&in) != nil {
		fail(w, 400, "bad request")
		return
	}
	id, err := s.eng.StartSearch(in)
	if err != nil {
		fail(w, 409, err.Error())
		return
	}
	reply(w, map[string]int{"id": id})
}

// deltas remembers what each download looked like, so that a page that
// already has the list is sent only the rows that changed since.
type deltas struct {
	mu    sync.Mutex
	rev   int64
	floor int64 // removals older than this are forgotten
	items map[string]deltaItem
	gone  map[string]int64
}

type deltaItem struct {
	rev  int64
	json string
}

func (s *Server) downloads(w http.ResponseWriter, r *http.Request) {
	since, _ := strconv.ParseInt(r.URL.Query().Get("since"), 10, 64)
	infos := s.eng.Downloads()
	d := &s.delta
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.items == nil {
		// Starting from the clock keeps a page from mistaking the numbers of
		// an earlier run for current ones.
		d.items, d.gone, d.rev = map[string]deltaItem{}, map[string]int64{}, time.Now().UnixMilli()
		d.floor = d.rev
	}
	seen := make(map[string]bool, len(infos))
	for _, info := range infos {
		b, _ := json.Marshal(info)
		seen[info.Hash] = true
		if old, ok := d.items[info.Hash]; !ok || old.json != string(b) {
			d.rev++
			d.items[info.Hash] = deltaItem{d.rev, string(b)}
			delete(d.gone, info.Hash)
		}
	}
	for hash := range d.items {
		if !seen[hash] {
			d.rev++
			delete(d.items, hash)
			d.gone[hash] = d.rev
		}
	}
	if len(d.gone) > 20000 {
		d.gone, d.floor = map[string]int64{}, d.rev
	}
	full := since < d.floor || since > d.rev
	var buf bytes.Buffer
	buf.WriteString(`{"rev":` + strconv.FormatInt(d.rev, 10) + `,"full":` + strconv.FormatBool(full) + `,"items":[`)
	n := 0
	for _, info := range infos { // in the engine's order
		if it := d.items[info.Hash]; full || it.rev > since {
			if n > 0 {
				buf.WriteByte(',')
			}
			buf.WriteString(it.json)
			n++
		}
	}
	buf.WriteString(`],"gone":[`)
	n = 0
	if !full {
		for hash, rev := range d.gone {
			if rev > since {
				if n > 0 {
					buf.WriteByte(',')
				}
				buf.WriteString(`"` + hash + `"`)
				n++
			}
		}
	}
	buf.WriteString("]}")
	w.Header().Set("Content-Type", "application/json")
	w.Write(buf.Bytes())
}

// vpnSettings saves the VPN choices: on or off, the times of the return to
// the preferred profile, the order of the profiles and which are enabled.
const noVPN = "VPN tunnels and the kill switch need Linux: on this system KMule does not protect its traffic"

func (s *Server) vpnSettings(w http.ResponseWriter, r *http.Request) {
	if !vpn.Supported {
		fail(w, 400, noVPN)
		return
	}
	var in struct {
		Enabled        bool            `json:"enabled"`
		KillSwitch     *bool           `json:"kill_switch"` // absent: unchanged
		StableMinutes  int             `json:"stable_minutes"`
		MinStayMinutes int             `json:"min_stay_minutes"`
		CheckTargets   []string        `json:"check_targets"`
		Order          []string        `json:"order"`
		On             map[string]bool `json:"on"`
	}
	if json.NewDecoder(r.Body).Decode(&in) != nil {
		fail(w, 400, "bad request")
		return
	}
	for _, target := range in.CheckTargets {
		host, _, err := net.SplitHostPort(target)
		if err != nil || net.ParseIP(host) == nil {
			fail(w, 400, "check targets must be written as IP:port, for example 1.1.1.1:443")
			return
		}
	}
	err := s.eng.VPNStore().Update(func(set *vpn.Settings) error {
		if in.StableMinutes < 1 || in.MinStayMinutes < 1 {
			return errors.New("the times must be at least one minute")
		}
		set.Enabled, set.StableMinutes, set.MinStayMinutes, set.CheckTargets = in.Enabled, in.StableMinutes, in.MinStayMinutes, in.CheckTargets
		if in.KillSwitch != nil {
			set.NoKillSwitch = !*in.KillSwitch
		}
		byID := map[string]vpn.Profile{}
		for _, p := range set.Profiles {
			byID[p.ID] = p
		}
		var ordered []vpn.Profile
		for _, id := range in.Order {
			if p, ok := byID[id]; ok {
				ordered = append(ordered, p)
				delete(byID, id)
			}
		}
		for _, p := range set.Profiles { // any profile the page did not list keeps its place at the end
			if _, left := byID[p.ID]; left {
				ordered = append(ordered, p)
			}
		}
		for i := range ordered {
			if on, ok := in.On[ordered[i].ID]; ok {
				ordered[i].Enabled = on
			}
		}
		set.Profiles = ordered
		return nil
	})
	if err != nil {
		fail(w, 400, err.Error())
		return
	}
	reply(w, nil)
}
