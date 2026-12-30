package engine

import (
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"kmule/internal/ed2k"
	"kmule/internal/kad"
)

const (
	kadSourceEvery  = 30 * time.Minute // per download
	kadPublishEvery = 5 * time.Hour    // per shared file, as long as Kad keeps a source
	kadKeywordEvery = 24 * time.Hour
	kadSearches     = 3 // source searches at once
)

// startKad opens the Kad node. Kad failing to start is not fatal: servers
// keep working.
func (e *Engine) startKad() {
	e.mu.Lock()
	set := e.set
	e.mu.Unlock()
	if set.KadDisabled {
		return
	}
	node, err := kad.New(kad.Config{
		UserHash: set.UserHash, TCPPort: set.TCPPort, UDPPort: set.UDPPort, AllowLAN: set.AllowLAN,
		Crypt: func() byte { return ownCryptOptions(e.obfMode()) },
		Logf:  e.Logf, Debug: os.Getenv("KMULE_DEBUG") != "", StateDir: e.dataDir,
		Probe: func(addr string) bool {
			c, err := net.DialTimeout("tcp", addr, 8*time.Second)
			if err != nil {
				return false
			}
			c.Close()
			return true
		},
	})
	if err != nil {
		e.Logf("Kad is off: %v", err)
		return
	}
	e.mu.Lock()
	e.kad = node
	e.mu.Unlock()
	e.Logf("Kad listening on UDP port %d", set.UDPPort)
	go e.kadLoop(node)
}

func (e *Engine) kadNode() *kad.Node {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.kad
}

// KadStatus is the state of Kad for the interface; Running is false when
// Kad is off.
func (e *Engine) KadStatus() kad.Status {
	if n := e.kadNode(); n != nil {
		return n.Status()
	}
	return kad.Status{}
}

func (e *Engine) kadLoop(node *kad.Node) {
	var lastNodes time.Time
	published := map[ed2k.Hash]time.Time{}
	keywords := map[string]time.Time{}
	searched := map[ed2k.Hash]time.Time{}
	searching := make(chan struct{}, kadSearches)
	publishing := make(chan struct{}, 1)
	wasConnected := false
	var pmu sync.Mutex // guards published and keywords, which the publishing goroutine updates
	tick := time.NewTicker(5 * time.Second)
	defer tick.Stop()
	for i := 0; ; i++ {
		select {
		case <-e.stop:
			return
		case <-tick.C:
		}
		if i == 0 { // the user's own nodes are always worth a try at start
			e.mu.Lock()
			addrs := append([]string(nil), e.set.KadNodes...)
			e.mu.Unlock()
			node.Bootstrap(addrs)
		}
		if !node.Connected() {
			if i%12 == 0 { // once a minute
				e.mu.Lock()
				addrs, url := append([]string(nil), e.set.KadNodes...), e.set.NodesURL
				e.mu.Unlock()
				node.Bootstrap(addrs)
				if node.Status().Contacts == 0 && url != "" && time.Since(lastNodes) > 30*time.Minute {
					lastNodes = time.Now()
					if b, err := fetch(url, 2<<20); err != nil {
						e.Logf("cannot fetch the Kad node list from %s: %v", url, err)
					} else {
						e.Logf("Kad: %d nodes loaded from %s", node.AddNodesDat(b), url)
					}
				}
			}
			continue
		}
		if !wasConnected {
			wasConnected = true
			e.Logf("Kad is connected")
		}

		// Sources for the downloads.
		e.mu.Lock()
		downloads := make([]*Download, 0, len(e.downloads))
		for _, d := range e.downloads {
			downloads = append(downloads, d)
		}
		e.mu.Unlock()
		for _, d := range downloads {
			d.mu.Lock()
			idle := d.Paused || d.finished
			every := kadSourceEvery
			if len(d.sources) == 0 {
				every = 5 * time.Minute // nothing to work with: look again sooner
			}
			d.mu.Unlock()
			if idle || time.Since(searched[d.Hash]) < every {
				continue
			}
			select {
			case searching <- struct{}{}:
			default:
				continue
			}
			searched[d.Hash] = time.Now()
			go func(d *Download) {
				defer func() { <-searching }()
				found := 0
				node.FindSources(d.Hash, d.Size, func(s kad.Source) {
					found++
					e.addSource(d, net.JoinHostPort(s.IP, strconv.Itoa(int(s.TCP))), 0, "kad", s.Crypt, s.UserHash)
				})
				if found > 0 {
					e.Logf("Kad knows %d sources for %s", found, d.Name)
				}
			}(d)
		}

		// Publishing: one thing at a time, and only when others can reach us.
		if node.Firewalled() {
			continue
		}
		// Pace it: quickly on a big network, where each publication goes
		// to different nodes, slowly on a small one, so as not to flood it.
		if node.Status().Verified < 50 && i%4 != 0 {
			continue
		}
		select {
		case publishing <- struct{}{}:
		default:
			continue
		}
		e.mu.Lock()
		var file *SharedFile
		byWord := map[string][]kad.KeyFile{}
		for _, f := range e.shared {
			pmu.Lock()
			due := time.Since(published[f.Hash]) > kadPublishEvery
			pmu.Unlock()
			if file == nil && due {
				file = f
			}
			for _, w := range kad.Keywords(f.Name) {
				byWord[w] = append(byWord[w], kad.KeyFile{Hash: f.Hash, Name: f.Name, Size: f.Size, Sources: 1})
			}
		}
		e.mu.Unlock()
		word := ""
		for w := range byWord {
			pmu.Lock()
			due := time.Since(keywords[w]) > kadKeywordEvery
			pmu.Unlock()
			if due {
				word = w
				break
			}
		}
		switch {
		case file != nil:
			pmu.Lock()
			published[file.Hash] = time.Now()
			pmu.Unlock()
			go func() {
				defer func() { <-publishing }()
				if stored := node.PublishSource(file.Hash, file.Size); stored == 0 {
					pmu.Lock()
					published[file.Hash] = time.Now().Add(-kadPublishEvery + 10*time.Minute) // try again sooner
					pmu.Unlock()
				}
			}()
		case word != "":
			pmu.Lock()
			keywords[word] = time.Now()
			pmu.Unlock()
			go func() {
				defer func() { <-publishing }()
				if node.PublishKeyword(word, byWord[word]) == 0 {
					pmu.Lock()
					keywords[word] = time.Now().Add(-kadKeywordEvery + 10*time.Minute) // try again sooner
					pmu.Unlock()
				}
			}()
		default:
			<-publishing
		}
	}
}

// kadSearch adds Kad's answers for a query to the current search.
func (e *Engine) kadSearch(query string, search *Search) {
	node := e.kadNode()
	words := kad.Keywords(query)
	if node == nil || len(words) == 0 || !node.Connected() {
		return
	}
	// Kad finds by one keyword: use the longest, which is the most
	// selective, and keep the results that have the other words too.
	best := words[0]
	for _, w := range words {
		if len(w) > len(best) {
			best = w
		}
	}
	node.SearchKeyword(best, func(f kad.KeyFile) {
		name := strings.ToLower(f.Name)
		for _, w := range words {
			if !strings.Contains(name, w) {
				return
			}
		}
		res := SearchResult{Hash: f.Hash.String(), Name: ed2k.SafeName(f.Name), Size: f.Size, Sources: f.Sources, Type: "kad"}
		res.Link = ed2k.Link{Name: res.Name, Size: res.Size, Hash: f.Hash}.String()
		e.mu.Lock()
		defer e.mu.Unlock()
		if e.search != search {
			return // a newer search replaced this one
		}
		for i := range search.Results {
			if search.Results[i].Hash == res.Hash {
				search.Results[i].Sources = max(search.Results[i].Sources, res.Sources)
				return
			}
		}
		if len(search.Results) < 1000 {
			search.Results = append(search.Results, res)
		}
	})
}

func fetch(url string, limit int64) ([]byte, error) {
	client := http.Client{Timeout: 30 * time.Second}
	resp, err := client.Get(url)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("HTTP status %s", resp.Status)
	}
	return io.ReadAll(io.LimitReader(resp.Body, limit))
}
