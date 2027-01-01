package client

import (
	"bytes"
	"context"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strings"
	"sync"
	"time"

	"kmule/internal/web"
)

const defaultPort = "4711"

// errPin is a server that no longer shows the certificate the user
// accepted: it was replaced, or someone else is answering.
type errPin struct{ got string }

func (e errPin) Error() string {
	return "this server shows another certificate than the one you accepted"
}

// ParseAddress reads what the user typed: a host, a host and port, or a
// web address. tried lists the addresses to probe, the encrypted one first.
func ParseAddress(text string) (tried []string, err error) {
	text = strings.TrimSpace(text)
	scheme := ""
	if s, rest, ok := strings.Cut(text, "://"); ok {
		scheme, text = strings.ToLower(s), rest
		if scheme != "http" && scheme != "https" {
			return nil, errors.New("the address must start with http:// or https://, or with neither")
		}
	}
	text = strings.TrimSuffix(text, "/")
	if text == "" || strings.ContainsAny(text, "/?#@\\ \t") {
		return nil, errors.New("write a host name or an address, with its port if it is not 4711")
	}
	host, port, err := net.SplitHostPort(text)
	if err != nil {
		host, port = strings.Trim(text, "[]"), ""
		if strings.Count(host, ":") == 1 {
			return nil, errors.New("the port is not valid")
		}
	}
	if port == "" {
		port = defaultPort
		if scheme != "" { // a full web address has the web's ports
			port = map[string]string{"http": "80", "https": "443"}[scheme]
		}
	}
	if _, err := net.LookupPort("tcp", port); err != nil || host == "" {
		return nil, errors.New("the address is not valid")
	}
	at := "://" + net.JoinHostPort(host, port)
	if u, err := url.Parse("http" + at); err != nil || u.Host == "" {
		return nil, errors.New("the address is not valid")
	}
	if scheme != "" {
		return []string{scheme + at}, nil
	}
	return []string{"https" + at, "http" + at}, nil
}

// session talks to one remote KMule. The password goes only to the server
// whose certificate was accepted, and redirects are not followed.
type session struct {
	r    Remote
	c    *http.Client
	slow *http.Client // for calls the server may take long to answer

	mu       sync.Mutex
	password string
	refused  bool // the stored password was wrong: wait for the user
	loginMu  sync.Mutex
	gen      int // grows at every login
}

func transport(r Remote, seen func(fp string, trusted bool)) *http.Transport {
	host := ""
	if u, err := url.Parse(r.URL); err == nil {
		host = u.Hostname()
	}
	conf := &tls.Config{MinVersion: tls.VersionTLS12, InsecureSkipVerify: true, // checked below, by authority or by fingerprint
		VerifyConnection: func(cs tls.ConnectionState) error {
			if len(cs.PeerCertificates) == 0 {
				return errors.New("the server shows no certificate")
			}
			fp := web.Fingerprint(cs.PeerCertificates[0].Raw)
			if r.Pin != "" && seen == nil {
				if subtle.ConstantTimeCompare([]byte(fp), []byte(r.Pin)) != 1 {
					return errPin{fp}
				}
				return nil
			}
			pool := x509.NewCertPool()
			for _, c := range cs.PeerCertificates[1:] {
				pool.AddCert(c)
			}
			_, err := cs.PeerCertificates[0].Verify(x509.VerifyOptions{DNSName: host, Intermediates: pool})
			if seen != nil {
				seen(fp, err == nil)
				return nil
			}
			return err
		}}
	return &http.Transport{TLSClientConfig: conf, DialContext: (&net.Dialer{Timeout: 6 * time.Second, KeepAlive: 20 * time.Second}).DialContext,
		TLSHandshakeTimeout: 8 * time.Second, MaxIdleConnsPerHost: 6, IdleConnTimeout: 60 * time.Second}
}

func noRedirect(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

func newSession(r Remote, password string) *session {
	jar, _ := cookiejar.New(nil)
	tr := transport(r, nil)
	return &session{r: r, password: password,
		c:    &http.Client{Transport: tr, Jar: jar, CheckRedirect: noRedirect, Timeout: 20 * time.Second},
		slow: &http.Client{Transport: tr, Jar: jar, CheckRedirect: noRedirect, Timeout: 90 * time.Second}}
}

func (s *session) close() { s.c.CloseIdleConnections() }

// answer is a whole reply from the server.
type answer struct {
	code int
	kind string
	body []byte
}

// maxReply bounds what a server can make the client hold in memory.
const maxReply = 64 << 20

func (s *session) send(ctx context.Context, method, path string, body []byte) (answer, error) {
	req, err := http.NewRequestWithContext(ctx, method, s.r.URL+path, bytes.NewReader(body))
	if err != nil {
		return answer{}, err
	}
	req.Header.Set("X-KMule", "1")
	if len(body) > 0 {
		req.Header.Set("Content-Type", "application/json")
	}
	c := s.c
	if method != http.MethodGet {
		c = s.slow
	}
	r, err := c.Do(req)
	if err != nil {
		return answer{}, err
	}
	defer r.Body.Close()
	b, err := io.ReadAll(io.LimitReader(r.Body, maxReply+1))
	if err == nil && len(b) > maxReply {
		err = errors.New("the server's answer is too large")
	}
	return answer{r.StatusCode, r.Header.Get("Content-Type"), b}, err
}

// call sends a request, signing in first when the session has ended and a
// password is known.
func (s *session) call(ctx context.Context, method, path string, body []byte) (answer, error) {
	s.mu.Lock()
	gen := s.gen
	s.mu.Unlock()
	a, err := s.send(ctx, method, path, body)
	if err != nil || a.code != http.StatusUnauthorized || !s.signIn(ctx, gen) {
		return a, err
	}
	return s.send(ctx, method, path, body)
}

// signIn renews the session with the known password. Calls that fail
// together sign in once. A password refused once is not tried again: the
// server would count the attempts and lock this address out.
func (s *session) signIn(ctx context.Context, gen int) bool {
	s.loginMu.Lock()
	defer s.loginMu.Unlock()
	s.mu.Lock()
	password, refused, now := s.password, s.refused, s.gen
	s.mu.Unlock()
	if now != gen {
		return true // another call has just done it
	}
	if password == "" || refused {
		return false
	}
	body, _ := json.Marshal(map[string]string{"password": password})
	a, err := s.send(ctx, "POST", "/api/login", body)
	if err != nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if a.code != http.StatusOK {
		s.refused = a.code == http.StatusForbidden
		return false
	}
	s.gen++
	return true
}

func (s *session) accepted(password string) {
	s.mu.Lock()
	s.password, s.refused = password, false
	s.gen++
	s.mu.Unlock()
}

func (s *session) hasPassword() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.password != "" && !s.refused
}

func (s *session) forget() {
	s.mu.Lock()
	s.password = ""
	s.mu.Unlock()
}

// Found is what a probe learned about an address, before any password is
// sent there.
type Found struct {
	URL         string `json:"url"`
	Secure      bool   `json:"secure"`
	Trusted     bool   `json:"trusted"` // an authority this system trusts signed the certificate
	Fingerprint string `json:"fingerprint,omitempty"`
	Version     string `json:"version"`
	API         int    `json:"api"`
}

// Probe looks for a KMule at an address the user typed.
func Probe(ctx context.Context, address string) (Found, error) {
	urls, err := ParseAddress(address)
	if err != nil {
		return Found{}, err
	}
	var first error
	for _, u := range urls {
		f := Found{URL: u, Secure: strings.HasPrefix(u, "https:")}
		tr := transport(Remote{URL: u}, func(fp string, trusted bool) { f.Fingerprint, f.Trusted = fp, trusted })
		c := &http.Client{Transport: tr, CheckRedirect: noRedirect, Timeout: 12 * time.Second}
		req, _ := http.NewRequestWithContext(ctx, "GET", u+"/api/state", nil)
		r, err := c.Do(req)
		if err == nil {
			var st struct {
				App, Version string
				API          int
				Setup        *bool `json:"setup_needed"`
			}
			err = json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(&st)
			r.Body.Close()
			if err != nil || (st.App != "kmule" && (st.Version == "" || st.Setup == nil)) { // the first KMules did not say their name
				err = errors.New("something answers at this address, but it is not KMule")
			}
			f.Version, f.API = st.Version, st.API
		}
		tr.CloseIdleConnections()
		if err == nil {
			return f, nil
		}
		if first == nil {
			first = err
		}
		var ne net.Error
		if errors.As(err, &ne) && ne.Timeout() { // nobody there: no use in waiting again
			break
		}
	}
	return Found{}, fmt.Errorf("%w", plainError(first))
}

// plainError takes the request out of an error, leaving the reason.
func plainError(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		return ue.Err
	}
	return err
}
