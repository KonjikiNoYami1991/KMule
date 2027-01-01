package web

import (
	"bytes"
	"crypto/tls"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"strings"
	"testing"

	"kmule/internal/engine"
)

func testServer(t *testing.T, dir string) *Server {
	t.Helper()
	eng, err := engine.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	s, err := New(eng, dir)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// HTTP and HTTPS answer on one port, each with its own session, and the
// certificate stays the same after a restart.
func TestHTTPAndHTTPS(t *testing.T) {
	dir := t.TempDir()
	s := testServer(t, dir)
	l, err := s.Listen("127.0.0.1:0", s.Handler())
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	var seen string
	jar, _ := cookiejar.New(nil)
	c := &http.Client{Jar: jar, Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true,
		VerifyConnection: func(cs tls.ConnectionState) error {
			seen = Fingerprint(cs.PeerCertificates[0].Raw)
			return nil
		}}}}
	call := func(method, url, body string) (int, map[string]any) {
		t.Helper()
		req, _ := http.NewRequest(method, url, bytes.NewBufferString(body))
		req.Header.Set("X-KMule", "1")
		r, err := c.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer r.Body.Close()
		b, _ := io.ReadAll(r.Body)
		out := map[string]any{}
		json.Unmarshal(b, &out)
		return r.StatusCode, out
	}
	plain, secure := "http://"+l.Addr().String(), "https://"+l.Addr().String()
	if code, _ := call("POST", secure+"/api/setup", `{"code":"`+s.SetupCode()+`","password":"a long password"}`); code != 200 {
		t.Fatal("setup over HTTPS:", code)
	}
	if seen != s.Fingerprint() || len(strings.Fields(seen)) != 16 {
		t.Errorf("fingerprint %q, want %q", seen, s.Fingerprint())
	}
	if _, st := call("GET", secure+"/api/state", ""); st["logged_in"] != true || st["app"] != "kmule" {
		t.Error("HTTPS session:", st)
	}
	if _, st := call("GET", plain+"/api/state", ""); st["logged_in"] != false || st["fingerprint"] != nil {
		t.Error("the HTTPS session must not open HTTP:", st)
	}
	if code, _ := call("POST", plain+"/api/login", `{"password":"a long password"}`); code != 200 {
		t.Error("login over HTTP:", code)
	}
	if code, _ := call("GET", plain+"/api/events", ""); code != 200 {
		t.Error("events over HTTP after login:", code)
	}
	if again := testServer(t, dir); again.Fingerprint() != s.Fingerprint() {
		t.Error("the certificate changed after a restart")
	}
}

// The handler of the desktop client needs no password; the one on the port
// does.
func TestOwnerHandler(t *testing.T) {
	s := testServer(t, t.TempDir())
	get := func(h http.Handler) int {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", "/api/settings", nil))
		return w.Code
	}
	if code := get(s.Handler()); code != 401 {
		t.Error("the public handler answered", code)
	}
	if code := get(s.OwnerHandler()); code != 200 {
		t.Error("the owner handler answered", code)
	}
}
