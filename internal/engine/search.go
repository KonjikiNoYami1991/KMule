package engine

import (
	"errors"
	"path"
	"strings"
	"time"

	"kmule/internal/ed2k"
	"kmule/internal/kad"
)

const (
	maxSearches      = 8
	maxSearchResults = 2000
)

// SearchParams is what the user asks for.
type SearchParams struct {
	Query      string `json:"query"`
	Method     string `json:"method"` // auto (all servers and Kad), server (the connected one), global (all servers), kad
	Type       string `json:"type"`   // "", audio, video, image, program, document, archive, iso
	MinSize    int64  `json:"min_size"`
	MaxSize    int64  `json:"max_size"`
	MinSources int    `json:"min_sources"`
	Ext        string `json:"ext"`
	// Any holds words of which one is enough, beside the query's words that
	// must all be there: the ways an episode is written, for instance.
	Any []string `json:"-"`
	// NoKad keeps an "auto" search to the servers.
	NoKad bool `json:"-"`
}

// SearchResult is one file found by a search.
type SearchResult struct {
	Hash     string `json:"hash"`
	Name     string `json:"name"`
	Size     int64  `json:"size"`
	Sources  int    `json:"sources"`
	Complete int    `json:"complete"`
	Type     string `json:"type"`    // kind of file, from its extension
	Network  string `json:"network"` // ed2k, kad or both
	Link     string `json:"link"`
	State    string `json:"state"` // "", downloading, shared
}

// Search is one search and its results. Several stay open side by side.
type Search struct {
	ID int `json:"id"`
	SearchParams
	Started time.Time      `json:"started"`
	Results []SearchResult `json:"results"`
	Server  bool           `json:"server"`  // sent to a server
	Kad     bool           `json:"kad"`     // sent to Kad
	Global  bool           `json:"global"`  // sent to the other servers over UDP
	Servers int            `json:"servers"` // servers a global search goes to
	Asked   int            `json:"asked"`   // and how many were asked so far
	Hidden  int            `json:"hidden"`  // answers dropped by the filters
	index   map[string]int

	// A search made for a program of the *arr family is not shown among the
	// user's searches and is dropped as soon as its answer has been read.
	internal bool
	expr     *ed2k.Expr // the words asked for, to tell this search's answers from another's
	closed   bool
	answered bool // the server sent its answer
	kadDone  bool // the Kad lookup ended
	lastNew  time.Time
}

var kinds = map[string]string{}

func init() {
	for kind, exts := range map[string]string{
		"audio":    "mp3 flac ogg oga opus m4a aac wav wma ape mpc mka aiff aif ac3 dts mid wv",
		"video":    "mkv mp4 avi mov wmv mpg mpeg m4v webm ts m2ts vob flv ogm ogv divx rmvb rm 3gp asf",
		"image":    "jpg jpeg png gif bmp tif tiff webp svg psd raw heic ico",
		"program":  "exe msi apk deb rpm appimage dmg pkg bat cmd com jar sh",
		"document": "pdf epub mobi azw3 djvu doc docx odt rtf txt xls xlsx ods ppt pptx odp chm cbr cbz nfo srt",
		"archive":  "zip rar 7z tar gz bz2 xz zst tgz cab ace lzh arj",
		"iso":      "iso img bin cue nrg mdf mds ccd toast",
	} {
		for _, e := range strings.Fields(exts) {
			kinds[e] = kind
		}
	}
}

// fileKind guesses the kind of a file from its extension.
func fileKind(name string) string {
	return kinds[strings.ToLower(strings.TrimPrefix(path.Ext(name), "."))]
}

func (p *SearchParams) matches(r *SearchResult) bool {
	switch {
	case p.Type != "" && r.Type != p.Type:
	case p.MinSize > 0 && r.Size < p.MinSize:
	case p.MaxSize > 0 && r.Size > p.MaxSize:
	case p.MinSources > 0 && r.Sources < p.MinSources:
	case p.Ext != "" && !strings.EqualFold(strings.TrimPrefix(path.Ext(r.Name), "."), p.Ext):
	default:
		return true
	}
	return false
}

// serverExpr builds the search tree for a server: all terms joined by AND.
// Every constraint is also checked here, since servers apply them loosely.
func (p *SearchParams) serverExpr(words []string) []byte {
	var terms [][]byte
	for _, word := range words {
		terms = append(terms, ed2k.WordTerm(word))
	}
	if len(p.Any) > 0 {
		terms = append(terms, ed2k.AnyOf(p.Any))
	}
	str := func(tag byte, v string) {
		var w ed2k.Writer
		w.U8(0x02)
		w.Str(v)
		w.U16(1)
		w.U8(tag)
		terms = append(terms, w.Bytes())
	}
	num := func(tag, op byte, v int64) {
		var w ed2k.Writer
		if v > 0xFFFFFFFF {
			w.U8(0x08)
			w.U64(uint64(v))
		} else {
			w.U8(0x03)
			w.U32(uint32(v))
		}
		w.U8(op)
		w.U16(1)
		w.U8(tag)
		terms = append(terms, w.Bytes())
	}
	// Servers know few kinds; archives and disc images are "Pro" for them
	// together with programs, and are told apart here by extension.
	if t := map[string]string{"audio": "Audio", "video": "Video", "image": "Image", "document": "Doc",
		"program": "Pro", "archive": "Pro", "iso": "Pro"}[p.Type]; t != "" {
		str(ed2k.TagType, t)
	}
	if p.MinSize > 0 {
		num(ed2k.TagSize, 0x01, p.MinSize-1)
	}
	if p.MaxSize > 0 {
		num(ed2k.TagSize, 0x02, p.MaxSize+1)
	}
	if p.MinSources > 1 {
		num(ed2k.TagSources, 0x01, int64(p.MinSources-1))
	}
	if p.Ext != "" {
		str(0x04, p.Ext)
	}
	return ed2k.AllOf(terms)
}

// StartSearch opens a new search on the server, on Kad, or on both.
func (e *Engine) StartSearch(p SearchParams) (int, error) {
	s, err := e.startSearch(p, false)
	if s == nil {
		return 0, err
	}
	return s.ID, err
}

func (e *Engine) startSearch(p SearchParams, internal bool) (*Search, error) {
	p.Query = strings.TrimSpace(p.Query)
	p.Ext = strings.ToLower(strings.TrimPrefix(strings.TrimSpace(p.Ext), "."))
	words := strings.Fields(p.Query)
	if len(words) == 0 {
		return nil, errors.New("empty search")
	}
	if len(p.Query) > 200 || len(p.Ext) > 10 || p.MinSize < 0 || p.MaxSize < 0 || p.MinSources < 0 {
		return nil, errors.New("bad search")
	}
	switch p.Method {
	case "":
		p.Method = "auto"
	case "auto", "server", "global", "kad":
	default:
		return nil, errors.New("unknown search method")
	}
	if p.Type != "" {
		if _, ok := map[string]bool{"audio": true, "video": true, "image": true, "program": true, "document": true, "archive": true, "iso": true}[p.Type]; !ok {
			return nil, errors.New("unknown file type")
		}
	}
	s := e.server()
	node := e.kadNode()
	if node != nil && !node.Connected() {
		node = nil
	}
	if p.Method == "server" || p.Method == "global" || p.NoKad {
		node = nil
	}
	if p.Method == "kad" {
		s = nil
	}
	// The other servers answer over UDP without a login, so a global search
	// works even with no server connected.
	global := (p.Method == "auto" || p.Method == "global") && e.sudp.conn != nil && len(e.srvUDPServers()) > 0
	if internal && e.globalSearchBusy() {
		global = false // the round of the servers belongs to the search the user is watching
	}
	if s == nil && node == nil && !global {
		switch p.Method {
		case "server":
			return nil, errors.New("not connected to a server")
		case "global":
			return nil, errors.New("no servers known")
		case "kad":
			return nil, errors.New("not connected to Kad")
		}
		return nil, errors.New("not connected to a server or to Kad yet")
	}
	nameTerms := [][]byte{}
	for _, word := range words {
		nameTerms = append(nameTerms, ed2k.WordTerm(word))
	}
	if len(p.Any) > 0 {
		nameTerms = append(nameTerms, ed2k.AnyOf(p.Any))
	}
	nameExpr := ed2k.ParseExpr(ed2k.NewReader(ed2k.AllOf(nameTerms)))
	e.mu.Lock()
	e.searchSeq++
	search := &Search{ID: e.searchSeq, SearchParams: p, Started: time.Now(), Results: []SearchResult{},
		Server: s != nil, Kad: node != nil, Global: global, index: map[string]int{}, internal: internal, expr: nameExpr,
		kadDone: node == nil, lastNew: time.Now()}
	if !internal {
		e.searches = append(e.searches, search)
		if len(e.searches) > maxSearches {
			e.searches = e.searches[len(e.searches)-maxSearches:]
		}
	}
	if s != nil {
		e.srvAsked = append(e.srvAsked, search)
	}
	e.mu.Unlock()
	if node != nil {
		go e.kadSearch(node, words, search)
	}
	if global {
		go e.globalSearch(search, p.serverExpr(words), p.MinSize > 0xFFFFFFFF || p.MaxSize > 0xFFFFFFFF)
	}
	if s != nil {
		if err := s.send(ed2k.OpSearchRequest, p.serverExpr(words)); err != nil {
			return search, err
		}
	}
	return search, nil
}

// addResultLocked merges one answer into a search.
func (s *Search) addResultLocked(r SearchResult) {
	r.Type = fileKind(r.Name)
	if i, ok := s.index[r.Hash]; ok {
		old := &s.Results[i]
		old.Sources, old.Complete = max(old.Sources, r.Sources), max(old.Complete, r.Complete)
		if old.Network != r.Network {
			old.Network = "both"
		}
		return
	}
	if !s.matches(&r) || len(s.Results) >= maxSearchResults {
		s.Hidden++
		return
	}
	s.index[r.Hash] = len(s.Results)
	s.Results = append(s.Results, r)
	s.lastNew = time.Now()
}

func (e *Engine) onSearchResult(r *ed2k.Reader) {
	n := r.U32()
	var results []SearchResult
	for i := uint32(0); i < n && i < 500 && r.Err == nil; i++ {
		if res, ok := readSearchItem(r); ok {
			results = append(results, res)
		}
	}
	// A server answers searches in the order it got them. An answer that
	// never came must not shift the following ones, so old entries expire.
	e.mu.Lock()
	for len(e.srvAsked) > 1 && time.Since(e.srvAsked[0].Started) > 20*time.Second {
		e.srvAsked = e.srvAsked[1:]
	}
	if len(e.srvAsked) > 0 {
		e.search, e.srvAsked = e.srvAsked[0], e.srvAsked[1:]
	}
	if e.search != nil {
		e.search.answered = true
		for _, res := range results {
			e.search.addResultLocked(res)
		}
	}
	e.mu.Unlock()
}

// readSearchItem reads one file of a server's search answer.
func readSearchItem(r *ed2k.Reader) (SearchResult, bool) {
	h := r.Hash()
	r.U32()
	r.U16()
	res := SearchResult{Hash: h.String(), Network: "ed2k"}
	for _, t := range r.Tags() {
		switch t.ID {
		case ed2k.TagName:
			res.Name = ed2k.SafeName(t.Str)
		case ed2k.TagSize:
			res.Size |= int64(t.Int)
		case ed2k.TagSizeHi:
			res.Size |= int64(t.Int) << 32
		case ed2k.TagSources:
			res.Sources = int(t.Int)
		case ed2k.TagComplete:
			res.Complete = int(t.Int)
		}
	}
	if r.Err != nil || res.Name == "" || res.Size <= 0 {
		return res, false
	}
	res.Link = ed2k.Link{Name: res.Name, Size: res.Size, Hash: h}.String()
	return res, true
}

// kadSearch asks Kad for the longest word, telling the nodes which other
// words the names must hold, and checks the answers itself as well.
func (e *Engine) kadSearch(node *kad.Node, words []string, search *Search) {
	best := 0
	for i, w := range words {
		words[i] = strings.ToLower(w)
		if len(w) > len(words[best]) {
			best = i
		}
	}
	var terms [][]byte
	for i, w := range words {
		if i != best {
			terms = append(terms, ed2k.WordTerm(w))
		}
	}
	any := search.Any
	if len(any) > 0 {
		terms = append(terms, ed2k.AnyOf(any))
	}
	var expr *ed2k.Expr
	if len(terms) > 0 {
		expr = ed2k.ParseExpr(ed2k.NewReader(ed2k.AllOf(terms)))
	}
	node.SearchKeyword(words[best], ed2k.AllOf(terms), func(f kad.KeyFile) {
		if expr != nil && !expr.MatchText(strings.ToLower(f.Name)) {
			return
		}
		res := SearchResult{Hash: f.Hash.String(), Name: ed2k.SafeName(f.Name), Size: f.Size, Sources: f.Sources, Network: "kad"}
		if res.Name == "" || res.Size <= 0 {
			return
		}
		res.Link = ed2k.Link{Name: res.Name, Size: res.Size, Hash: f.Hash}.String()
		e.mu.Lock()
		search.addResultLocked(res)
		e.mu.Unlock()
	})
	e.mu.Lock()
	search.kadDone = true
	e.mu.Unlock()
}

// Searches returns the open searches, each result marked when the file is
// already being downloaded or shared.
func (e *Engine) Searches() []Search {
	e.mu.Lock()
	defer e.mu.Unlock()
	out := make([]Search, 0, len(e.searches))
	for _, s := range e.searches {
		c := *s
		c.Results = make([]SearchResult, len(s.Results))
		for i, r := range s.Results {
			if h, err := ed2k.ParseHash(r.Hash); err == nil {
				if _, ok := e.downloads[h]; ok {
					r.State = "downloading"
				} else if _, ok := e.shared[h]; ok {
					r.State = "shared"
				}
			}
			c.Results[i] = r
		}
		out = append(out, c)
	}
	return out
}

// CloseSearch drops a search and its results.
func (e *Engine) CloseSearch(id int) {
	e.mu.Lock()
	defer e.mu.Unlock()
	for i, s := range e.searches {
		if s.ID == id {
			e.searches = append(e.searches[:i], e.searches[i+1:]...)
			if e.search == s {
				e.search = nil
			}
			return
		}
	}
}
