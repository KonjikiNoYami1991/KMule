package web

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"strings"
	"testing"

	"kmule/internal/ed2k"
	"kmule/internal/engine"
)

func TestPreview(t *testing.T) {
	dir := t.TempDir()
	eng, err := engine.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	ui, err := New(eng, dir)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(ui.Handler())
	defer srv.Close()
	jar, _ := cookiejar.New(nil)
	c := &http.Client{Jar: jar}
	do := func(method, path, rng string, body any) (*http.Response, []byte) {
		var rd io.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			rd = bytes.NewReader(b)
		}
		req, _ := http.NewRequest(method, srv.URL+path, rd)
		req.Header.Set("X-KMule", "1")
		if rng != "" {
			req.Header.Set("Range", rng)
		}
		res, err := c.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(res.Body)
		res.Body.Close()
		return res, b
	}
	if res, b := do("POST", "/api/setup", "", map[string]string{"code": ui.SetupCode(), "password": "longpassword9"}); res.StatusCode != 200 {
		t.Fatalf("setup: %d %s", res.StatusCode, b)
	}

	// Three parts; the middle one is missing.
	size := 2*int(ed2k.PartSize) + 1000
	data := make([]byte, size)
	copy(data, "\x1a\x45\xdf\xa3 matroska")
	for i := 100; i < size; i++ {
		data[i] = byte(i * 7)
	}
	h, err := eng.SyntheticPartial("film.mkv", data, []bool{true, false, true})
	if err != nil {
		t.Fatal(err)
	}
	base := "/api/preview/" + h.String()

	var info engine.PreviewInfo
	_, b := do("GET", base, "", nil)
	json.Unmarshal(b, &info)
	if info.Kind != "video" || info.Format != "Matroska" || info.FromStart != ed2k.PartSize || !info.FirstAndLast || info.Complete || len(info.Spans) != 2 {
		t.Fatalf("info: %+v", info)
	}

	res, b := do("GET", base+"/data", "", nil)
	if res.StatusCode != 206 || len(b) != int(ed2k.PartSize) || !bytes.Equal(b, data[:ed2k.PartSize]) {
		t.Fatalf("no range: %d, %d bytes, %s", res.StatusCode, len(b), res.Header.Get("Content-Range"))
	}
	if ct := res.Header.Get("Content-Type"); ct != "video/x-matroska" {
		t.Fatalf("type %q", ct)
	}
	if !strings.HasPrefix(res.Header.Get("Content-Security-Policy"), "sandbox") {
		t.Fatalf("policy %q", res.Header.Get("Content-Security-Policy"))
	}
	res, b = do("GET", base+"/data", "bytes=10000000-10000099", nil) // in the missing part
	if res.StatusCode != 416 || res.Header.Get("X-KMule-Available") == "" || bytes.Contains(b, []byte{0}) {
		t.Fatalf("missing part: %d %q", res.StatusCode, b)
	}
	res, b = do("GET", base+"/data", "bytes=-500", nil)
	if res.StatusCode != 206 || !bytes.Equal(b, data[size-500:]) {
		t.Fatalf("tail: %d, %d bytes", res.StatusCode, len(b))
	}
	// A range that runs into the missing part is cut where the data ends.
	res, b = do("GET", base+"/data", "bytes=9727000-9729999", nil)
	if res.StatusCode != 206 || len(b) != 1000 || !bytes.Equal(b, data[9727000:9728000]) {
		t.Fatalf("cut: %d, %d bytes", res.StatusCode, len(b))
	}

	// A link for a player: no login, this file only.
	_, b = do("POST", base+"/link", "", nil)
	var link struct{ Path string }
	json.Unmarshal(b, &link)
	plain, err := http.Get(srv.URL + link.Path)
	if err != nil || plain.StatusCode != 206 {
		t.Fatalf("link: %v %v", err, plain)
	}
	plain.Body.Close()
	if bad, _ := http.Get(srv.URL + "/p/nope/film.mkv"); bad.StatusCode != 404 {
		t.Fatalf("bad token: %d", bad.StatusCode)
	}
	if noLogin, _ := http.Get(srv.URL + base + "/data"); noLogin.StatusCode != 401 {
		t.Fatalf("data without login: %d", noLogin.StatusCode)
	}

	// A program behind a film's name is never given a type a browser shows.
	exe := make([]byte, 5000)
	copy(exe, "MZ\x90\x00")
	h2, _ := eng.SyntheticPartial("holiday.avi", exe, []bool{true})
	_, b = do("GET", "/api/preview/"+h2.String(), "", nil)
	json.Unmarshal(b, &info)
	res, _ = do("GET", "/api/preview/"+h2.String()+"/data", "", nil)
	if info.Misleading != "program" || res.Header.Get("Content-Type") != "application/octet-stream" || !strings.HasPrefix(res.Header.Get("Content-Disposition"), "attachment") {
		t.Fatalf("program: %+v %v", info, res.Header)
	}
	// HTML is a download too.
	h3, _ := eng.SyntheticPartial("readme.txt", []byte("<html><script>alert(1)</script>"), []bool{true})
	res, _ = do("GET", "/api/preview/"+h3.String()+"/data", "", nil)
	if res.Header.Get("Content-Type") != "application/octet-stream" {
		t.Fatalf("html served as %q", res.Header.Get("Content-Type"))
	}
}
