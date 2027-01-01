package arr

import (
	"encoding/json"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"kmule/internal/ed2k"
	"kmule/internal/engine"
)

// The part of qBittorrent's web API that Sonarr, Radarr and the tools
// around them use. KMule says it is qBittorrent 5 (web API 2.11.2).
const (
	qbitBase    = "/arr/qbit/api/v2/"
	qbitVersion = "v5.0.0"
	qbitAPI     = "2.11.2"
	qbitCookie  = "SID"
	qbitSession = 7 * 24 * time.Hour
)

func (s *Server) qbitRoutes(mux *http.ServeMux) {
	mux.HandleFunc(qbitBase+"auth/login", s.qbitLogin)
	mux.HandleFunc(qbitBase+"auth/logout", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("Ok.")) })
	a := func(path string, h http.HandlerFunc) {
		mux.HandleFunc(qbitBase+path, func(w http.ResponseWriter, r *http.Request) {
			if !s.qbitAuthorized(r) {
				http.Error(w, "Forbidden", http.StatusForbidden)
				return
			}
			r.ParseMultipartForm(4 << 20) // forms arrive in either encoding
			h(w, r)
		})
	}
	text := func(v string) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(v)) }
	}
	a("app/version", text(qbitVersion))
	a("app/webapiVersion", text(qbitAPI))
	a("app/buildInfo", func(w http.ResponseWriter, r *http.Request) {
		sendJSON(w, map[string]any{"qt": "6.7.0", "libtorrent": "2.0.10.0", "boost": "1.86", "openssl": "3.3.0", "bitness": 64})
	})
	a("app/preferences", s.qbitPreferences)
	a("app/setPreferences", text(""))
	a("app/defaultSavePath", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(s.eng.ArrRoot())) })
	a("transfer/info", func(w http.ResponseWriter, r *http.Request) {
		o := s.eng.Overview()
		status := "firewalled"
		if o.Server.Connected || o.Kad.Running {
			status = "connected"
		}
		sendJSON(w, map[string]any{"dl_info_speed": o.DownloadSpeed, "up_info_speed": o.UploadSpeed, "dl_info_data": 0, "up_info_data": o.Uploaded,
			"dl_rate_limit": 0, "up_rate_limit": 0, "dht_nodes": o.Kad.Contacts, "connection_status": status})
	})
	a("torrents/info", s.qbitInfo)
	a("torrents/properties", s.qbitProperties)
	a("torrents/files", s.qbitFiles)
	a("torrents/trackers", func(w http.ResponseWriter, r *http.Request) { sendJSON(w, []any{}) })
	a("torrents/add", s.qbitAdd)
	a("torrents/delete", s.qbitDelete)
	a("torrents/categories", func(w http.ResponseWriter, r *http.Request) {
		out := map[string]any{}
		for name, dir := range s.eng.ArrCategories() {
			out[name] = map[string]string{"name": name, "savePath": dir}
		}
		sendJSON(w, out)
	})
	category := func(w http.ResponseWriter, r *http.Request) {
		if err := s.eng.ArrCreateCategory(r.FormValue("category"), r.FormValue("savePath")); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
		}
	}
	a("torrents/createCategory", category)
	a("torrents/editCategory", category)
	a("torrents/setCategory", func(w http.ResponseWriter, r *http.Request) {
		name := r.FormValue("category")
		if name != "" {
			if err := s.eng.ArrCreateCategory(name, ""); err != nil {
				http.Error(w, err.Error(), http.StatusConflict)
				return
			}
		}
		for _, h := range s.qbitHashes(r) {
			s.eng.ArrSetCategory(h, name)
		}
	})
	pause := func(paused bool) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			for _, h := range s.qbitHashes(r) {
				s.eng.SetPaused(h, paused)
			}
		}
	}
	a("torrents/pause", pause(true))
	a("torrents/stop", pause(true))
	a("torrents/resume", pause(false))
	a("torrents/start", pause(false))
	// Things that have no meaning on eD2K are accepted and do nothing, so
	// that a program that sets them does not take the answer for a failure.
	for _, path := range []string{"setShareLimits", "topPrio", "bottomPrio", "increasePrio", "decreasePrio", "setForceStart", "addTags", "removeTags",
		"createTags", "deleteTags", "recheck", "reannounce", "setSuperSeeding", "setAutoManagement", "setDownloadLimit", "setUploadLimit", "setLocation"} {
		a("torrents/"+path, text(""))
	}
	a("torrents/tags", func(w http.ResponseWriter, r *http.Request) { sendJSON(w, []string{}) })
}

func sendJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(v)
}

// qbitLogin takes KMule's *arr key as the password; the user name is not
// looked at, since those programs insist on sending one.
func (s *Server) qbitLogin(w http.ResponseWriter, r *http.Request) {
	r.ParseMultipartForm(1 << 20)
	if !s.keyOK(r, r.FormValue("password")) {
		w.Write([]byte("Fails."))
		return
	}
	sid := randomHex(24)
	s.mu.Lock()
	for id, exp := range s.sessions {
		if time.Now().After(exp) {
			delete(s.sessions, id)
		}
	}
	s.sessions[sid] = time.Now().Add(qbitSession)
	s.mu.Unlock()
	http.SetCookie(w, &http.Cookie{Name: qbitCookie, Value: sid, Path: "/arr/qbit", HttpOnly: true, SameSite: http.SameSiteStrictMode})
	w.Write([]byte("Ok."))
}

func (s *Server) qbitAuthorized(r *http.Request) bool {
	if auth := r.Header.Get("Authorization"); strings.HasPrefix(auth, "Bearer ") {
		return s.keyOK(r, strings.TrimPrefix(auth, "Bearer "))
	}
	if _, pass, ok := r.BasicAuth(); ok {
		return s.keyOK(r, pass)
	}
	c, err := r.Cookie(qbitCookie)
	if err != nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	exp, ok := s.sessions[c.Value]
	return ok && time.Now().Before(exp)
}

func (s *Server) qbitPreferences(w http.ResponseWriter, r *http.Request) {
	// Nothing is ever removed by a ratio or time limit of KMule's own: it
	// is the asking program that removes a download, after importing it.
	sendJSON(w, map[string]any{
		"save_path": s.eng.ArrRoot(), "temp_path_enabled": false,
		"max_ratio_enabled": false, "max_ratio": -1, "max_ratio_act": 0,
		"max_seeding_time_enabled": false, "max_seeding_time": -1,
		"max_inactive_seeding_time_enabled": false, "max_inactive_seeding_time": -1,
		"queueing_enabled": false, "dht": true,
	})
}

// qbitHashes reads the "hashes" field: hashes joined by "|", or "all".
func (s *Server) qbitHashes(r *http.Request) []ed2k.Hash {
	text := r.FormValue("hashes")
	if text == "" {
		text = r.FormValue("hash")
	}
	var out []ed2k.Hash
	if text == "all" {
		for _, it := range s.eng.ArrItems("", true) {
			out = append(out, it.Hash)
		}
		return out
	}
	for _, one := range strings.Split(text, "|") {
		one = strings.TrimSpace(one)
		if len(one) == 40 {
			one = one[:32]
		}
		if h, err := ed2k.ParseHash(one); err == nil {
			out = append(out, h)
		}
	}
	return out
}

func qbitItem(it engine.ArrItem) map[string]any {
	left := it.Size - it.Done
	eta := int64(8640000) // qBittorrent's "unknown"
	if it.Speed > 0 && left > 0 {
		eta = left / it.Speed
	}
	ratio := 0.0
	if it.Size > 0 {
		ratio = float64(it.Uploaded) / float64(it.Size)
	}
	// While a finished file is shared it has no limit, so it is copied or
	// hard-linked and left alone. Once the sharing time is over it is
	// "stopped, limit reached": only then may it be moved or removed.
	state, ratioLimit, completed := "", -1.0, int64(-1)
	switch it.State {
	case "downloading":
		state = "downloading"
	case "queued":
		state = "queuedDL"
	case "stalled":
		state = "stalledDL"
	case "paused":
		state = "stoppedDL"
	case "shared":
		state, eta = "stalledUP", 8640000
	case "finished":
		state, ratioLimit, eta = "stoppedUP", 0, 8640000
	}
	progress := 0.0
	if it.Size > 0 {
		progress = float64(it.Done) / float64(it.Size)
	}
	seeding := int64(0)
	if !it.Completed.IsZero() {
		completed = it.Completed.Unix()
		seeding = int64(time.Since(it.Completed).Seconds())
		progress = 1
	}
	hash := btih(it.Hash.String())
	return map[string]any{
		"hash": hash, "infohash_v1": hash, "infohash_v2": "", "name": it.Name, "size": it.Size, "total_size": it.Size,
		"progress": progress, "eta": eta, "state": state, "category": it.Category, "tags": "",
		"save_path": it.Folder, "content_path": it.Content, "root_path": "", "download_path": "",
		"ratio": ratio, "ratio_limit": ratioLimit, "max_ratio": ratioLimit, "seeding_time": seeding, "seeding_time_limit": -1, "max_seeding_time": -1,
		"inactive_seeding_time_limit": -1, "max_inactive_seeding_time": -1,
		"last_activity": time.Now().Unix(), "added_on": it.Added.Unix(), "completion_on": completed,
		"dlspeed": it.Speed, "upspeed": 0, "downloaded": it.Done, "completed": it.Done, "amount_left": left, "uploaded": it.Uploaded,
		"num_seeds": it.Sources, "num_complete": it.Sources, "num_leechs": 0, "num_incomplete": 0, "availability": -1,
		"priority": 0, "auto_tmm": false, "force_start": false, "seq_dl": false, "f_l_piece_prio": false, "super_seeding": false,
		"tracker": "", "trackers_count": 0, "magnet_uri": magnet(engine.SearchResult{Hash: it.Hash.String(), Name: it.Name, Size: it.Size}),
	}
}

func (s *Server) qbitInfo(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	_, byCategory := q["category"]
	items := s.eng.ArrItems(q.Get("category"), !byCategory)
	want := map[ed2k.Hash]bool{}
	if q.Get("hashes") != "" && q.Get("hashes") != "all" {
		for _, h := range s.qbitHashes(r) {
			want[h] = true
		}
	}
	out := []map[string]any{}
	for _, it := range items {
		if len(want) == 0 || want[it.Hash] {
			out = append(out, qbitItem(it))
		}
	}
	sendJSON(w, out)
}

func (s *Server) qbitFind(r *http.Request) (engine.ArrItem, bool) {
	hashes := s.qbitHashes(r)
	if len(hashes) == 1 {
		for _, it := range s.eng.ArrItems("", true) {
			if it.Hash == hashes[0] {
				return it, true
			}
		}
	}
	return engine.ArrItem{}, false
}

func (s *Server) qbitProperties(w http.ResponseWriter, r *http.Request) {
	it, ok := s.qbitFind(r)
	if !ok {
		http.Error(w, "Not Found", http.StatusNotFound)
		return
	}
	item := qbitItem(it)
	sendJSON(w, map[string]any{"hash": item["hash"], "name": it.Name, "save_path": it.Folder, "seeding_time": item["seeding_time"],
		"total_size": it.Size, "addition_date": it.Added.Unix(), "completion_date": item["completion_on"], "share_ratio": item["ratio"],
		"total_downloaded": it.Done, "total_uploaded": it.Uploaded, "dl_speed": it.Speed, "eta": item["eta"], "seeds": it.Sources, "comment": "eD2K"})
}

func (s *Server) qbitFiles(w http.ResponseWriter, r *http.Request) {
	it, ok := s.qbitFind(r)
	if !ok {
		http.Error(w, "Not Found", http.StatusNotFound)
		return
	}
	progress := 0.0
	if it.Size > 0 {
		progress = float64(it.Done) / float64(it.Size)
	}
	name := it.Name
	if rel, err := filepath.Rel(it.Folder, it.Content); err == nil && rel != it.Name {
		name = filepath.ToSlash(filepath.Join(rel, it.Name)) // an archive in its own folder
	}
	sendJSON(w, []map[string]any{{"index": 0, "name": name, "size": it.Size, "progress": progress, "priority": 1, "is_seed": it.Done == it.Size, "availability": -1}})
}

func (s *Server) qbitAdd(w http.ResponseWriter, r *http.Request) {
	if r.MultipartForm != nil && len(r.MultipartForm.File) > 0 {
		http.Error(w, "KMule is an eD2K client: it takes the links of its own indexer, not torrent files.", http.StatusUnsupportedMediaType)
		return
	}
	category := r.FormValue("category")
	if category != "" {
		if err := s.eng.ArrCreateCategory(category, ""); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
	}
	paused := r.FormValue("paused") == "true" || r.FormValue("stopped") == "true"
	added := 0
	for _, line := range strings.Fields(r.FormValue("urls")) {
		l, err := s.linkFromMagnet(line)
		if err == nil {
			err = s.eng.ArrAdd(l, category, paused)
		}
		if err != nil {
			s.eng.Logf("*arr: download refused: %v", err)
			continue
		}
		added++
	}
	if added == 0 {
		w.Write([]byte("Fails."))
		return
	}
	w.Write([]byte("Ok."))
}

func (s *Server) qbitDelete(w http.ResponseWriter, r *http.Request) {
	deleteFiles := r.FormValue("deleteFiles") == "true"
	for _, h := range s.qbitHashes(r) {
		s.eng.ArrRemove(h, deleteFiles)
	}
}
