package client

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"kmule/internal/ed2k"
)

// Previews. Video and audio need an address that can be read piece by piece,
// by the window and by a player beside it. media gives one on this computer
// only: http://127.0.0.1:port/token/name. Behind it are the bytes of one
// file, from the local KMule or from a server, for which the client uses
// its own signed-in and encrypted connection: the player needs neither the
// password nor the certificate.
type media struct {
	mu    sync.Mutex
	ln    net.Listener
	files map[string]*mediaFile
}

type mediaFile struct {
	conn, hash, name string
	used             time.Time
}

// mediaLife is how long an address works after its last use.
const mediaLife = 12 * time.Hour

var dataPath = regexp.MustCompile(`^/api/preview/[0-9A-Fa-f]{32}/data$`)

// share gives the address of a file, the same one each time.
func (m *media) share(a *App, conn, hash, name string) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.ln == nil {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			return "", err
		}
		m.ln, m.files = ln, map[string]*mediaFile{}
		srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { m.serve(a, w, r) }), ReadHeaderTimeout: 10 * time.Second}
		go srv.Serve(ln)
	}
	tok := ""
	for k, f := range m.files {
		if time.Since(f.used) > mediaLife {
			delete(m.files, k)
		} else if f.conn == conn && f.hash == hash {
			tok = k
		}
	}
	if tok == "" {
		b := make([]byte, 20)
		rand.Read(b)
		tok = hex.EncodeToString(b)
		m.files[tok] = &mediaFile{conn: conn, hash: hash, name: name}
	}
	m.files[tok].used = time.Now()
	return "http://" + m.ln.Addr().String() + "/" + tok + "/" + url.PathEscape(name), nil
}

func (m *media) serve(a *App, w http.ResponseWriter, r *http.Request) {
	tok, _, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/"), "/")
	m.mu.Lock()
	f := m.files[tok]
	ok := f != nil && r.Host == m.ln.Addr().String()
	if ok {
		f.used = time.Now()
	}
	m.mu.Unlock()
	if !ok || (r.Method != http.MethodGet && r.Method != http.MethodHead) {
		http.NotFound(w, r)
		return
	}
	a.stream(w, r, f.conn, "/api/preview/"+f.hash+"/data", "")
}

// passed are the headers of a preview that matter to a player.
var passed = []string{"Content-Type", "Content-Length", "Content-Range", "Accept-Ranges", "X-Kmule-Available"}

// stream passes a file's bytes as they come, without holding them. kind
// replaces the content type when it is not empty.
func (a *App) stream(w http.ResponseWriter, r *http.Request, conn, path, kind string) {
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "sandbox; default-src 'none'")
	req, err := http.NewRequestWithContext(r.Context(), r.Method, path, nil)
	if err != nil {
		http.Error(w, "bad request", 400)
		return
	}
	if rg := r.Header.Get("Range"); rg != "" {
		req.Header.Set("Range", rg)
	}
	if conn == LocalID {
		h := a.local.handler()
		if h == nil {
			http.Error(w, "KMule is not running", 503)
			return
		}
		req.RemoteAddr = r.RemoteAddr
		h.ServeHTTP(w, req)
		return
	}
	s, err := a.session(conn)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	res, err := s.open(r.Context(), r.Method, path, req.Header)
	if err != nil {
		http.Error(w, plainError(err).Error(), 502)
		return
	}
	defer res.Body.Close()
	for _, k := range passed {
		if v := res.Header.Get(k); v != "" {
			w.Header().Set(k, v)
		}
	}
	if kind != "" {
		w.Header().Set("Content-Type", kind)
	}
	w.WriteHeader(res.StatusCode)
	io.Copy(w, res.Body)
}

// open starts a request whose answer is read as it comes, signing in first
// if the session has ended. The caller closes the body.
func (s *session) open(ctx context.Context, method, path string, head http.Header) (*http.Response, error) {
	c := &http.Client{Transport: s.c.Transport, Jar: s.c.Jar, CheckRedirect: noRedirect} // no time limit: a film takes hours
	try := func() (*http.Response, error) {
		req, err := http.NewRequestWithContext(ctx, method, s.r.URL+path, nil)
		if err != nil {
			return nil, err
		}
		req.Header = head.Clone()
		return c.Do(req)
	}
	s.mu.Lock()
	gen := s.gen
	s.mu.Unlock()
	res, err := try()
	if err != nil || res.StatusCode != http.StatusUnauthorized {
		return res, err
	}
	res.Body.Close()
	s.signIn(ctx, gen)
	return try()
}

func (a *App) mediaCalls(mux *http.ServeMux) {
	address := func(r *http.Request) (link, name string, err error) {
		var in struct{ Hash string }
		if err := json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(&in); err != nil {
			return "", "", err
		}
		hash, err := ed2k.ParseHash(in.Hash)
		if err != nil {
			return "", "", err
		}
		conn := r.Header.Get(connHeader)
		if name, err = a.fileName(r.Context(), conn, hash.String()); err != nil {
			return "", "", err
		}
		link, err = a.media.share(a, conn, hash.String(), name)
		return link, name, err
	}
	mux.HandleFunc("POST /desktop/media", func(w http.ResponseWriter, r *http.Request) {
		link, _, err := address(r)
		if err != nil {
			fail(w, 400, err.Error(), "")
			return
		}
		reply(w, map[string]string{"url": link})
	})
	// play hands the address to the system's player. An address alone would
	// open the browser: a playlist of one line opens the player.
	mux.HandleFunc("POST /desktop/play", func(w http.ResponseWriter, r *http.Request) {
		link, name, err := address(r)
		if err == nil {
			dir := filepath.Join(a.local.dir, "playlists")
			os.RemoveAll(dir) // our own, each holding an address that may be gone
			if err = os.MkdirAll(dir, 0o700); err == nil {
				file := filepath.Join(dir, newID()+".m3u")
				title := strings.Map(func(c rune) rune {
					if c < ' ' {
						return ' '
					}
					return c
				}, name)
				if err = os.WriteFile(file, []byte("#EXTM3U\n#EXTINF:-1,"+title+"\n"+link+"\n"), 0o600); err == nil {
					err = a.desk.Open(file)
				}
			}
		}
		if err != nil {
			fail(w, 400, err.Error(), "")
			return
		}
		reply(w, nil)
	})
}

// fileName asks the KMule for a file's name.
func (a *App) fileName(ctx context.Context, conn, hash string) (string, error) {
	path, body := "/api/preview/"+hash, []byte(nil)
	if conn == LocalID {
		h := a.local.handler()
		if h == nil {
			return "", errors.New("KMule is not running on this computer")
		}
		req, _ := http.NewRequestWithContext(ctx, "GET", path, nil)
		rec := &recorder{head: http.Header{}, code: 200}
		h.ServeHTTP(rec, req)
		body = rec.body
	} else {
		s, err := a.session(conn)
		if err != nil {
			return "", err
		}
		ans, err := s.call(ctx, "GET", path, nil)
		if err != nil {
			return "", plainError(err)
		}
		body = ans.body
	}
	var out struct{ Name, Error string }
	if err := json.Unmarshal(body, &out); err != nil {
		return "", errors.New("this KMule has no previews: it is an older version")
	}
	if out.Error != "" {
		return "", errors.New(out.Error)
	}
	return ed2k.SafeName(out.Name), nil
}

type recorder struct {
	head http.Header
	code int
	body []byte
}

func (r *recorder) Header() http.Header         { return r.head }
func (r *recorder) WriteHeader(code int)        { r.code = code }
func (r *recorder) Write(b []byte) (int, error) { r.body = append(r.body, b...); return len(b), nil }
