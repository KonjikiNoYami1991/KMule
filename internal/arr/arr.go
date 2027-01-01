// Package arr lets Sonarr, Radarr, Prowlarr and the programs like them use
// KMule. They know nothing of eD2K, so KMule speaks the two languages they
// do know: a Torznab indexer for searching, and the web API of qBittorrent
// for handing over downloads and following them.
package arr

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"kmule/internal/engine"
)

// Server answers under /arr/.
type Server struct {
	eng      *engine.Engine
	mu       sync.Mutex
	sessions map[string]time.Time
	failures map[string][]time.Time
	offers   map[string]offered           // what was shown to those programs, by hash
	episodes map[string]map[int]time.Time // episodes asked lately, by title and season
}

// New makes the handler for /arr/.
func New(eng *engine.Engine) *Server {
	return &Server{eng: eng, sessions: map[string]time.Time{}, failures: map[string][]time.Time{}, offers: map[string]offered{}}
}

// Handler serves /arr/torznab/api and /arr/qbit/api/v2/.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/arr/torznab/api", s.torznab)
	mux.HandleFunc("/arr/torznab", s.torznab)
	s.qbitRoutes(mux)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.eng.GetSettings().Arr.Enabled {
			http.Error(w, "The link with Sonarr, Radarr and the like is turned off in KMule's settings.", http.StatusNotFound)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		r.Body = http.MaxBytesReader(w, r.Body, 4<<20)
		mux.ServeHTTP(w, r)
	})
}

// keyOK compares a key with the one in the settings. Wrong keys are counted
// per address, so that the key cannot be guessed by trying.
func (s *Server) keyOK(r *http.Request, key string) bool {
	ip, _, _ := net.SplitHostPort(r.RemoteAddr)
	now := time.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	recent := s.failures[ip][:0]
	for _, t := range s.failures[ip] {
		if now.Sub(t) < 5*time.Minute {
			recent = append(recent, t)
		}
	}
	s.failures[ip] = recent
	if len(recent) >= 10 {
		return false
	}
	want := s.eng.GetSettings().Arr.Key
	if want != "" && subtle.ConstantTimeCompare([]byte(strings.TrimSpace(key)), []byte(want)) == 1 {
		return true
	}
	s.failures[ip] = append(s.failures[ip], now)
	return false
}

func randomHex(n int) string {
	b := make([]byte, n)
	rand.Read(b)
	return hex.EncodeToString(b)
}
