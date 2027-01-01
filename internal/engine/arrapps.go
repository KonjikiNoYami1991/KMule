package engine

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"kmule/internal/ed2k"
)

// A download that stays without sources cannot be reported as failed
// through the qBittorrent interface: those programs never read a failure
// there. So KMule can tell them itself, through their own API: the download
// is taken off their queue and blocklisted, and they look for another file.
//
// Sources come and go on eD2K, so this is slow to act on purpose:
//   - only the time KMule was connected counts, and only while the download
//     had no source at all and was not paused
//   - a download that is half done waits three times as long, one that is
//     nine tenths done is never given up
//   - one download at a time, ten minutes apart, so that neither those
//     programs nor the servers are flooded with new searches
//   - what was given up is not offered again for a month, so the same file
//     cannot come back and go round

// ArrApp is one of those programs, reached through its own API.
type ArrApp struct {
	URL    string `json:"url"`
	Key    string `json:"key"`               // never sent to the page
	KeySet bool   `json:"key_set,omitempty"` // for the page: a key is stored
}

const (
	arrDiscardGap   = 10 * time.Minute    // between two downloads given up
	arrDiscardRetry = time.Hour           // after a program could not be reached
	arrDiscardKept  = 30 * 24 * time.Hour // how long a file given up is not offered
	arrDiscardNever = 0.9                 // done beyond this: never given up
)

// arrHour is an hour of the discard setting. Tests make it shorter.
var arrHour = time.Hour

func init() {
	if d, err := time.ParseDuration(os.Getenv("KMULE_TEST_ARR_HOUR")); err == nil && d > 0 {
		arrHour = d
	}
}

// arrGivenUp is a download those programs were told to discard.
type arrGivenUp struct {
	Hash ed2k.Hash `json:"hash"`
	Name string    `json:"name"`
	App  string    `json:"app"` // which program took it off its queue
	At   time.Time `json:"at"`
}

// arrDiscardState is kept in arr-discard.json.
type arrDiscardState struct {
	Dead    map[string]int64 `json:"dead"`     // hash -> seconds without sources while connected
	GivenUp []arrGivenUp     `json:"given_up"` // newest first
}

func cleanAppURL(raw string) (string, error) {
	raw = strings.TrimRight(strings.TrimSpace(raw), "/")
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", errors.New("the address of a program must look like http://host:port")
	}
	return raw, nil
}

// arrAppsLocked keeps the list of programs sane after a change. The page
// never holds the keys: an entry that comes back without one keeps the key
// stored for its address.
func (e *Engine) arrAppsLocked(old ArrSettings) error {
	a := &e.set.Arr
	if a.Apps == nil {
		a.Apps = old.Apps // a client that does not know the setting leaves it alone
		return nil
	}
	if len(a.Apps) > 20 {
		return errors.New("too many programs")
	}
	apps := make([]ArrApp, 0, len(a.Apps))
	seen := map[string]bool{}
	for _, app := range a.Apps {
		u, err := cleanAppURL(app.URL)
		if err != nil {
			return err
		}
		key := strings.TrimSpace(app.Key)
		if key == "" {
			for _, was := range old.Apps {
				if was.URL == u {
					key = was.Key
				}
			}
		}
		if key == "" {
			return errors.New("the API key of " + u + " is missing")
		}
		if len(key) > 200 || strings.ContainsAny(key, "\r\n") {
			return errors.New("the API key of " + u + " is not valid")
		}
		if !seen[u] {
			seen[u] = true
			apps = append(apps, ArrApp{URL: u, Key: key})
		}
	}
	a.Apps = apps
	return nil
}

// arrHideKeys is what the page gets of the programs.
func arrHideKeys(apps []ArrApp) []ArrApp {
	out := make([]ArrApp, 0, len(apps))
	for _, a := range apps {
		out = append(out, ArrApp{URL: a.URL, KeySet: a.Key != ""})
	}
	return out
}

func (e *Engine) loadArrDiscardLocked() {
	e.arr.dead = map[ed2k.Hash]time.Duration{}
	var st arrDiscardState
	if b, err := os.ReadFile(e.path("arr-discard.json")); err == nil {
		json.Unmarshal(b, &st)
	}
	for k, secs := range st.Dead {
		if h, err := ed2k.ParseHash(k); err == nil {
			e.arr.dead[h] = time.Duration(secs) * time.Second
		}
	}
	e.arr.givenUp = st.GivenUp
}

func (e *Engine) saveArrDiscardLocked() {
	st := arrDiscardState{Dead: map[string]int64{}, GivenUp: e.arr.givenUp}
	for h, d := range e.arr.dead {
		if d >= time.Minute {
			st.Dead[h.String()] = int64(d / time.Second)
		}
	}
	b, _ := json.MarshalIndent(st, "", " ")
	writeFileAtomic(e.path("arr-discard.json"), b, 0o600)
}

// arrGivenUpLocked tells whether a file was given up a short while ago.
func (e *Engine) arrGivenUpLocked(hash string) bool {
	for _, g := range e.arr.givenUp {
		if g.Hash.String() == hash && time.Since(g.At) < arrDiscardKept {
			return true
		}
	}
	return false
}

// ArrGivenUp lists the downloads those programs were told to discard.
func (e *Engine) ArrGivenUp() []map[string]any {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.arrInitLocked()
	out := []map[string]any{}
	for _, g := range e.arr.givenUp {
		if len(out) < 50 {
			out = append(out, map[string]any{"hash": g.Hash.String(), "name": g.Name, "app": g.App, "at": g.At.Unix()})
		}
	}
	return out
}

// arrDiscardNeed is how long a download must have been without sources.
// ok is false when it is never given up.
func arrDiscardNeed(hours int, done, size int64) (need time.Duration, ok bool) {
	if hours <= 0 || size <= 0 {
		return 0, false
	}
	part := float64(done) / float64(size)
	need = time.Duration(hours) * arrHour
	switch {
	case part >= arrDiscardNever:
		return 0, false
	case part >= 0.5:
		need *= 3
	}
	return need, true
}

// arrDiscardLoop counts, once a minute, the time each download of those
// programs spends without sources, and gives up the ones that spent too
// long.
func (e *Engine) arrDiscardLoop() {
	step := time.Minute
	if arrHour < time.Hour {
		step = time.Second
	}
	t := time.NewTicker(step)
	defer t.Stop()
	var last, retry time.Time
	n := 0
	for {
		select {
		case <-e.stop:
			return
		case <-t.C:
		}
		n++
		kad := e.KadStatus()
		online := e.server() != nil || (kad.Running && kad.Contacts > 0)
		e.mu.Lock()
		e.arrInitLocked()
		a := e.set.Arr
		list := make(map[ed2k.Hash]*Download, len(e.downloads))
		for h, d := range e.downloads {
			list[h] = d
		}
		e.mu.Unlock()
		type cand struct {
			h             ed2k.Hash
			name          string
			paused, quiet bool
			done, size    int64
			over          time.Duration
		}
		var ours []cand
		for h, d := range list {
			d.mu.Lock()
			if d.Arr {
				ours = append(ours, cand{h: h, name: d.Name, paused: d.Paused, quiet: len(d.sources) == 0 && d.speed == 0, done: d.completed(), size: d.Size})
			}
			d.mu.Unlock()
		}
		e.mu.Lock()
		var due *cand
		alive := map[ed2k.Hash]bool{}
		for _, c := range ours {
			h := c.h
			alive[h] = true
			switch {
			case !c.quiet:
				delete(e.arr.dead, h)
			case online && !c.paused:
				e.arr.dead[h] += step
			}
			need, ok := arrDiscardNeed(a.DiscardHours, c.done, c.size)
			if ok && !c.paused && e.arr.dead[h] >= need && (due == nil || e.arr.dead[h]-need > due.over) {
				c.over = e.arr.dead[h] - need
				due = &c
			}
		}
		for h := range e.arr.dead {
			if !alive[h] {
				delete(e.arr.dead, h)
			}
		}
		if n%10 == 0 {
			e.saveArrDiscardLocked()
		}
		apps := append([]ArrApp(nil), a.Apps...)
		e.mu.Unlock()
		if due == nil || !a.Enabled || len(apps) == 0 || !online || time.Since(last) < arrDiscardGap || time.Now().Before(retry) {
			continue
		}
		app, known, err := arrDiscard(apps, due.h)
		switch {
		case err != nil:
			// A program that cannot be asked may be the one that has it.
			e.Logf("*arr: %q has had no source for too long, but %v; trying again later", due.name, err)
			retry = time.Now().Add(arrDiscardRetry)
		case !known:
			// None of them has it on its queue any more: it is left to
			// the user, and not asked about again until it finds sources.
			e.Logf("*arr: %q has had no source for too long, but no program has it on its queue: left as it is", due.name)
			e.mu.Lock()
			delete(e.arr.dead, due.h)
			e.mu.Unlock()
		default:
			last = time.Now()
			e.Logf("*arr: %q had no source for too long: %s was told to discard it and look for another", due.name, app)
			e.mu.Lock()
			delete(e.arr.dead, due.h)
			e.arr.givenUp = append([]arrGivenUp{{Hash: due.h, Name: due.name, App: app, At: time.Now()}}, e.arr.givenUp...)
			for len(e.arr.givenUp) > 500 || (len(e.arr.givenUp) > 0 && time.Since(e.arr.givenUp[len(e.arr.givenUp)-1].At) > arrDiscardKept) {
				e.arr.givenUp = e.arr.givenUp[:len(e.arr.givenUp)-1]
			}
			e.saveArrDiscardLocked()
			e.mu.Unlock()
		}
	}
}

var arrHTTP = &http.Client{Timeout: 20 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

// arrCall asks one of those programs. Errors never hold the key.
func arrCall(ctx context.Context, app ArrApp, method, path string, out any) (int, error) {
	return arrSend(ctx, app, method, path, nil, out)
}

// arrSend is arrCall with something to send.
func arrSend(ctx context.Context, app ArrApp, method, path string, in, out any) (int, error) {
	var send io.Reader
	if in != nil {
		b, _ := json.Marshal(in)
		send = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, app.URL+path, send)
	if err != nil {
		return 0, errors.New(app.URL + ": bad address")
	}
	req.Header.Set("X-Api-Key", app.Key)
	req.Header.Set("Accept", "application/json")
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := arrHTTP.Do(req)
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		return 0, fmt.Errorf("%s does not answer (%v)", app.URL, err)
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(res.Body, 8<<20))
	switch {
	case res.StatusCode == 401 || res.StatusCode == 403:
		return res.StatusCode, errors.New(app.URL + " refuses the API key")
	case res.StatusCode >= 300:
		// What the program did not like, in its own words.
		var why []struct {
			ErrorMessage string `json:"errorMessage"`
		}
		if json.Unmarshal(body, &why) == nil && len(why) > 0 && why[0].ErrorMessage != "" {
			msg := why[0].ErrorMessage
			if len(msg) > 300 {
				msg = msg[:300]
			}
			return res.StatusCode, fmt.Errorf("%s: %s", app.URL, msg)
		}
		return res.StatusCode, fmt.Errorf("%s answers %d", app.URL, res.StatusCode)
	}
	if out != nil && json.Unmarshal(body, out) != nil {
		return res.StatusCode, errors.New(app.URL + " does not answer like one of those programs")
	}
	return res.StatusCode, nil
}

// arrAppInfo finds which program is at an address: Sonarr, Radarr and
// Whisparr speak version 3 of the API, Lidarr and Readarr version 1.
func arrAppInfo(ctx context.Context, app ArrApp) (api, name, version string, err error) {
	for _, api = range []string{"v3", "v1"} {
		var st struct {
			AppName string `json:"appName"`
			Version string `json:"version"`
		}
		var code int
		code, err = arrCall(ctx, app, "GET", "/api/"+api+"/system/status", &st)
		if err == nil && st.AppName != "" {
			return api, st.AppName, st.Version, nil
		}
		if err == nil {
			err = errors.New(app.URL + " does not answer like one of those programs")
		}
		if code != 404 {
			break // only "no such version" is worth a second try
		}
	}
	return "", "", "", err
}

// ArrAppState is what a program answers and how far it is tied to KMule.
type ArrAppState struct {
	URL     string `json:"url"`
	Name    string `json:"name"`
	Version string `json:"version"`
	Indexer bool   `json:"indexer"` // KMule is among its indexers
	Client  bool   `json:"client"`  // KMule is among its download clients
	Queue   bool   `json:"queue"`   // it has a queue of downloads: it can be told to give one up
}

// arrAppKey is the key to use for an address: the one given, or else the
// one stored.
func (e *Engine) arrAppKey(rawURL, key string) (ArrApp, error) {
	u, err := cleanAppURL(rawURL)
	if err != nil {
		return ArrApp{}, err
	}
	key = strings.TrimSpace(key)
	if key == "" {
		e.mu.Lock()
		for _, was := range e.set.Arr.Apps {
			if was.URL == u {
				key = was.Key
			}
		}
		e.mu.Unlock()
	}
	if key == "" {
		return ArrApp{}, errors.New("the API key of " + u + " is missing")
	}
	return ArrApp{URL: u, Key: key}, nil
}

// arrEntry is an indexer or a download client as those programs describe
// it: only what KMule reads; the rest goes back as it came.
type arrEntry = map[string]any

func arrField(entry arrEntry, name string) any {
	fields, _ := entry["fields"].([]any)
	for _, f := range fields {
		if m, _ := f.(map[string]any); m != nil && m["name"] == name {
			return m["value"]
		}
	}
	return nil
}

func arrSetField(entry arrEntry, name string, value any) {
	fields, _ := entry["fields"].([]any)
	for _, f := range fields {
		if m, _ := f.(map[string]any); m != nil && m["name"] == name {
			m["value"] = value
		}
	}
}

// arrOurs finds KMule among the indexers or download clients of a program:
// by its name, or by the paths only KMule has.
func arrOurs(list []arrEntry) arrEntry {
	for _, entry := range list {
		base, _ := arrField(entry, "baseUrl").(string)
		urlBase, _ := arrField(entry, "urlBase").(string)
		if entry["name"] == "KMule" || strings.HasSuffix(strings.TrimRight(base, "/"), "/arr/torznab") || strings.Trim(urlBase, "/") == "arr/qbit" {
			return entry
		}
	}
	return nil
}

func arrAppState(ctx context.Context, app ArrApp) (st ArrAppState, api string, err error) {
	st.URL = app.URL
	if api, st.Name, st.Version, err = arrAppInfo(ctx, app); err != nil {
		return st, "", err
	}
	var list []arrEntry
	if _, err := arrCall(ctx, app, "GET", "/api/"+api+"/indexer", &list); err == nil {
		st.Indexer = arrOurs(list) != nil
	}
	list = nil
	if _, err := arrCall(ctx, app, "GET", "/api/"+api+"/downloadclient", &list); err == nil {
		st.Client = arrOurs(list) != nil
	}
	_, err = arrCall(ctx, app, "GET", "/api/"+api+"/queue?page=1&pageSize=1", nil)
	st.Queue = err == nil
	return st, api, nil
}

// ArrTestApp tries the address and key of a program and tells how far it
// is tied to KMule. An empty key means the one stored for that address.
func (e *Engine) ArrTestApp(ctx context.Context, rawURL, key string) (ArrAppState, error) {
	app, err := e.arrAppKey(rawURL, key)
	if err != nil {
		return ArrAppState{}, err
	}
	st, _, err := arrAppState(ctx, app)
	return st, err
}

// ArrLinkApp ties a program and KMule both ways: KMule is added to the
// program as indexer and as download client, or put right there if it is
// already, and the program is added to the ones KMule knows. own is the
// address at which the program reaches KMule.
func (e *Engine) ArrLinkApp(ctx context.Context, rawURL, key, own string) (ArrAppState, error) {
	app, err := e.arrAppKey(rawURL, key)
	if err != nil {
		return ArrAppState{}, err
	}
	u, err := url.Parse(strings.TrimRight(strings.TrimSpace(own), "/"))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil {
		return ArrAppState{}, errors.New("the address of KMule must look like http://host:4711")
	}
	host, port := u.Hostname(), 80
	if u.Scheme == "https" {
		port = 443
	}
	if p := u.Port(); p != "" {
		port, _ = strconv.Atoi(p)
	}
	prefix := strings.TrimRight(u.Path, "/") // behind a reverse proxy
	own = u.Scheme + "://" + net.JoinHostPort(host, strconv.Itoa(port)) + prefix
	e.mu.Lock()
	a := e.set.Arr
	e.mu.Unlock()
	if !a.Enabled || a.Key == "" {
		return ArrAppState{}, errors.New("turn the link with those programs on and save first")
	}
	st, api, err := arrAppState(ctx, app)
	if err != nil {
		return st, err
	}
	put := func(kind, implementation string, values map[string]any) error {
		var list, schema []arrEntry
		if _, err := arrCall(ctx, app, "GET", "/api/"+api+"/"+kind, &list); err != nil {
			return err
		}
		entry := arrOurs(list)
		method, path := "PUT", ""
		if entry == nil {
			if _, err := arrCall(ctx, app, "GET", "/api/"+api+"/"+kind+"/schema", &schema); err != nil {
				return err
			}
			for _, one := range schema {
				if one["implementation"] == implementation && entry == nil {
					entry = one
				}
			}
			if entry == nil {
				return errors.New(st.Name + " does not know " + implementation)
			}
			delete(entry, "presets")
			entry["name"], entry["enable"] = "KMule", true
			if kind == "indexer" {
				entry["enableRss"], entry["enableAutomaticSearch"], entry["enableInteractiveSearch"] = true, true, true
				if _, has := entry["appProfileId"]; has { // Prowlarr
					entry["appProfileId"] = 1
				}
			}
			method = "POST"
		} else {
			id, _ := entry["id"].(float64)
			path = "/" + strconv.Itoa(int(id))
		}
		for name, value := range values {
			arrSetField(entry, name, value)
		}
		_, err := arrSend(ctx, app, method, "/api/"+api+"/"+kind+path, entry, nil)
		return err
	}
	if err := put("indexer", "Torznab", map[string]any{"baseUrl": own + "/arr/torznab", "apiPath": "/api", "apiKey": a.Key}); err != nil {
		return st, fmt.Errorf("indexer: %w", err)
	}
	st.Indexer = true
	if err := put("downloadclient", "QBittorrent", map[string]any{"host": host, "port": port, "useSsl": u.Scheme == "https", "urlBase": prefix + "/arr/qbit", "username": "kmule", "password": a.Key}); err != nil {
		return st, fmt.Errorf("download client: %w", err)
	}
	st.Client = true
	e.mu.Lock()
	known := false
	for i, was := range e.set.Arr.Apps {
		if was.URL == app.URL {
			e.set.Arr.Apps[i].Key, known = app.Key, true
		}
	}
	if !known {
		e.set.Arr.Apps = append(e.set.Arr.Apps, app)
	}
	err = e.saveSettings()
	e.mu.Unlock()
	return st, err
}

// arrDiscard looks for a download on the queues of the programs and has the
// one that holds it take it off, blocklist it and search again. known is
// false when every program answered and none has it.
func arrDiscard(apps []ArrApp, h ed2k.Hash) (name string, known bool, err error) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	var firstErr error
	for _, app := range apps {
		api, appName, _, err := arrAppInfo(ctx, app)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		var ids []int
		for page := 1; page <= 20; page++ {
			var q struct {
				TotalRecords int `json:"totalRecords"`
				Records      []struct {
					ID         int    `json:"id"`
					DownloadID string `json:"downloadId"`
				} `json:"records"`
			}
			path := fmt.Sprintf("/api/%s/queue?page=%d&pageSize=200&includeUnknownSeriesItems=true&includeUnknownMovieItems=true&includeUnknownArtistItems=true&includeUnknownAuthorItems=true", api, page)
			var code int
			if code, err = arrCall(ctx, app, "GET", path, &q); err != nil {
				if code == 404 {
					err = nil // a program without a queue, like Prowlarr, has nothing of ours
				}
				break
			}
			for _, r := range q.Records {
				// The download id is the hash those programs read in the
				// magnet link: ours, with eight digits more.
				if id := strings.ToLower(r.DownloadID); len(id) == 40 && strings.HasPrefix(id, h.String()) {
					ids = append(ids, r.ID)
				}
			}
			if len(q.Records) == 0 || page*200 >= q.TotalRecords {
				break
			}
		}
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		done := false
		for _, id := range ids { // a season pack is one line per episode
			_, err := arrCall(ctx, app, "DELETE", fmt.Sprintf("/api/%s/queue/%d?removeFromClient=true&blocklist=true&skipRedownload=false&changeCategory=false", api, id), nil)
			if err == nil {
				done = true
			} else if !done && firstErr == nil {
				firstErr = err
			}
		}
		if done {
			return appName, true, nil
		}
	}
	return "", false, firstErr
}
