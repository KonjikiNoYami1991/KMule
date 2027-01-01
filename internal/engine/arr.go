package engine

import (
	"archive/zip"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"kmule/internal/ed2k"
)

// ArrSettings is the link with Sonarr, Radarr, Prowlarr and the programs
// like them: they search through KMule and hand it their downloads. It is
// off until the user turns it on, and has a key of its own.
type ArrSettings struct {
	Enabled bool   `json:"enabled"`
	Key     string `json:"key"`
	// What is kept from a search before those programs see it.
	MinSources int `json:"min_sources"` // 0 = 2
	MinSizeMB  int `json:"min_size_mb"` // smallest video offered; 0 = 20
	// SearchSeconds is the longest one search may take; 0 = 25.
	SearchSeconds int `json:"search_seconds"`
	// StalledHours: a download with no source for this long is reported as
	// stalled; 0 = 24, -1 = never.
	StalledHours int `json:"stalled_hours"`
	// ShareDays: a finished file is reported as still shared for this many
	// days, and only then may be moved or removed by those programs;
	// 0 = for as long as it is there.
	ShareDays int `json:"share_days"`
	// Dir holds one folder per category; empty = the incoming folder.
	Dir        string            `json:"dir"`
	Categories map[string]string `json:"categories"` // name -> folder, "" = Dir/name
	// DiscardHours: a download that had no source for this many hours,
	// counted while KMule was connected, is reported to the programs below
	// so that they discard it and look for another; 0 = never.
	DiscardHours int      `json:"discard_hours"`
	Apps         []ArrApp `json:"apps"`
}

func (a ArrSettings) minSources() int {
	if a.MinSources <= 0 {
		return 2
	}
	return a.MinSources
}

func (a ArrSettings) minSize() int64 {
	if a.MinSizeMB <= 0 {
		return 20 << 20
	}
	return int64(a.MinSizeMB) << 20
}

func (a ArrSettings) searchTime() time.Duration {
	if a.SearchSeconds <= 0 {
		return 25 * time.Second
	}
	return time.Duration(a.SearchSeconds) * time.Second
}

func (a ArrSettings) stalledAfter() time.Duration {
	switch {
	case a.StalledHours < 0:
		return 0
	case a.StalledHours == 0:
		return 24 * time.Hour
	}
	return time.Duration(a.StalledHours) * time.Hour
}

// arrDone is a file that one of those programs asked for and that is
// complete. It stays listed for them until they remove it.
type arrDone struct {
	Hash      ed2k.Hash `json:"hash"`
	Name      string    `json:"name"`
	Size      int64     `json:"size"`
	Category  string    `json:"category"`
	Path      string    `json:"path"`
	Added     time.Time `json:"added"`
	Completed time.Time `json:"completed"`
	Foreign   bool      `json:"foreign,omitempty"` // was shared already: the file is not ours to delete
	OwnDir    bool      `json:"own_dir,omitempty"` // an archive, alone in a folder where it can be unpacked
}

type arrState struct {
	done      []arrDone
	cache     map[string]*arrCached
	busy      chan struct{} // one search at a time
	lastSent  time.Time
	probed    map[string]bool             // servers already tested with a made-up search
	marks     []string                    // text that fake answers carry, learned from those tests
	fakes     map[string]bool             // hashes of fake answers
	recent    []SearchResult              // what the last searches offered, newest first
	dead      map[ed2k.Hash]time.Duration // time without sources while connected
	givenUp   []arrGivenUp                // downloads those programs were told to discard
	lastPrune time.Time
}

type arrCached struct {
	at      time.Time
	results []SearchResult
	err     error
	ready   chan struct{}
	parts   []*Search // while it runs: the searches it is made of
}

const (
	arrCacheLife  = 15 * time.Minute
	arrSearchGap  = 2 * time.Second // between two searches sent to a server
	arrRecentKept = 300
)

func (e *Engine) arrInitLocked() {
	if e.arr.cache == nil {
		e.arr.cache, e.arr.probed, e.arr.fakes = map[string]*arrCached{}, map[string]bool{}, map[string]bool{}
		e.arr.busy = make(chan struct{}, 1)
	}
	if e.arr.dead == nil {
		e.arr.dead = map[ed2k.Hash]time.Duration{}
	}
}

func (e *Engine) loadArr() {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.arrInitLocked()
	if b, err := os.ReadFile(e.path("arr.json")); err == nil {
		json.Unmarshal(b, &e.arr.done)
	}
	e.loadArrDiscardLocked()
}

func (e *Engine) saveArrLocked() {
	b, _ := json.MarshalIndent(e.arr.done, "", " ")
	writeFileAtomic(e.path("arr.json"), b, 0o600)
}

// NewArrKey makes a new key; the programs that used the old one must be
// given the new one.
func (e *Engine) NewArrKey() string {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.set.Arr.Key = newArrKey()
	e.saveSettings()
	return e.set.Arr.Key
}

func newArrKey() string {
	b := make([]byte, 20)
	rand.Read(b)
	return hex.EncodeToString(b)
}

// arrSettingsLocked keeps the link's settings sane after a change.
func (e *Engine) arrSettingsLocked(old ArrSettings) error {
	a := &e.set.Arr
	a.Key = old.Key // only NewArrKey changes it
	if a.Categories == nil {
		a.Categories = old.Categories
	}
	if a.Enabled && a.Key == "" {
		a.Key = newArrKey()
	}
	a.Dir = strings.TrimSpace(a.Dir)
	if a.Dir != "" {
		if !filepath.IsAbs(a.Dir) {
			return errors.New("the folder for the *arr downloads must be an absolute path")
		}
		a.Dir = filepath.Clean(a.Dir)
	}
	if a.MinSources < 0 || a.MinSources > 1000 || a.MinSizeMB < 0 || a.MinSizeMB > 100000 || a.SearchSeconds < 0 || a.SearchSeconds > 60 ||
		a.StalledHours < -1 || a.StalledHours > 24*365 || a.ShareDays < 0 || a.ShareDays > 3650 {
		return errors.New("a value of the *arr settings is out of range")
	}
	if a.DiscardHours != 0 && (a.DiscardHours < 6 || a.DiscardHours > 24*365) {
		return errors.New("the hours before a download without sources is given up must be 0 (never) or at least 6")
	}
	return e.arrAppsLocked(old)
}

// --- categories and folders ---

func arrCategoryName(name string) string {
	name = strings.TrimSpace(ed2k.SafeName(name))
	if len(name) > 40 || strings.ContainsAny(name, `/\`) || name == "." || name == ".." {
		return ""
	}
	return name
}

func (e *Engine) arrRootLocked() string {
	if e.set.Arr.Dir != "" {
		return e.set.Arr.Dir
	}
	return e.set.IncomingDir
}

// arrDirLocked is the folder where the finished files of a category go.
func (e *Engine) arrDirLocked(category string) string {
	if category == "" {
		return e.arrRootLocked()
	}
	if p := e.set.Arr.Categories[category]; p != "" {
		return p
	}
	return filepath.Join(e.arrRootLocked(), category)
}

// arrFoldersLocked lists the category folders, which are always shared.
func (e *Engine) arrFoldersLocked() []string {
	seen := map[string]bool{e.set.IncomingDir: true}
	var out []string
	add := func(dir string) {
		if !seen[dir] {
			seen[dir] = true
			if st, err := os.Stat(dir); err == nil && st.IsDir() { // made when the first file arrives
				out = append(out, dir)
			}
		}
	}
	if len(e.set.Arr.Categories) > 0 || len(e.arr.done) > 0 {
		add(e.arrRootLocked())
	}
	for name := range e.set.Arr.Categories {
		add(e.arrDirLocked(name))
	}
	for _, d := range e.arr.done {
		add(filepath.Dir(d.Path))
	}
	sort.Strings(out)
	return out
}

// ArrCategories returns each category with its folder.
func (e *Engine) ArrCategories() map[string]string {
	e.mu.Lock()
	defer e.mu.Unlock()
	out := map[string]string{}
	for name := range e.set.Arr.Categories {
		out[name] = e.arrDirLocked(name)
	}
	return out
}

// ArrRoot is the folder that holds the category folders.
func (e *Engine) ArrRoot() string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.arrRootLocked()
}

// ArrCreateCategory adds a category; its folder is made when the first
// file arrives.
func (e *Engine) ArrCreateCategory(name, dir string) error {
	clean := arrCategoryName(name)
	if clean == "" || clean != strings.TrimSpace(name) {
		return errors.New("bad category name")
	}
	if dir != "" && !filepath.IsAbs(dir) {
		return errors.New("the folder must be an absolute path")
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.set.Arr.Categories == nil {
		e.set.Arr.Categories = map[string]string{}
	}
	if old, ok := e.set.Arr.Categories[clean]; ok && (dir == "" || old == dir) {
		return nil
	}
	e.set.Arr.Categories[clean] = dir
	return e.saveSettings()
}

// --- downloads ---

// ArrItem is one download as those programs see it.
type ArrItem struct {
	Hash      ed2k.Hash
	Name      string
	Size      int64
	Done      int64
	Speed     int64
	State     string // downloading, queued, stalled, paused, shared, finished
	Category  string
	Folder    string // the category's folder
	Content   string // the file, or the folder made for an archive
	Added     time.Time
	Completed time.Time
	Sources   int
	Uploaded  int64
}

// ArrAdd starts a download for one of those programs, or takes over one
// that is there already.
func (e *Engine) ArrAdd(l ed2k.Link, category string, paused bool) error {
	category = arrCategoryName(category)
	e.mu.Lock()
	if sf := e.shared[l.Hash]; sf != nil {
		for _, d := range e.arr.done {
			if d.Hash == l.Hash {
				e.mu.Unlock()
				return nil
			}
		}
		e.arr.done = append(e.arr.done, arrDone{Hash: l.Hash, Name: sf.Name, Size: sf.Size, Category: category, Path: sf.Path,
			Added: time.Now(), Completed: time.Now(), Foreign: true})
		e.saveArrLocked()
		e.mu.Unlock()
		return nil
	}
	e.mu.Unlock()
	if err := e.addDownload(l); err != nil {
		return err
	}
	e.mu.Lock()
	d := e.downloads[l.Hash]
	e.mu.Unlock()
	if d == nil {
		return nil // finished in the meantime
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.Arr, d.Category = true, category
	if paused {
		d.Paused = true
	}
	return d.save()
}

// arrCompleted records a finished download of those programs.
func (e *Engine) arrCompleted(d *Download, path string, ownDir bool) {
	e.mu.Lock()
	e.arr.done = append(e.arr.done, arrDone{Hash: d.Hash, Name: filepath.Base(path), Size: d.Size, Category: d.Category, Path: path,
		Added: d.Added, Completed: time.Now(), OwnDir: ownDir})
	e.saveArrLocked()
	e.mu.Unlock()
	if ownDir && strings.EqualFold(filepath.Ext(path), ".zip") {
		go func() {
			n, err := unzip(path, filepath.Dir(path))
			if err != nil {
				e.Logf("*arr: %s could not be unpacked: %v", path, err)
				return
			}
			e.Logf("*arr: unpacked %d files from %s", n, path)
			select {
			case e.rescan <- struct{}{}:
			default:
			}
		}()
	}
}

// arrOwnDir says whether a file gets a folder of its own: archives do, so
// that what is unpacked from them lies beside them, where the program that
// asked for the download looks.
func arrOwnDir(name string) bool {
	k := fileKind(name)
	return k == "archive" || k == "iso"
}

func arrBase(name string) string { return strings.TrimSuffix(name, filepath.Ext(name)) }

// unzip unpacks a zip archive into dir, refusing names that would leave it.
func unzip(path, dir string) (int, error) {
	r, err := zip.OpenReader(path)
	if err != nil {
		return 0, err
	}
	defer r.Close()
	n, total := 0, int64(0)
	for _, f := range r.File {
		if f.FileInfo().IsDir() || !f.Mode().IsRegular() && f.Mode()&os.ModeType != 0 {
			continue
		}
		if !filepath.IsLocal(f.Name) {
			return n, errors.New("the archive holds a path that leaves its folder: " + f.Name)
		}
		if total += int64(f.UncompressedSize64); n >= 20000 || total > 200<<30 {
			return n, errors.New("the archive is too large to unpack")
		}
		dst := filepath.Join(dir, filepath.FromSlash(f.Name))
		if _, err := os.Stat(dst); err == nil {
			continue
		}
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return n, err
		}
		in, err := f.Open()
		if err != nil {
			return n, err
		}
		out, err := os.OpenFile(dst+".kmule-tmp", os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o644)
		if err == nil {
			_, err = io.Copy(out, io.LimitReader(in, int64(f.UncompressedSize64)+1))
			if cerr := out.Close(); err == nil {
				err = cerr
			}
			if err == nil {
				err = os.Rename(dst+".kmule-tmp", dst)
			}
		}
		in.Close()
		if err != nil {
			os.Remove(dst + ".kmule-tmp")
			return n, err
		}
		n++
	}
	return n, nil
}

// ArrItems lists the downloads those programs asked for, finished ones
// included. An empty category lists them all.
func (e *Engine) ArrItems(category string, all bool) []ArrItem {
	var out []ArrItem
	e.mu.Lock()
	a := e.set.Arr
	stalled := a.stalledAfter()
	byHash := map[ed2k.Hash]*Download{}
	for h, d := range e.downloads {
		byHash[h] = d
	}
	e.mu.Unlock()
	for _, info := range e.Downloads() {
		h, _ := ed2k.ParseHash(info.Hash)
		d := byHash[h]
		if d == nil || !info.Arr || (!all && info.Category != category) {
			continue
		}
		d.mu.Lock()
		idle := time.Since(d.lastAlive)
		d.mu.Unlock()
		it := ArrItem{Hash: h, Name: info.Name, Size: info.Size, Done: min(info.Done, info.Size), Speed: info.Speed, Category: info.Category,
			Added: time.Unix(info.Added, 0), Sources: info.Sources}
		switch {
		case info.Paused:
			it.State = "paused"
		case info.Transferring > 0:
			it.State = "downloading"
		case info.Sources == 0 && stalled > 0 && idle > stalled:
			it.State = "stalled"
		default:
			// Waiting in the queues of the sources is how eD2K works: it
			// must not read as a failure.
			it.State = "queued"
		}
		out = append(out, it)
	}
	e.mu.Lock()
	for i := range out {
		it := &out[i]
		it.Folder = e.arrDirLocked(it.Category)
		it.Content = filepath.Join(it.Folder, it.Name)
		if arrOwnDir(it.Name) {
			it.Content = filepath.Join(it.Folder, arrBase(it.Name))
		}
	}
	prune := time.Since(e.arr.lastPrune) > time.Minute
	if prune {
		e.arr.lastPrune = time.Now()
	}
	kept, changed := e.arr.done[:0], false
	for _, d := range e.arr.done {
		if prune {
			if _, err := os.Stat(d.Path); os.IsNotExist(err) {
				changed = true // imported by moving, or deleted by hand
				continue
			}
		}
		kept = append(kept, d)
		if !all && d.Category != category {
			continue
		}
		it := ArrItem{Hash: d.Hash, Name: d.Name, Size: d.Size, Done: d.Size, State: "shared", Category: d.Category,
			Folder: filepath.Dir(d.Path), Content: d.Path, Added: d.Added, Completed: d.Completed}
		if d.OwnDir {
			it.Folder, it.Content = filepath.Dir(it.Folder), it.Folder
		}
		if a.ShareDays > 0 && time.Since(d.Completed) > time.Duration(a.ShareDays)*24*time.Hour {
			it.State = "finished"
		}
		if sf := e.shared[d.Hash]; sf != nil {
			it.Uploaded = sf.Uploaded
		}
		out = append(out, it)
	}
	e.arr.done = kept
	if changed {
		e.saveArrLocked()
	}
	e.mu.Unlock()
	return out
}

// ArrRemove takes a download off the list of those programs. An unfinished
// one is cancelled. A finished file is deleted only when asked to, and only
// when KMule itself downloaded it for them.
func (e *Engine) ArrRemove(h ed2k.Hash, deleteFile bool) {
	e.mu.Lock()
	d := e.downloads[h]
	e.mu.Unlock()
	if d != nil {
		d.mu.Lock()
		ours := d.Arr
		d.mu.Unlock()
		if ours {
			e.Remove(h)
		}
		return
	}
	e.mu.Lock()
	var gone *arrDone
	for i, done := range e.arr.done {
		if done.Hash == h {
			gone = &done
			e.arr.done = append(e.arr.done[:i], e.arr.done[i+1:]...)
			break
		}
	}
	if gone == nil {
		e.mu.Unlock()
		return
	}
	e.saveArrLocked()
	remove := deleteFile && !gone.Foreign
	if remove {
		delete(e.shared, h)
		delete(e.known, gone.Path)
	}
	e.mu.Unlock()
	if remove {
		err := os.Remove(gone.Path)
		if gone.OwnDir { // with what was unpacked from it
			err = os.RemoveAll(filepath.Dir(gone.Path))
		}
		if err != nil && !os.IsNotExist(err) {
			e.Logf("*arr: %s could not be deleted: %v", gone.Path, err)
		} else {
			e.Logf("*arr: removed %s", gone.Path)
		}
		e.offerFiles()
	}
}

// ArrSetCategory moves a download to another category. A finished file
// stays where it is.
func (e *Engine) ArrSetCategory(h ed2k.Hash, category string) {
	category = arrCategoryName(category)
	e.mu.Lock()
	d := e.downloads[h]
	for i := range e.arr.done {
		if e.arr.done[i].Hash == h {
			e.arr.done[i].Category = category
			e.saveArrLocked()
		}
	}
	e.mu.Unlock()
	if d != nil {
		d.mu.Lock()
		if d.Arr {
			d.Category = category
			d.save()
		}
		d.mu.Unlock()
	}
}

// --- search ---

// ArrQuery is one search asked by those programs.
type ArrQuery struct {
	Words string // searched on the network
	Kinds []string
}

// ArrSearch answers one search of those programs, from the servers and
// from Kad. Answers are remembered for a while, since those programs ask
// the same thing again and again and servers ban who searches too often.
//
// any holds words of which one is enough: the ways an episode is written.
//
// The search itself runs on its own and is shared by everyone who asks the
// same thing. Searches on the servers go one at a time, so with many asked
// together the last ones wait long: who asks is answered at until at the
// latest, with what was found so far. complete tells whether that was all;
// only a finished search is remembered.
func (e *Engine) ArrSearch(ctx context.Context, words string, any []string, until time.Time) (found []SearchResult, complete bool, err error) {
	query := strings.Join(strings.Fields(strings.ToLower(words)), " ")
	if query == "" {
		return nil, true, errors.New("empty search")
	}
	key := query + "\x00" + strings.Join(any, " ")
	e.mu.Lock()
	e.arrInitLocked()
	for k, c := range e.arr.cache {
		select {
		case <-c.ready:
			if time.Since(c.at) > arrCacheLife {
				delete(e.arr.cache, k)
			}
		default:
		}
	}
	c, ok := e.arr.cache[key]
	if !ok {
		c = &arrCached{ready: make(chan struct{})}
		e.arr.cache[key] = c
		go e.arrRun(key, c, query, any)
	}
	e.mu.Unlock()
	t := time.NewTimer(time.Until(until))
	defer t.Stop()
	select {
	case <-c.ready:
		return c.results, true, c.err
	case <-ctx.Done():
		return nil, false, ctx.Err()
	case <-t.C:
	case <-e.stop:
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	return arrMerge(c.parts), false, nil
}

// ArrSearching tells whether that search is running or remembered.
func (e *Engine) ArrSearching(words string, any []string) bool {
	query := strings.Join(strings.Fields(strings.ToLower(words)), " ")
	e.mu.Lock()
	defer e.mu.Unlock()
	e.arrInitLocked()
	c := e.arr.cache[query+"\x00"+strings.Join(any, " ")]
	if c == nil {
		return false
	}
	select {
	case <-c.ready:
		return time.Since(c.at) <= arrCacheLife
	default:
		return true
	}
}

// arrRun does the search of one remembered answer, whoever is waiting.
func (e *Engine) arrRun(key string, c *arrCached, query string, any []string) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		select {
		case <-e.stop:
			cancel()
		case <-ctx.Done():
		}
	}()
	finish := func(err error) {
		e.mu.Lock()
		c.results, c.err, c.at = arrMerge(c.parts), err, time.Now()
		if err != nil || len(c.results) == 0 {
			delete(e.arr.cache, key) // nothing found is asked again next time
		}
		c.parts = nil
		e.mu.Unlock()
		close(c.ready)
	}
	start := func(p SearchParams) (*Search, error) {
		s, err := e.startSearch(p, true)
		if s != nil {
			e.mu.Lock()
			c.parts = append(c.parts, s)
			e.mu.Unlock()
		}
		return s, err
	}
	e.mu.Lock()
	busy, limit := e.arr.busy, e.set.Arr.searchTime()
	e.mu.Unlock()
	// Kad does not mind being asked often: when the servers are taken, it
	// is searched at once, so that who cannot wait has something.
	kad := make(chan struct{})
	close(kad)
	nokad := false
	select {
	case busy <- struct{}{}:
	default:
		if s, _ := start(SearchParams{Query: query, Method: "kad", Any: any}); s != nil {
			nokad = true
			kad = make(chan struct{})
			go func() {
				e.arrWait(ctx, s, limit)
				close(kad)
			}()
		}
		select {
		case busy <- struct{}{}:
		case <-ctx.Done():
			finish(ctx.Err())
			return
		}
	}
	func() {
		defer func() { <-busy }()
		e.arrProbeServer(ctx)
		e.mu.Lock()
		wait := arrSearchGap - time.Since(e.arr.lastSent)
		e.mu.Unlock()
		if wait > 0 && e.server() != nil {
			select {
			case <-time.After(wait):
			case <-ctx.Done():
				return
			}
		}
		if nokad && e.server() == nil {
			return // Kad was all there is, and it is being asked already
		}
		s, _ := start(SearchParams{Query: query, Method: "auto", Any: any, NoKad: nokad})
		if s == nil {
			return
		}
		e.mu.Lock()
		e.arr.lastSent = time.Now()
		e.mu.Unlock()
		e.arrWait(ctx, s, limit)
	}()
	<-kad
	e.mu.Lock()
	none := len(c.parts) == 0
	e.mu.Unlock()
	if none {
		finish(errors.New("not connected to a server or to Kad"))
		return
	}
	finish(ctx.Err())
}

// arrMerge puts the answers of several searches together.
func arrMerge(parts []*Search) []SearchResult {
	var out []SearchResult
	at := map[string]int{}
	for _, s := range parts {
		for _, r := range s.Results {
			i, ok := at[r.Hash]
			if !ok {
				at[r.Hash] = len(out)
				out = append(out, r)
				continue
			}
			if r.Sources > out[i].Sources {
				out[i].Sources = r.Sources
			}
			if r.Complete > out[i].Complete {
				out[i].Complete = r.Complete
			}
			if out[i].Network != r.Network {
				out[i].Network = "both"
			}
		}
	}
	return out
}

// arrWait returns once the answers have stopped coming.
func (e *Engine) arrWait(ctx context.Context, s *Search, limit time.Duration) []SearchResult {
	start := time.Now()
	t := time.NewTicker(200 * time.Millisecond)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
		case <-e.stop:
		case <-t.C:
			e.mu.Lock()
			elapsed, quiet := time.Since(start), time.Since(s.lastNew)
			server := !s.Server || s.answered || elapsed > 6*time.Second
			// Kad and the round of the other servers can go on for long:
			// they are given time for as long as they bring something new.
			late := quiet > 3*time.Second && elapsed > 5*time.Second
			kad := s.kadDone || late
			// The round of the servers is left to finish: it is where most
			// of the files come from, and it has pauses of its own.
			global := !s.Global || (s.Servers > 0 && s.Asked >= s.Servers)
			e.mu.Unlock()
			if !(server && kad && global && quiet > time.Second) && elapsed < limit {
				continue
			}
		}
		break
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	s.closed = true
	return append([]SearchResult(nil), s.Results...)
}

// arrProbeServer asks the connected server, once, for words that no file
// can have. A server that answers is making its answers up: what those
// answers add to the words is remembered and marks the fakes later.
func (e *Engine) arrProbeServer(ctx context.Context) {
	if e.server() == nil {
		return
	}
	e.mu.Lock()
	addr := e.srvState.Address
	done := e.arr.probed[addr]
	e.arr.probed[addr] = true
	e.mu.Unlock()
	if done {
		return
	}
	b := make([]byte, 12)
	rand.Read(b)
	w1, w2 := "kq"+hex.EncodeToString(b[:6]), "zx"+hex.EncodeToString(b[6:])
	s, err := e.startSearch(SearchParams{Query: w1 + " " + w2, Method: "server"}, true)
	if s == nil || err != nil {
		return
	}
	res := e.arrWait(ctx, s, 4*time.Second)
	e.mu.Lock()
	e.arr.lastSent = time.Now()
	if len(res) > 0 {
		for _, r := range res {
			e.arr.fakes[r.Hash] = true
			rest := strings.ToLower(r.Name)
			rest = strings.ReplaceAll(strings.ReplaceAll(rest, w1, "\x00"), w2, "\x00")
			for _, mark := range strings.Split(rest, "\x00") {
				mark = strings.Trim(mark, " ._-")
				if ext := filepath.Ext(mark); ext != "" && fileKind(mark) != "" {
					mark = strings.Trim(strings.TrimSuffix(mark, ext), " ._-")
				}
				if len(mark) >= 5 && !strings.Contains(strings.Join(e.arr.marks, "\x00"), mark) {
					e.arr.marks = append(e.arr.marks, mark)
				}
			}
		}
	}
	marks := append([]string(nil), e.arr.marks...)
	e.mu.Unlock()
	if len(res) > 0 {
		e.Logf("*arr: server %s answers a search for made-up words with %d files: its fakes are kept from Sonarr and the others (marks: %q)", addr, len(res), marks)
	}
}

// ArrFilter keeps, of the answers to a search, what is worth offering:
// files of the right kind, large enough, with enough sources, and none of
// the fakes a server was caught making up.
func (e *Engine) ArrFilter(results []SearchResult, kinds []string) []SearchResult {
	e.mu.Lock()
	a := e.set.Arr
	marks := append([]string(nil), e.arr.marks...)
	fakes := e.arr.fakes
	out := make([]SearchResult, 0, len(results))
	for _, r := range results {
		ok := false
		for _, k := range kinds {
			ok = ok || r.Type == k
		}
		// Kad counts the sources each node heard of, which is often one
		// even for a file that many have: there the limit would hide
		// nearly everything, so it holds for what servers report.
		enough := r.Sources >= a.minSources() || (r.Network != "ed2k" && r.Sources >= 1)
		if !ok || !enough || fakes[r.Hash] || notOnED2K(r.Hash) || e.arrGivenUpLocked(r.Hash) {
			continue
		}
		if r.Type == "video" && r.Size < a.minSize() {
			continue
		}
		low := strings.ToLower(r.Name)
		fake := false
		for _, m := range marks {
			fake = fake || strings.Contains(low, m)
		}
		if fake {
			continue
		}
		out = append(out, r)
	}
	e.mu.Unlock()
	sort.SliceStable(out, func(i, j int) bool { return out[i].Sources > out[j].Sources })
	return out
}

// notOnED2K recognises entries that only advertise a file of another
// network, as the "[torrent ...]" and "[usenet ...]" ones seen on the real
// network do: their hashes all begin with ed2b01, which the hash of a real
// file does once in sixteen million. Nothing can be downloaded from them.
func notOnED2K(hash string) bool { return strings.HasPrefix(strings.ToLower(hash), "ed2b01") }

// ArrRemember keeps what was offered, for the feeds those programs read
// when they are not searching for anything in particular.
func (e *Engine) ArrRemember(results []SearchResult) {
	e.mu.Lock()
	defer e.mu.Unlock()
	seen := map[string]bool{}
	merged := make([]SearchResult, 0, len(results)+len(e.arr.recent))
	for _, r := range append(append([]SearchResult(nil), results...), e.arr.recent...) {
		if !seen[r.Hash] && len(merged) < arrRecentKept {
			seen[r.Hash] = true
			merged = append(merged, r)
		}
	}
	e.arr.recent = merged
}

// ArrRecent returns what the last searches offered.
func (e *Engine) ArrRecent() []SearchResult {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]SearchResult(nil), e.arr.recent...)
}
