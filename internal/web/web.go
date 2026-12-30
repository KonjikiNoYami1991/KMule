// Package web serves KMule's interface and its JSON API.
package web

import (
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io/fs"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"kmule/internal/ed2k"
	"kmule/internal/engine"
)

//go:embed static
var staticFiles embed.FS

const (
	sessionCookie = "kmule_session"
	sessionLife   = 30 * 24 * time.Hour
	pbkdfRounds   = 600_000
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
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	static, _ := fs.Sub(staticFiles, "static")
	mux.Handle("GET /", http.FileServerFS(static))

	mux.HandleFunc("GET /api/state", s.state)
	mux.HandleFunc("POST /api/setup", s.setup)
	mux.HandleFunc("POST /api/login", s.login)
	mux.HandleFunc("POST /api/logout", s.logout)

	a := func(pattern string, h http.HandlerFunc) { mux.HandleFunc(pattern, s.requireLogin(h)) }
	a("GET /api/overview", func(w http.ResponseWriter, r *http.Request) { reply(w, s.eng.Overview()) })
	a("GET /api/downloads", func(w http.ResponseWriter, r *http.Request) { reply(w, s.eng.Downloads()) })
	a("POST /api/downloads", s.addDownloads)
	a("POST /api/downloads/{hash}/{action}", s.downloadAction)
	a("DELETE /api/downloads/{hash}", s.downloadAction)
	a("GET /api/shared", func(w http.ResponseWriter, r *http.Request) {
		folders, files := s.eng.Shared()
		reply(w, map[string]any{"folders": folders, "files": files})
	})
	a("GET /api/settings", func(w http.ResponseWriter, r *http.Request) { reply(w, s.eng.GetSettings()) })
	a("PUT /api/settings", s.putSettings)
	a("POST /api/search", s.search)
	a("GET /api/search", func(w http.ResponseWriter, r *http.Request) { reply(w, s.eng.SearchState()) })
	a("POST /api/server/reconnect", func(w http.ResponseWriter, r *http.Request) { s.eng.Reconnect(); reply(w, nil) })
	a("GET /api/log", func(w http.ResponseWriter, r *http.Request) { reply(w, s.eng.Log()) })
	a("POST /api/password", s.changePassword)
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

func (s *Server) loggedIn(r *http.Request) bool {
	c, err := r.Cookie(sessionCookie)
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
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: token, Path: "/", HttpOnly: true,
		SameSite: http.SameSiteStrictMode, MaxAge: int(sessionLife.Seconds()),
		Secure: r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https"})
}

func (s *Server) state(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	setup := s.auth.Hash == ""
	s.mu.Unlock()
	reply(w, map[string]any{"setup_needed": setup, "logged_in": s.loggedIn(r), "version": engine.Version})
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
	if c, err := r.Cookie(sessionCookie); err == nil {
		s.mu.Lock()
		delete(s.sessions, c.Value)
		s.mu.Unlock()
	}
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Path: "/", MaxAge: -1})
	reply(w, nil)
}

func (s *Server) changePassword(w http.ResponseWriter, r *http.Request) {
	var in struct{ Old, New string }
	if json.NewDecoder(r.Body).Decode(&in) != nil {
		fail(w, 400, "bad request")
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.throttled(r) {
		fail(w, 429, "too many attempts, wait five minutes")
		return
	}
	if !s.checkPassword(in.Old) {
		s.noteFailure(r)
		fail(w, 403, "wrong current password")
		return
	}
	if err := s.setPassword(in.New); err != nil {
		fail(w, 400, err.Error())
		return
	}
	s.startSession(w, r)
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
	seen := map[string]bool{}
	shares := []engine.Share{}
	for _, sh := range in.Shares {
		p, abs := clean(sh.Path)
		if !abs {
			fail(w, 400, "shared folders must be absolute paths: "+sh.Path)
			return
		}
		if !seen[p] {
			seen[p] = true
			shares = append(shares, engine.Share{Path: p, Recursive: sh.Recursive})
		}
	}
	in.Shares = shares
	before := s.eng.GetSettings()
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

func (s *Server) search(w http.ResponseWriter, r *http.Request) {
	var in struct{ Query string }
	if json.NewDecoder(r.Body).Decode(&in) != nil {
		fail(w, 400, "bad request")
		return
	}
	if err := s.eng.StartSearch(in.Query); err != nil {
		fail(w, 409, err.Error())
		return
	}
	reply(w, nil)
}
