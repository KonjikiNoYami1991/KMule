package arr

import (
	"bytes"
	"context"
	"encoding/xml"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"kmule/internal/ed2k"
	"kmule/internal/engine"
)

const caps = `<?xml version="1.0" encoding="UTF-8"?>
<caps>
  <server version="1.0" title="KMule" strapline="eD2K and Kad" url="https://github.com/"/>
  <limits max="100" default="100"/>
  <registration available="no" open="no"/>
  <searching>
    <search available="yes" supportedParams="q"/>
    <tv-search available="yes" supportedParams="q,season,ep"/>
    <movie-search available="yes" supportedParams="q"/>
    <music-search available="yes" supportedParams="q"/>
    <audio-search available="yes" supportedParams="q"/>
    <book-search available="yes" supportedParams="q"/>
  </searching>
  <categories>
    <category id="2000" name="Movies">
      <subcat id="2030" name="Movies/SD"/>
      <subcat id="2040" name="Movies/HD"/>
      <subcat id="2045" name="Movies/UHD"/>
    </category>
    <category id="3000" name="Audio">
      <subcat id="3010" name="Audio/MP3"/>
      <subcat id="3040" name="Audio/Lossless"/>
    </category>
    <category id="4000" name="PC"/>
    <category id="5000" name="TV">
      <subcat id="5030" name="TV/SD"/>
      <subcat id="5040" name="TV/HD"/>
      <subcat id="5045" name="TV/UHD"/>
    </category>
    <category id="7000" name="Books">
      <subcat id="7020" name="Books/EBook"/>
    </category>
    <category id="8000" name="Other"/>
  </categories>
</caps>
`

// offered is what is remembered of a file shown to those programs: they
// come back for it with nothing but a hash.
type offered struct {
	first time.Time
	name  string
	size  int64
}

func xmlText(s string) string {
	var b bytes.Buffer
	xml.EscapeText(&b, []byte(s))
	return b.String()
}

func torznabError(w http.ResponseWriter, code int, text string) {
	w.Header().Set("Content-Type", "application/xml; charset=utf-8")
	fmt.Fprintf(w, `<?xml version="1.0" encoding="UTF-8"?>`+"\n"+`<error code="%d" description="%s"/>`+"\n", code, xmlText(text))
}

// words turns a title into the words searched on the network.
func words(q string) []string {
	clean := strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return unicode.ToLower(r)
		}
		return ' '
	}, q)
	return strings.Fields(clean)
}

// searchWords leaves out articles and the like: on the real network a
// search for "the" and a title misses files that the title alone finds.
func searchWords(all []string) []string {
	var out []string
	for _, w := range all {
		if !stopWords[w] {
			out = append(out, w)
		}
	}
	if len(out) == 0 {
		return all
	}
	return out
}

var stopWords = func() map[string]bool {
	m := map[string]bool{}
	for _, w := range strings.Fields("the a an and of il lo la i gli le un uno una e di del della dei el los las y de les des et du der die das und") {
		m[w] = true
	}
	return m
}()

var (
	yearWord = regexp.MustCompile(`^(19|20)\d\d$`)
	hdName   = regexp.MustCompile(`(?i)(^|[^a-z0-9])(720p|1080[pi]|bdrip|brrip|bluray|blu-ray|hdtv|web-?dl|webrip|hdrip|x265|hevc)([^a-z0-9]|$)`)
	uhdName  = regexp.MustCompile(`(?i)(^|[^a-z0-9])(2160p|4k|uhd)([^a-z0-9]|$)`)
	tvName   = regexp.MustCompile(`(?i)(^|[^a-z0-9])(s\d{1,2}[ ._-]?e\d{1,3}|\d{1,2}x\d{2,3})([^0-9]|$)`)
)

func episodeMatch(season, ep int) *regexp.Regexp {
	return regexp.MustCompile(fmt.Sprintf(`(?i)(^|[^a-z0-9])s0*%d[ ._-]?e0*%d([^0-9]|$)|(^|[^0-9])0*%dx0*%d([^0-9]|$)`, season, ep, season, ep))
}

func seasonMatch(season int) *regexp.Regexp {
	return regexp.MustCompile(fmt.Sprintf(`(?i)(^|[^a-z0-9])s0*%d([ ._-]?e\d+|[^a-z0-9]|$)|(^|[^0-9])0*%dx\d+|(season|stagione|saison|staffel|temporada|serie)\W*0*%d([^0-9]|$)`, season, season, season))
}

// kindsFor says which kinds of file answer a request, from its type and
// from the categories it names.
func kindsFor(t string, cats []int) (kinds []string, family int) {
	add := func(k ...string) {
		for _, one := range k {
			found := false
			for _, have := range kinds {
				found = found || have == one
			}
			if !found {
				kinds = append(kinds, one)
			}
		}
	}
	families := map[int]bool{}
	for _, c := range cats {
		f := c / 1000 * 1000
		families[f] = true
		switch f {
		case 2000, 5000, 6000:
			add("video")
		case 3000:
			add("audio", "archive")
		case 4000, 1000:
			add("program", "archive", "iso")
		case 7000:
			add("document", "archive")
		default:
			add("video", "audio", "document", "archive", "iso")
		}
	}
	if len(families) == 1 {
		for f := range families {
			family = f
		}
	}
	switch t {
	case "tvsearch":
		family = 5000
	case "movie":
		family = 2000
	case "music", "audio":
		if len(kinds) == 0 {
			add("audio", "archive")
		}
		family = 3000
	case "book":
		if len(kinds) == 0 {
			add("document", "archive")
		}
		family = 7000
	}
	if len(kinds) == 0 {
		if family == 2000 || family == 5000 {
			add("video")
		} else {
			add("video", "audio", "document", "archive", "iso")
		}
	}
	return kinds, family
}

// categoriesOf gives a file its Newznab categories.
func categoriesOf(r engine.SearchResult, family int) []int {
	if family == 0 {
		switch r.Type {
		case "video":
			family = 2000
			if tvName.MatchString(r.Name) {
				family = 5000
			}
		case "audio":
			family = 3000
		case "document":
			family = 7000
		case "program":
			family = 4000
		default:
			family = 8000
		}
	}
	out := []int{family}
	switch {
	case family != 2000 && family != 5000 || r.Type != "video":
	case uhdName.MatchString(r.Name):
		out = append(out, family+45)
	case hdName.MatchString(r.Name):
		out = append(out, family+40)
	default:
		out = append(out, family+30)
	}
	return out
}

// seasonEpisodes is how many episodes a search for a whole season names.
const seasonEpisodes = 32

// answerWithin is how long a search of those programs may take: Sonarr and
// Radarr wait 100 seconds for an indexer.
const answerWithin = 70 * time.Second

const placeholderHash = "00000000000000000000000000000000"

// btih dresses an eD2K hash as the hash of a torrent, which is what those
// programs track a download by.
func btih(ed2kHash string) string { return strings.ToLower(ed2kHash) + strings.ToLower(ed2kHash[:8]) }

func magnet(r engine.SearchResult) string {
	return "magnet:?xt=urn:btih:" + btih(r.Hash) + "&dn=" + url.QueryEscape(r.Name) + "&xl=" + strconv.FormatInt(r.Size, 10)
}

func (s *Server) torznab(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	if !s.keyOK(r, q.Get("apikey")) {
		torznabError(w, 100, "Incorrect user credentials")
		return
	}
	t := q.Get("t")
	if t == "caps" {
		w.Header().Set("Content-Type", "application/xml; charset=utf-8")
		w.Write([]byte(caps))
		return
	}
	switch t {
	case "search", "tvsearch", "movie", "music", "audio", "book":
	default:
		torznabError(w, 202, "No such function")
		return
	}
	var cats []int
	for _, c := range strings.Split(q.Get("cat"), ",") {
		if n, err := strconv.Atoi(strings.TrimSpace(c)); err == nil {
			cats = append(cats, n)
		}
	}
	kinds, family := kindsFor(t, cats)
	title := searchWords(words(q.Get("q")))
	var results []engine.SearchResult
	if len(title) == 0 {
		// Nothing is asked for: this is the feed read every few minutes.
		// eD2K has no "latest files", so the feed is what the last
		// searches found.
		results = s.eng.ArrFilter(s.eng.ArrRecent(), kinds)
		if len(results) == 0 {
			// Those programs refuse an indexer whose feed is empty when
			// they test it. This entry has no release they can recognise,
			// so nothing is ever downloaded from it.
			results = []engine.SearchResult{{Hash: placeholderHash, Name: "KMule is connected - eD2K has no feed of new files", Size: 1}}
		}
	} else {
		type query struct {
			words []string
			any   []string // one of these is enough
		}
		var queries []query
		var keep *regexp.Regexp
		season, errS := strconv.Atoi(strings.TrimLeft(strings.ToLower(q.Get("season")), "s"))
		ep := q.Get("ep")
		// The ways episodes are written on eD2K: S01E02, 1x02, 01x02. Each
		// is one word for a server or a Kad node.
		episode := func(n int) []string {
			forms := []string{fmt.Sprintf("s%02de%02d", season, n), fmt.Sprintf("%dx%02d", season, n)}
			if season < 10 {
				forms = append(forms, fmt.Sprintf("%02dx%02d", season, n))
			}
			return forms
		}
		wholeSeason := func() []string {
			var all []string
			for n := 1; n <= seasonEpisodes; n++ {
				all = append(all, episode(n)...)
			}
			return all
		}
		with := func(more ...string) []string { return append(append([]string{}, title...), more...) }
		switch {
		case t == "tvsearch" && errS == nil && strings.Contains(ep, "/"): // a daily show: year and month/day
			queries = []query{{words: with(append([]string{strconv.Itoa(season)}, strings.Split(ep, "/")...)...)}}
		case t == "tvsearch" && errS == nil && ep != "":
			n, err := strconv.Atoi(ep)
			if err != nil {
				torznabError(w, 201, "Incorrect parameter")
				return
			}
			queries = []query{{words: title, any: episode(n)}}
			keep = episodeMatch(season, n)
			// Several episodes of a season asked together, as when a whole
			// season is wanted episode by episode, share one search for
			// the season: searches on the servers go one at a time.
			if all := wholeSeason(); n <= seasonEpisodes && (s.eng.ArrSearching(strings.Join(title, " "), all) || s.otherEpisode(strings.Join(title, " "), season, n)) {
				queries = []query{{words: title, any: all}}
			}
		case t == "tvsearch" && errS == nil:
			// A search for the title alone is cut short at a few hundred
			// files of any season, so the season's episodes are asked by
			// name as well; the title alone finds the season packs.
			queries = []query{{words: title, any: wholeSeason()}, {words: title}}
			keep = seasonMatch(season)
		case yearWord.MatchString(title[len(title)-1]) && len(title) > 1:
			queries = []query{{words: title}, {words: title[:len(title)-1]}} // many names on eD2K leave the year out
		default:
			queries = []query{{words: title}}
		}
		// The searches are asked together and each waits its turn inside.
		// Those programs give up after 100 seconds: before that, they get
		// what has been found, and the searches go on for the next time.
		type answer struct {
			found []engine.SearchResult
			whole bool
			err   error
		}
		answers := make([]answer, len(queries))
		until := time.Now().Add(answerWithin)
		var wg sync.WaitGroup
		for i, one := range queries {
			wg.Add(1)
			go func() {
				defer wg.Done()
				a := &answers[i]
				a.found, a.whole, a.err = s.eng.ArrSearch(r.Context(), strings.Join(one.words, " "), one.any, until)
			}()
		}
		wg.Wait()
		for i, one := range queries {
			if answers[i].whole || answers[i].err != nil {
				continue
			}
			// What comes after the answer goes to the feed, which those
			// programs read every few minutes: nothing found is lost.
			go func() {
				found, whole, _ := s.eng.ArrSearch(context.Background(), strings.Join(one.words, " "), one.any, time.Now().Add(10*time.Minute))
				if !whole {
					return
				}
				var late []engine.SearchResult
				for _, f := range found {
					if keep == nil || keep.MatchString(f.Name) {
						late = append(late, f)
					}
				}
				s.eng.ArrRemember(s.eng.ArrFilter(late, kinds))
			}()
		}
		seen := map[string]bool{}
		var lastErr error
		answered := false
		for _, a := range answers {
			if a.err != nil {
				lastErr = a.err
				continue
			}
			answered = true
			for _, one := range a.found {
				if !seen[one.Hash] && (keep == nil || keep.MatchString(one.Name)) {
					seen[one.Hash] = true
					results = append(results, one)
				}
			}
		}
		if !answered && lastErr != nil {
			torznabError(w, 900, "KMule could not search: "+lastErr.Error())
			return
		}
		results = s.eng.ArrFilter(results, kinds)
		s.eng.ArrRemember(results)
	}
	offset, _ := strconv.Atoi(q.Get("offset"))
	limit, err := strconv.Atoi(q.Get("limit"))
	if err != nil || limit < 1 || limit > 100 {
		limit = 100
	}
	total := len(results)
	offset = max(0, min(offset, total))
	results = results[offset:min(total, offset+limit)]

	var b bytes.Buffer
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?>` + "\n")
	b.WriteString(`<rss version="2.0" xmlns:atom="http://www.w3.org/2005/Atom" xmlns:torznab="http://torznab.com/schemas/2015/feed">` + "\n<channel>\n")
	b.WriteString("<title>KMule</title>\n<description>eD2K and Kad, searched by KMule</description>\n")
	fmt.Fprintf(&b, `<newznab:response xmlns:newznab="http://www.newznab.com/DTD/2010/feeds/attributes/" offset="%d" total="%d"/>`+"\n", offset, total)
	now := time.Now()
	s.mu.Lock()
	if len(s.offers) > 20000 {
		s.offers = map[string]offered{}
	}
	for _, one := range results {
		o, ok := s.offers[one.Hash]
		if !ok && one.Hash == placeholderHash {
			o = offered{first: now}
		} else if !ok {
			o = offered{first: now, name: one.Name, size: one.Size}
			s.offers[one.Hash] = o
		}
		link := xmlText(magnet(one))
		fmt.Fprintf(&b, "<item>\n<title>%s</title>\n<guid isPermaLink=\"false\">ed2k:%s</guid>\n<pubDate>%s</pubDate>\n<size>%d</size>\n<link>%s</link>\n",
			xmlText(one.Name), one.Hash, o.first.UTC().Format(time.RFC1123Z), one.Size, link)
		fmt.Fprintf(&b, "<enclosure url=\"%s\" length=\"%d\" type=\"application/x-bittorrent\"/>\n", link, one.Size)
		attr := func(name string, value any) {
			fmt.Fprintf(&b, "<torznab:attr name=\"%s\" value=\"%v\"/>\n", name, value)
		}
		for _, c := range categoriesOf(one, family) {
			attr("category", c)
			fmt.Fprintf(&b, "<category>%d</category>\n", c)
		}
		// eD2K has no seeders: the sources a server or Kad counts are the
		// nearest thing, and complete ones are counted when known.
		attr("seeders", one.Sources)
		attr("peers", one.Sources)
		attr("size", one.Size)
		attr("infohash", btih(one.Hash))
		attr("magneturl", link)
		attr("downloadvolumefactor", 0)
		attr("uploadvolumefactor", 1)
		b.WriteString("</item>\n")
	}
	s.mu.Unlock()
	b.WriteString("</channel>\n</rss>\n")
	w.Header().Set("Content-Type", "application/rss+xml; charset=utf-8")
	w.Write(b.Bytes())
}

// linkFromMagnet reads back a link made by magnet, or an ed2k link.
func (s *Server) linkFromMagnet(text string) (ed2k.Link, error) {
	text = strings.TrimSpace(text)
	if strings.HasPrefix(strings.ToLower(text), "ed2k://") {
		return ed2k.ParseLink(text)
	}
	u, err := url.Parse(text)
	if err != nil || u.Scheme != "magnet" {
		return ed2k.Link{}, fmt.Errorf("KMule takes the links its own indexer gives, or ed2k links")
	}
	v := u.Query()
	xt := strings.ToLower(v.Get("xt"))
	if !strings.HasPrefix(xt, "urn:btih:") || len(xt) != len("urn:btih:")+40 || xt[9:17] != xt[41:49] {
		return ed2k.Link{}, fmt.Errorf("this magnet link is a torrent, not a file of KMule's indexer")
	}
	h, err := ed2k.ParseHash(xt[9:41])
	if err != nil {
		return ed2k.Link{}, err
	}
	if h.String() == placeholderHash {
		return ed2k.Link{}, fmt.Errorf("this entry only says that the indexer works")
	}
	l := ed2k.Link{Hash: h}
	if name := v.Get("dn"); name != "" {
		l.Name = ed2k.SafeName(name)
	}
	l.Size, _ = strconv.ParseInt(v.Get("xl"), 10, 64)
	s.mu.Lock()
	o, ok := s.offers[h.String()]
	s.mu.Unlock()
	if ok && (l.Size <= 0 || l.Name == "") {
		l.Name, l.Size = o.name, o.size
	}
	if l.Size <= 0 || l.Name == "" {
		return ed2k.Link{}, fmt.Errorf("the link lost the file's name or size on the way")
	}
	return l, nil
}

// otherEpisode notes that this episode was asked and tells whether another
// one of the same season was asked a short while ago.
func (s *Server) otherEpisode(title string, season, n int) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.episodes == nil {
		s.episodes = map[string]map[int]time.Time{}
	}
	for k, eps := range s.episodes {
		for e, at := range eps {
			if time.Since(at) > 15*time.Minute {
				delete(eps, e)
			}
		}
		if len(eps) == 0 {
			delete(s.episodes, k)
		}
	}
	key := title + "\x00" + strconv.Itoa(season)
	eps := s.episodes[key]
	if eps == nil {
		eps = map[int]time.Time{}
		s.episodes[key] = eps
	}
	eps[n] = time.Now()
	return len(eps) > 1
}
