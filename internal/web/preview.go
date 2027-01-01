package web

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"mime"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"kmule/internal/ed2k"
	"kmule/internal/engine"
)

// Previews: the file stays on this machine and a browser or a player reads
// the stretch it needs with range requests. Only verified bytes are sent.
// A request for bytes that are not there is answered with 416 and the
// stretches that are, never with filler.
//
//	GET  /api/preview/{hash}         what can be shown (engine.PreviewInfo)
//	GET  /api/preview/{hash}/data    the bytes; Range is honoured
//	GET  /api/preview/{hash}/list    the files inside a ZIP
//	POST /api/preview/{hash}/link    a link for a player outside the browser
//	GET  /p/{token}/{name}           that link: one file, no login, expires

const previewLinkLife = 6 * time.Hour

type previewLinks struct {
	mu    sync.Mutex
	byTok map[string]previewLink
}

type previewLink struct {
	hash    ed2k.Hash
	expires time.Time
}

func (l *previewLinks) create(h ed2k.Hash) (string, time.Time) {
	b := make([]byte, 24)
	rand.Read(b)
	tok := base64.RawURLEncoding.EncodeToString(b)
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.byTok == nil {
		l.byTok = map[string]previewLink{}
	}
	for t, p := range l.byTok {
		if time.Now().After(p.expires) {
			delete(l.byTok, t)
		}
	}
	exp := time.Now().Add(previewLinkLife)
	l.byTok[tok] = previewLink{h, exp}
	return tok, exp
}

func (l *previewLinks) find(tok string) (ed2k.Hash, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	p, ok := l.byTok[tok]
	if !ok || time.Now().After(p.expires) {
		delete(l.byTok, tok)
		return ed2k.Hash{}, false
	}
	return p.hash, true
}

func (s *Server) previewRoutes(mux *http.ServeMux, a func(string, http.HandlerFunc)) {
	hashOf := func(w http.ResponseWriter, r *http.Request) (ed2k.Hash, bool) {
		h, err := ed2k.ParseHash(r.PathValue("hash"))
		if err != nil {
			fail(w, 400, err.Error())
		}
		return h, err == nil
	}
	a("GET /api/preview/{hash}", func(w http.ResponseWriter, r *http.Request) {
		if h, ok := hashOf(w, r); ok {
			info, err := s.eng.Preview(h)
			if err != nil {
				fail(w, 404, err.Error())
				return
			}
			reply(w, info)
		}
	})
	a("GET /api/preview/{hash}/data", func(w http.ResponseWriter, r *http.Request) {
		if h, ok := hashOf(w, r); ok {
			s.servePreview(w, r, h)
		}
	})
	a("GET /api/preview/{hash}/list", func(w http.ResponseWriter, r *http.Request) {
		if h, ok := hashOf(w, r); ok {
			list, err := s.eng.PreviewArchive(h)
			if err != nil {
				fail(w, 409, err.Error())
				return
			}
			reply(w, list)
		}
	})
	a("POST /api/preview/{hash}/link", func(w http.ResponseWriter, r *http.Request) {
		h, ok := hashOf(w, r)
		if !ok {
			return
		}
		info, err := s.eng.Preview(h)
		if err != nil {
			fail(w, 404, err.Error())
			return
		}
		tok, exp := s.links.create(h)
		reply(w, map[string]any{"path": "/p/" + tok + "/" + url.PathEscape(info.Name), "expires": exp.Unix()})
	})
	mux.HandleFunc("GET /p/{token}/{name}", func(w http.ResponseWriter, r *http.Request) {
		h, ok := s.links.find(r.PathValue("token"))
		if !ok {
			http.Error(w, "this preview link has expired or never existed", http.StatusNotFound)
			return
		}
		s.servePreview(w, r, h)
	})
}

// servePreview sends verified bytes of one file.
func (s *Server) servePreview(w http.ResponseWriter, r *http.Request, h ed2k.Hash) {
	p, err := s.eng.OpenPreview(h)
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}
	defer p.Close()
	info, _ := s.eng.Preview(h)
	hd := w.Header()
	// The content comes from strangers. It is never a page of KMule's: no
	// scripts, no frames, and only media, images and plain text are given
	// a type a browser shows; everything else is a download.
	hd.Set("Content-Security-Policy", "sandbox; default-src 'none'; media-src 'self'; img-src 'self'; style-src 'unsafe-inline'")
	hd.Set("X-Content-Type-Options", "nosniff")
	hd.Set("Cache-Control", "no-store")
	hd.Set("Accept-Ranges", "bytes")
	ctype, disp := "application/octet-stream", "attachment"
	if info.MIME != "" && info.Misleading == "" {
		ctype, disp = info.MIME, "inline"
	}
	hd.Set("Content-Type", ctype)
	hd.Set("Content-Disposition", mime.FormatMediaType(disp, map[string]string{"filename": p.Name}))

	start, end, err := parseRange(r.Header.Get("Range"), p.Size)
	if err != nil {
		hd.Set("Content-Range", fmt.Sprintf("bytes */%d", p.Size))
		http.Error(w, err.Error(), http.StatusRequestedRangeNotSatisfiable)
		return
	}
	avail := p.Available(start)
	if avail == 0 && p.Size > 0 {
		// Nothing verified at this place: say so, and say what there is.
		spans, _ := json.Marshal(info.Spans)
		hd.Set("Content-Range", fmt.Sprintf("bytes */%d", p.Size))
		hd.Set("X-KMule-Available", string(spans))
		hd.Set("Content-Type", "text/plain; charset=utf-8")
		hd.Del("Content-Disposition")
		http.Error(w, engine.ErrNotThere.Error(), http.StatusRequestedRangeNotSatisfiable)
		return
	}
	n := min(end-start, avail)
	hd.Set("Content-Length", strconv.FormatInt(n, 10))
	if start == 0 && n == p.Size {
		w.WriteHeader(http.StatusOK)
	} else {
		// Also without a Range header when only a stretch is there: the
		// answer says which bytes it carries instead of passing for the
		// whole file.
		hd.Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, start+n-1, p.Size))
		w.WriteHeader(http.StatusPartialContent)
	}
	if r.Method == http.MethodHead {
		return
	}
	buf := make([]byte, 256<<10)
	for n > 0 && r.Context().Err() == nil {
		got, err := p.ReadAt(buf[:min(n, int64(len(buf)))], start)
		if got > 0 {
			if _, werr := w.Write(buf[:got]); werr != nil {
				return
			}
			start, n = start+int64(got), n-int64(got)
		}
		if err != nil || got == 0 {
			return // the connection ends short of Content-Length: the player sees a cut, not made-up data
		}
	}
}

// parseRange reads "bytes=a-b", "bytes=a-" and "bytes=-n"; no header means
// the whole file. Several ranges in one request are not served.
func parseRange(h string, size int64) (start, end int64, err error) {
	if h == "" {
		return 0, size, nil
	}
	spec, ok := strings.CutPrefix(h, "bytes=")
	if !ok || strings.Contains(spec, ",") {
		return 0, 0, errors.New("one byte range at a time")
	}
	a, b, ok := strings.Cut(strings.TrimSpace(spec), "-")
	if !ok {
		return 0, 0, errors.New("bad range")
	}
	if a == "" { // the last n bytes
		n, err := strconv.ParseInt(b, 10, 64)
		if err != nil || n <= 0 {
			return 0, 0, errors.New("bad range")
		}
		return max(0, size-n), size, nil
	}
	start, err = strconv.ParseInt(a, 10, 64)
	if err != nil || start < 0 || start >= size {
		return 0, 0, errors.New("range outside the file")
	}
	end = size
	if b != "" {
		last, err := strconv.ParseInt(b, 10, 64)
		if err != nil || last < start {
			return 0, 0, errors.New("bad range")
		}
		end = min(last+1, size)
	}
	return start, end, nil
}
