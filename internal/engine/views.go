package engine

import (
	"errors"
	"net"
	"sort"
	"strconv"
	"strings"
	"time"

	"kmule/internal/ed2k"
)

func prioRank(p string) int {
	switch p {
	case "high":
		return 2
	case "low":
		return 0
	}
	return 1
}

// softwareName turns the compatible-client number and version of a hello
// into a readable name.
func softwareName(v uint32) string {
	names := map[uint32]string{0: "eMule", 1: "cDonkey", 2: "xMule", 3: "aMule", 4: "Shareaza", 5: "eMule Plus",
		6: "HydraNode", 10: "MLDonkey", 20: "lphant", 40: "Shareaza", 0x4B: "KMule"}
	name, ok := names[v>>24]
	if !ok {
		name = "client " + strconv.Itoa(int(v>>24))
	}
	major, minor, update := v>>17&0x7F, v>>10&0x7F, v>>7&0x07
	if v>>24 == 0 { // eMule writes 0.50a
		return name + " " + strconv.Itoa(int(major)) + "." + strconv.Itoa(int(minor)) + string(rune('a'+update))
	}
	return name + " " + strconv.Itoa(int(major)) + "." + strconv.Itoa(int(minor)) + "." + strconv.Itoa(int(update))
}

// SetPriority sets a download's priority: low, normal or high.
func (e *Engine) SetPriority(h ed2k.Hash, prio string) error {
	if prio != "low" && prio != "normal" && prio != "high" {
		return errors.New("priority must be low, normal or high")
	}
	return e.changeDownload(h, func(d *Download) { d.Priority = prio })
}

// SetCategory files a download under a category; an empty name removes it.
func (e *Engine) SetCategory(h ed2k.Hash, cat string) error {
	cat = strings.TrimSpace(ed2k.SafeName(cat))
	if len(cat) > 40 {
		return errors.New("category name too long")
	}
	return e.changeDownload(h, func(d *Download) { d.Category = cat })
}

func (e *Engine) changeDownload(h ed2k.Hash, change func(*Download)) error {
	e.mu.Lock()
	d := e.downloads[h]
	e.mu.Unlock()
	if d == nil {
		return errors.New("no such download")
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	change(d)
	return d.save()
}

// SourceInfo is one source of a download, as the interface shows it.
type SourceInfo struct {
	Address    string `json:"address"`
	Name       string `json:"name"`
	Software   string `json:"software"`
	Origin     string `json:"origin"`
	State      string `json:"state"`
	Rank       int    `json:"rank"`
	LowID      bool   `json:"low_id"`
	Obfuscated bool   `json:"obfuscated"`
	Parts      int    `json:"parts"` // parts the source has, -1 when not known yet
	Needed     int    `json:"needed"`
	Speed      int64  `json:"speed"`
	Received   int64  `json:"received"`
	Fails      int    `json:"fails"`
	NextTry    int64  `json:"next_try"` // seconds until the next attempt, 0 when connected or due
}

// DownloadDetail is the expanded view of one download.
type DownloadDetail struct {
	DownloadInfo
	Parts     int          `json:"parts"`
	PartsDone int          `json:"parts_done"`
	Corrupt   int          `json:"corrupt"`
	AICH      string       `json:"aich"`       // "", "untrusted" or "trusted"
	Saved     int64        `json:"aich_saved"` // bytes kept by repairing parts instead of downloading them again
	Added     time.Time    `json:"added"`
	Sources   []SourceInfo `json:"source_list"`
}

// partMapLocked draws the file as at most 200 segments: 'd' done, 'p' being
// received, '0' no known source has it, '1' one source, '2' a few, '3' many.
func (d *Download) partMapLocked() string {
	n := len(d.Done)
	if n == 0 {
		return ""
	}
	done := 0
	for _, ok := range d.Done {
		if ok {
			done++
		}
	}
	key := [3]int{d.availVer + len(d.sources)<<20, done, len(d.blocks)}
	if d.mapText != "" && d.mapKey == key {
		return d.mapText
	}
	avail := make([]int, n)
	for _, s := range d.sources {
		if s.full {
			for i := range avail {
				avail[i]++
			}
		}
		for i, has := range s.parts {
			if has && i < n {
				avail[i]++
			}
		}
	}
	code := func(i int) byte {
		switch {
		case d.Done[i]:
			return 'd'
		case d.blocks[i] != nil:
			return 'p'
		case avail[i] == 0:
			return '0'
		case avail[i] == 1:
			return '1'
		case avail[i] < 5:
			return '2'
		}
		return '3'
	}
	segs := min(n, 200)
	out := make([]byte, segs)
	order := "0123pd" // a segment covering several parts shows the least complete one
	for sIdx := range out {
		lo, hi := sIdx*n/segs, (sIdx+1)*n/segs
		best := 5
		for i := lo; i < hi; i++ {
			best = min(best, strings.IndexByte(order, code(i)))
		}
		out[sIdx] = order[best]
	}
	d.mapKey, d.mapText = key, string(out)
	return d.mapText
}

// DownloadDetail returns one download with its sources.
func (e *Engine) DownloadDetail(h ed2k.Hash) (*DownloadDetail, error) {
	var base *DownloadInfo
	for _, info := range e.Downloads() {
		if info.Hash == h.String() {
			base = &info
			break
		}
	}
	e.mu.Lock()
	d := e.downloads[h]
	e.mu.Unlock()
	if d == nil || base == nil {
		return nil, errors.New("no such download")
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	out := &DownloadDetail{DownloadInfo: *base, Parts: len(d.Done), Corrupt: d.corrupt, Added: d.Added, Sources: []SourceInfo{}}
	out.Saved = d.Saved
	if d.AICHTrusted {
		out.AICH = "trusted"
	} else if d.AICH != nil {
		out.AICH = "untrusted"
	}
	for _, ok := range d.Done {
		if ok {
			out.PartsDone++
		}
	}
	now := time.Now()
	for _, s := range d.sources {
		si := SourceInfo{Address: s.addr, Name: s.name, Software: s.software, Origin: s.origin, State: s.state, Rank: s.rank,
			LowID: s.lowID != 0 || s.buddy != nil, Obfuscated: s.obf, Parts: -1, Speed: s.speed, Received: s.recv, Fails: s.fails}
		if s.buddy != nil {
			si.Address = "Kad, via " + s.buddy.ip
		}
		if s.lowID != 0 {
			si.Address = "Low ID " + strconv.FormatUint(uint64(s.lowID), 10)
		}
		if s.full {
			si.Parts = len(d.Done)
		} else if s.parts != nil {
			si.Parts = 0
			for _, has := range s.parts {
				if has {
					si.Parts++
				}
			}
		}
		for i, done := range d.Done {
			if !done && (s.full || (i < len(s.parts) && s.parts[i])) {
				si.Needed++
			}
		}
		if !s.busy && s.nextTry.After(now) {
			si.NextTry = int64(s.nextTry.Sub(now).Seconds())
		}
		out.Sources = append(out.Sources, si)
	}
	rank := map[string]int{srcTransferring: 0, srcQueued: 1, srcAsking: 2, srcConnecting: 3, srcNew: 4}
	sort.Slice(out.Sources, func(i, j int) bool {
		a, b := out.Sources[i], out.Sources[j]
		ra, oka := rank[a.State]
		rb, okb := rank[b.State]
		if !oka {
			ra = 9
		}
		if !okb {
			rb = 9
		}
		if ra != rb {
			return ra < rb
		}
		if a.State == srcQueued && a.Rank != b.Rank {
			return a.Rank < b.Rank
		}
		return a.Address < b.Address
	})
	return out, nil
}

// UploadInfo is a client we are sending to, or one waiting in our queue.
type UploadInfo struct {
	Address  string  `json:"address"`
	Name     string  `json:"name"`
	Software string  `json:"software"`
	File     string  `json:"file"`
	Sent     int64   `json:"sent"`
	Speed    int64   `json:"speed"`
	Seconds  int64   `json:"seconds"` // in the slot, or waiting
	Rank     int     `json:"rank"`
	Online   bool    `json:"online"` // the connection is open
	Credit   float64 `json:"credit"` // what its credits multiply its waiting time by, 1 to 10
	Ident    string  `json:"ident"`  // "", pending, ok, failed, bad_key
}

// ClientInfo is one open connection.
type ClientInfo struct {
	Address    string `json:"address"`
	Name       string `json:"name"`
	Software   string `json:"software"`
	Incoming   bool   `json:"incoming"`
	Obfuscated bool   `json:"obfuscated"`
	Download   string `json:"download"` // file we take from it
	DownState  string `json:"down_state"`
	Upload     string `json:"upload"` // file it takes from us
	Seconds    int64  `json:"seconds"`
	Ident      string `json:"ident"`
}

// Transfers is the upload side of the transfers page.
type Transfers struct {
	Uploads []UploadInfo `json:"uploads"`
	Queue   []UploadInfo `json:"queue"`
	Clients []ClientInfo `json:"clients"`
	Slots   int          `json:"slots"`
	Banned  []BanInfo    `json:"banned"`
}

func (e *Engine) fileNameLocked(h ed2k.Hash) string {
	if f := e.shared[h]; f != nil {
		return f.Name
	}
	if d := e.downloads[h]; d != nil {
		return d.Name
	}
	return h.String()
}

// Transfers lists upload slots, the upload queue and all open connections.
func (e *Engine) Transfers() Transfers {
	type srcRef struct {
		i int
		d *Download
		s *source
	}
	var pending []srcRef
	e.mu.Lock()
	now := time.Now()
	out := Transfers{Uploads: []UploadInfo{}, Queue: []UploadInfo{}, Clients: []ClientInfo{}, Slots: e.slotsLocked()}
	for p, s := range e.upActive {
		out.Uploads = append(out.Uploads, UploadInfo{Address: net.JoinHostPort(p.ip, strconv.Itoa(p.port)), Name: p.name, Software: p.software,
			File: e.fileNameLocked(p.upHash), Sent: s.sent, Speed: s.speed, Seconds: int64(now.Sub(s.start).Seconds()), Online: true,
			Credit: e.credits.ratio(p.userHash, p.creditsCount()), Ident: identNames[p.ident.Load()]})
	}
	sort.Slice(out.Uploads, func(i, j int) bool { return out.Uploads[i].Seconds > out.Uploads[j].Seconds })
	for i, q := range e.sortedQueueLocked() {
		if i >= 500 {
			break
		}
		out.Queue = append(out.Queue, UploadInfo{Address: net.JoinHostPort(q.ip, strconv.Itoa(q.port)), Name: q.name, Software: q.software,
			File: e.fileNameLocked(q.file), Seconds: int64(now.Sub(q.since).Seconds()), Rank: i + 1, Online: q.p != nil,
			Credit: e.credits.ratio(q.userHash, q.credits)})
	}
	for p := range e.peers {
		if !p.gotHello {
			continue
		}
		c := ClientInfo{Address: net.JoinHostPort(p.ip, strconv.Itoa(p.port)), Name: p.name, Software: p.software, Incoming: !p.outgoing,
			Obfuscated: p.obfuscated, Seconds: int64(now.Sub(p.since).Seconds()), Ident: identNames[p.ident.Load()]}
		if d, s := p.dl, p.src; d != nil && s != nil {
			c.Download = d.Name
			pending = append(pending, srcRef{len(out.Clients), d, s})
		}
		if _, up := e.upActive[p]; up {
			c.Upload = e.fileNameLocked(p.upHash)
		}
		out.Clients = append(out.Clients, c)
	}
	e.mu.Unlock()
	for _, r := range pending { // source states are guarded by their download
		r.d.mu.Lock()
		out.Clients[r.i].DownState = r.s.state
		r.d.mu.Unlock()
	}
	sort.Slice(out.Clients, func(i, j int) bool { return out.Clients[i].Address < out.Clients[j].Address })
	out.Banned = e.Banned()
	return out
}
