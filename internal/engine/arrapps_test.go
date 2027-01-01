package engine

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"kmule/internal/ed2k"
)

func TestArrDiscardNeed(t *testing.T) {
	for _, c := range []struct {
		hours      int
		done, size int64
		need       time.Duration
		ok         bool
	}{
		{0, 0, 100, 0, false}, // off
		{72, 0, 100, 72 * arrHour, true},
		{72, 49, 100, 72 * arrHour, true},
		{72, 50, 100, 216 * arrHour, true}, // half done: three times as long
		{72, 90, 100, 0, false},            // nearly done: never
	} {
		need, ok := arrDiscardNeed(c.hours, c.done, c.size)
		if need != c.need || ok != c.ok {
			t.Errorf("%+v: got %v %v", c, need, ok)
		}
	}
}

// The keys of the programs never go back to the page, and an entry that
// comes back without one keeps the key it had.
func TestArrAppKeys(t *testing.T) {
	e := &Engine{}
	e.set.Arr.Apps = []ArrApp{{URL: "http://sonarr:8989/", Key: "secret1"}}
	if err := e.arrAppsLocked(ArrSettings{}); err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(arrHideKeys(e.set.Arr.Apps))
	if strings.Contains(string(b), "secret1") || !strings.Contains(string(b), `"key_set":true`) {
		t.Fatalf("page gets %s", b)
	}
	old := e.set.Arr
	e.set.Arr.Apps = []ArrApp{{URL: "http://sonarr:8989"}, {URL: "http://radarr:7878", Key: "secret2"}}
	if err := e.arrAppsLocked(old); err != nil || e.set.Arr.Apps[0].Key != "secret1" || e.set.Arr.Apps[1].Key != "secret2" {
		t.Fatalf("%v %+v", err, e.set.Arr.Apps)
	}
	e.set.Arr.Apps = []ArrApp{{URL: "http://new:1"}}
	if e.arrAppsLocked(old) == nil {
		t.Fatal("an address without a key was accepted")
	}
	e.set.Arr.Apps = []ArrApp{{URL: "http://user:pw@new:1", Key: "k"}}
	if e.arrAppsLocked(old) == nil {
		t.Fatal("an address with a password was accepted")
	}
}

// The program that has the download on its queue is told to take it off,
// blocklist it and search again; the key travels in a header only.
func TestArrDiscardCall(t *testing.T) {
	h, _ := ed2k.ParseHash("0123456789abcdef0123456789abcdef")
	var deleted []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Api-Key") != "k" || strings.Contains(r.URL.String(), "k=") {
			w.WriteHeader(401)
			return
		}
		switch {
		case r.URL.Path == "/api/v3/system/status":
			w.WriteHeader(404)
		case r.URL.Path == "/api/v1/system/status":
			w.Write([]byte(`{"appName":"Lidarr","version":"3"}`))
		case r.URL.Path == "/api/v1/queue":
			w.Write([]byte(`{"totalRecords":3,"records":[{"id":7,"downloadId":"0123456789ABCDEF0123456789ABCDEF01234567"},{"id":8,"downloadId":"FFFF456789ABCDEF0123456789ABCDEF01234567"},{"id":9,"downloadId":"0123456789ABCDEF0123456789ABCDEF01234567"}]}`))
		case r.Method == "DELETE":
			deleted = append(deleted, r.URL.Path+"?"+r.URL.RawQuery)
		}
	}))
	defer srv.Close()
	name, known, err := arrDiscard([]ArrApp{{URL: "http://127.0.0.1:1", Key: "x"}, {URL: srv.URL, Key: "k"}}, h)
	if err != nil || !known || name != "Lidarr" || len(deleted) != 2 || !strings.HasPrefix(deleted[0], "/api/v1/queue/7?") || !strings.Contains(deleted[0], "blocklist=true") || !strings.Contains(deleted[0], "skipRedownload=false") {
		t.Fatalf("%q %v %v %v", name, known, err, deleted)
	}
	// A program that cannot be asked may be the one that has it.
	other, _ := ed2k.ParseHash("aaaa456789abcdef0123456789abcdef")
	if _, known, err := arrDiscard([]ArrApp{{URL: "http://127.0.0.1:1", Key: "x"}, {URL: srv.URL, Key: "k"}}, other); known || err == nil || strings.Contains(err.Error(), "x") && strings.Contains(err.Error(), "Key") {
		t.Fatalf("%v %v", known, err)
	}
	if _, known, err := arrDiscard([]ArrApp{{URL: srv.URL, Key: "k"}}, other); known || err != nil {
		t.Fatalf("%v %v", known, err)
	}
}
