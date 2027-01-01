// Package engine is KMule's own eD2K engine: downloads, uploads, shared
// files and the server connection.
package engine

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"kmule/internal/ed2k"
	"kmule/internal/ipfilter"
	"kmule/internal/kad"
	"kmule/internal/vpn"
)

// Version is shown in the UI and sent to peers.
const Version = "0.1.0"

// Share is a folder whose files are offered to the network.
type Share struct {
	Path      string `json:"path"`
	Recursive bool   `json:"recursive"`
}

// Settings are everything the user can change. They are stored in
// engine.json inside the data folder.
type Settings struct {
	Nick          string      `json:"nick"`
	TCPPort       int         `json:"tcp_port"`
	UploadSlots   int         `json:"upload_slots"`    // 0 = as many as the upload limit and the slot speed give
	SlotSpeedKB   int         `json:"slot_speed_kb"`   // speed aimed at per slot when the number is automatic; 0 = 50
	SessionMB     int         `json:"session_mb"`      // data a client gets per turn in a slot; 0 = 10
	ProtectionOff bool        `json:"protection_off"`  // no bans for clients that break the rules
	UploadLimitKB int         `json:"upload_limit_kb"` // 0 = no limit
	TempDir       string      `json:"temp_dir"`
	IncomingDir   string      `json:"incoming_dir"`
	Shares        []Share     `json:"shares"`
	ServerMetURL  string      `json:"server_met_url"`
	ServerLists   []string    `json:"server_lists"` // built-in server lists in use, by id
	Servers       []string    `json:"servers"`      // "host:port", tried in order
	AllowLAN      bool        `json:"allow_lan"`
	Obfuscation   string      `json:"obfuscation"` // "on" (default), "required" or "off"
	UDPPort       int         `json:"udp_port"`    // Kad
	KadDisabled   bool        `json:"kad_disabled"`
	NodesURL      string      `json:"nodes_dat_url"`
	KadNodes      []string    `json:"kad_nodes"` // "host:port" of Kad nodes to start from
	IPFilterOff   bool        `json:"ipfilter_off"`
	IPFilterURL   string      `json:"ipfilter_url"`
	IPFilterLevel int         `json:"ipfilter_level"` // ranges below this level are blocked; eMule uses 127
	IPFilterDays  int         `json:"ipfilter_days"`  // days between updates of the list
	DNSServer     string      `json:"dns_server"`     // resolver for KMule's own lookups; empty = the system's
	UserHash      ed2k.Hash   `json:"user_hash"`
	Arr           ArrSettings `json:"arr"` // the link with Sonarr, Radarr and the like
}

// Engine holds all running state. mu guards the maps and the queue; network
// reads and writes happen outside it.
type Engine struct {
	mu      sync.Mutex
	dataDir string
	set     Settings

	downloads  map[ed2k.Hash]*Download
	shared     map[ed2k.Hash]*SharedFile
	known      map[string]knownFile
	folders    []FolderStatus
	scanning   bool
	rescan     chan struct{}
	orphans    []Orphan         // part files that belong to no download
	trash      []string         // files of removed downloads the system did not let go
	glanceTook time.Duration    // the shares' loop only: how long the last look at the folders took
	shareDirs  map[string]int64 // folders read by the last scan, with their times

	peers                         map[*peer]struct{}
	upQueue                       []*upEntry
	upActive                      map[*peer]*upSession
	upSpeed                       int64
	upBytes                       int64
	upLast                        int64
	extraSlots, underUse, fullUse int // slots added because the others are slow, and the seconds counted toward a change
	limiter                       *limiter
	bg                            sync.WaitGroup // background work that writes in the data folder
	callbacks                     map[uint32]ed2k.Hash
	busyAddrs                     map[string]bool

	srv          *serverConn
	kad          *kad.Node
	buddies      buddyState
	reasks       map[string]*pendingReask // UDP reasks sent, by the address asked
	srvState     ServerState
	identity     *identity // our key pair for secure identification, nil if it could not be made
	credits      creditStore
	sharePrefs   map[ed2k.Hash]*sharePref // priority and PowerShare of shared files
	prefsDirty   bool
	completeSeen map[ed2k.Hash]map[ed2k.Hash]int // complete sources of each shared file, as each asking client reported
	bans         map[string]*banRec              // clients refused upload, by address
	bansDirty    bool
	hashSeen     map[string]*hashSeen // user hashes seen at each address and port
	srvList      []string             // the servers known, as the server loop last saw them
	srvCache     srvCache
	sudp         srvUDP
	srvObf       map[string]uint16 // obfuscation port of each server that told us, 0 for none
	search       *Search           // the search whose answers the server is sending
	searches     []*Search
	srvAsked     []*Search // sent to the server and not answered yet, oldest first

	ipf        *ipfilter.Filter
	ipRanges   []ipfilter.Range
	ipUpdated  time.Time
	ipUpdating bool
	ipError    string

	vpn        *vpn.Store
	netOK      atomic.Bool // false while the VPN is enabled and no tunnel is up
	vpnOn      bool
	vpnDNS     []string
	arr        arrState
	searchSeq  int
	ln         net.Listener
	logLines   []string
	events     eventLog
	started    time.Time
	stop       chan struct{}
	changedSrv chan struct{}
}

// Open loads the settings and state from dataDir, filling in defaults.
func Open(dataDir string) (*Engine, error) {
	e := &Engine{
		dataDir: dataDir, downloads: map[ed2k.Hash]*Download{}, shared: map[ed2k.Hash]*SharedFile{},
		known: map[string]knownFile{}, peers: map[*peer]struct{}{}, upActive: map[*peer]*upSession{},
		callbacks: map[uint32]ed2k.Hash{}, busyAddrs: map[string]bool{}, rescan: make(chan struct{}, 1), stop: make(chan struct{}),
		changedSrv: make(chan struct{}, 1), started: time.Now(), limiter: &limiter{}, ipf: &ipfilter.Filter{},
	}
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return nil, err
	}
	var err error
	if e.vpn, err = vpn.Open(dataDir); err != nil {
		return nil, err
	}
	set := e.vpn.Load()
	e.netOK.Store(!set.Enabled) // with the VPN enabled, wait for the helper's word
	e.set = Settings{
		Nick: "KMule", TCPPort: 4662,
		TempDir: filepath.Join(dataDir, "temp"), IncomingDir: filepath.Join(dataDir, "incoming"),
		ServerMetURL: "https://upd.emule-security.org/server.met",
		UDPPort:      4672, NodesURL: "https://upd.emule-security.org/nodes.dat",
	}
	if b, err := os.ReadFile(e.path("engine.json")); err == nil {
		if err := json.Unmarshal(b, &e.set); err != nil {
			return nil, fmt.Errorf("engine.json: %w", err)
		}
		migrateServerLists(&e.set)
	} else {
		e.set.ServerMetURL, e.set.ServerLists = "", defaultServerLists()
		e.firstStartFromEnv()
	}
	if e.set.UserHash == (ed2k.Hash{}) {
		rand.Read(e.set.UserHash[:])
		e.set.UserHash[5], e.set.UserHash[14] = 14, 111 // marks an eMule-compatible client
	}
	if b, err := os.ReadFile(e.path("known.json")); err == nil {
		json.Unmarshal(b, &e.known)
	}
	e.set.Obfuscation = e.obfModeLocked()
	e.ipfilterDefaultsLocked()
	e.limiter.set(e.set.UploadLimitKB)
	return e, e.saveSettings()
}

// firstStartFromEnv lets a container set the folders before the first
// start. Once engine.json exists, only the web interface changes settings.
func (e *Engine) firstStartFromEnv() {
	if v := os.Getenv("KMULE_TEMP_DIR"); v != "" {
		e.set.TempDir = v
	}
	if v := os.Getenv("KMULE_INCOMING_DIR"); v != "" {
		e.set.IncomingDir = v
	}
	if v := os.Getenv("KMULE_SHARE"); v != "" {
		e.set.Shares = nil
		for _, one := range strings.Split(v, string(os.PathListSeparator)) { // several folders, like PATH
			if one != "" {
				e.set.Shares = append(e.set.Shares, Share{Path: one, Recursive: true})
			}
		}
	}
	if n, err := strconv.Atoi(os.Getenv("KMULE_TCP_PORT")); err == nil && n > 0 && n < 65536 {
		e.set.TCPPort = n
	}
	if n, err := strconv.Atoi(os.Getenv("KMULE_UDP_PORT")); err == nil && n > 0 && n < 65536 {
		e.set.UDPPort = n
	}
}

func (e *Engine) path(name string) string { return filepath.Join(e.dataDir, name) }

func (e *Engine) saveSettings() error {
	b, _ := json.MarshalIndent(e.set, "", "  ")
	return writeFileAtomic(e.path("engine.json"), b, 0o600)
}

func writeFileAtomic(path string, b []byte, mode os.FileMode) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, mode); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// Logf records a line for the UI log and prints it.
func (e *Engine) Logf(format string, args ...any) {
	line := time.Now().Format("2006-01-02 15:04:05 ") + fmt.Sprintf(format, args...)
	fmt.Println(line)
	e.mu.Lock()
	e.logLines = append(e.logLines, line)
	if len(e.logLines) > 500 {
		e.logLines = e.logLines[len(e.logLines)-500:]
	}
	e.mu.Unlock()
}

// Log returns the most recent log lines.
func (e *Engine) Log() []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]string(nil), e.logLines...)
}

// Start opens the listening port and starts the background work.
func (e *Engine) Start() error {
	// The port comes first: a second KMule on the same folder stops here,
	// before it touches the files of the one that is running.
	ln, err := net.Listen("tcp", fmt.Sprintf(":%d", e.set.TCPPort))
	if err != nil {
		return fmt.Errorf("cannot listen on TCP port %d: %w", e.set.TCPPort, err)
	}
	for _, dir := range []string{e.set.TempDir, e.set.IncomingDir} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			e.Logf("cannot create %s: %v", dir, err)
		}
	}
	e.cleanTemp()
	e.loadDownloads()
	e.credits.load(e.path("credits.json"))
	e.loadSharePrefs()
	e.loadBans()
	e.loadArr()
	if id, err := loadIdentity(e.path("identity.json")); err != nil {
		e.Logf("secure identification is off: %v", err)
	} else {
		e.identity = id
	}
	e.ln = ln
	e.Logf("KMule %s listening for peers on TCP port %d", Version, e.set.TCPPort)
	go e.vpnLoop()
	go e.acceptLoop()
	e.startServerUDP()
	e.bg.Add(1)
	go func() { defer e.bg.Done(); e.shareLoop() }()
	go e.serverLoop()
	go e.srvSourceLoop()
	go e.tickLoop()
	go e.arrDiscardLoop()
	go e.ipfilterLoop()
	go e.creditsLoop()
	e.startKad()
	return nil
}

// Stop closes everything and saves the state.
func (e *Engine) Stop() {
	close(e.stop)
	if e.ln != nil {
		e.ln.Close()
	}
	if n := e.kadNode(); n != nil {
		n.Stop()
	}
	e.mu.Lock()
	for p := range e.peers {
		p.c.Close()
	}
	for _, d := range e.downloads {
		// The blocks written down here must be on disk, and nothing may
		// stay open: the desktop client can start another KMule in this
		// same process.
		d.file.Close()
		d.mu.Lock()
		d.save()
		d.mu.Unlock()
		d.close()
	}
	e.mu.Unlock()
	// The scan of the shared folders writes its results: it must be over
	// before the data folder is anyone else's. A file being hashed is given
	// up at its next read.
	e.bg.Wait()
	e.credits.save(e.path("credits.json"))
	e.saveSharePrefs()
	e.saveBans()
}

func (e *Engine) acceptLoop() {
	for {
		c, err := e.ln.Accept()
		if err != nil {
			return
		}
		e.mu.Lock()
		tooMany := len(e.peers) >= maxPeers
		e.mu.Unlock()
		if tooMany || !e.online() || e.blocked(c.RemoteAddr().String()) {
			c.Close()
			continue
		}
		go func() {
			e.mu.Lock()
			own, mode := e.set.UserHash, e.obfModeLocked()
			e.mu.Unlock()
			oc, obf, err := acceptObfuscated(c, own, mode)
			if err != nil {
				c.Close()
				return
			}
			p := e.newPeer(oc, false)
			p.obfuscated = obf
			p.run()
		}()
	}
}

func (e *Engine) loadDownloads() {
	matches, _ := filepath.Glob(filepath.Join(e.set.TempDir, "*.part.json"))
	for _, m := range matches {
		b, err := os.ReadFile(m)
		if err != nil {
			continue
		}
		d := &Download{}
		// The name must be the one the file's hash gives: otherwise this is
		// not ours, or not any more, and another file would be opened.
		if json.Unmarshal(b, d) != nil || d.Size <= 0 || filepath.Base(m) != d.Hash.String()+".part.json" {
			part := strings.TrimSuffix(m, ".json")
			if fi, err := os.Lstat(part); err == nil && partName.MatchString(filepath.Base(part)) {
				e.addOrphan(Orphan{Name: filepath.Base(part), Size: diskUse(part, fi), Damaged: true})
			} else {
				e.Logf("skipping unreadable download state %s", m)
			}
			continue
		}
		e.trustPart(d)
		if err := openDownload(e.set.TempDir, d); err != nil {
			e.Logf("cannot reopen %s: %v", d.Name, err)
			continue
		}
		e.downloads[d.Hash] = d
		go e.recheck(d)
	}
	if n := len(e.downloads); n > 0 {
		e.Logf("resumed %d downloads", n)
	}
}

// AddLink starts a download from an ed2k link.
func (e *Engine) AddLink(s string) error {
	l, err := ed2k.ParseLink(s)
	if err != nil {
		return err
	}
	return e.addDownload(l)
}

func (e *Engine) addDownload(l ed2k.Link) error {
	e.mu.Lock()
	if _, ok := e.shared[l.Hash]; ok {
		e.mu.Unlock()
		return errors.New("you already have this file")
	}
	d, exists := e.downloads[l.Hash]
	if !exists {
		d = &Download{Hash: l.Hash, Name: l.Name, Size: l.Size, Added: time.Now(), AICH: l.AICH, AICHTrusted: l.AICH != nil}
		err := e.takeOrphanLocked(d)
		if err == nil {
			err = openDownload(e.set.TempDir, d)
		}
		if err != nil {
			e.mu.Unlock()
			return fmt.Errorf("cannot create the part file in %s: %w", e.set.TempDir, err)
		}
		e.downloads[l.Hash] = d
	}
	e.mu.Unlock()
	if exists && l.AICH != nil { // a link is believed over what sources say
		d.mu.Lock()
		d.AICH, d.AICHTrusted = l.AICH, true
		d.save()
		d.mu.Unlock()
	}
	for _, src := range l.Sources {
		e.addSource(d, src, 0, "link", 0, ed2k.Hash{})
	}
	if !exists {
		go e.recheck(d)
		e.Logf("download added: %s (%d bytes)", l.Name, l.Size) // srvSourceLoop asks the server
	}
	return nil
}

// SetPaused pauses or resumes a download.
func (e *Engine) SetPaused(h ed2k.Hash, paused bool) error {
	e.mu.Lock()
	d := e.downloads[h]
	e.mu.Unlock()
	if d == nil {
		return errors.New("no such download")
	}
	d.mu.Lock()
	d.Paused = paused
	d.save()
	d.mu.Unlock()
	if paused {
		e.dropPeersOf(d)
	}
	return nil
}

// Remove cancels a download and deletes its data.
func (e *Engine) Remove(h ed2k.Hash) error {
	e.mu.Lock()
	d := e.downloads[h]
	delete(e.downloads, h)
	e.mu.Unlock()
	if d == nil {
		return errors.New("no such download")
	}
	d.mu.Lock()
	d.finished = true
	d.mu.Unlock()
	e.dropPeersOf(d)
	d.close()
	e.discard(d.metaPath)
	e.Logf("download removed: %s", d.Name)
	return nil
}

func (e *Engine) dropPeersOf(d *Download) {
	e.mu.Lock()
	defer e.mu.Unlock()
	for p := range e.peers {
		if p.dl == d {
			p.c.Close()
		}
	}
}

// completeDownload moves a fully verified file to the incoming folder and
// starts sharing it.
func (e *Engine) completeDownload(d *Download) {
	d.mu.Lock()
	if d.finished {
		d.mu.Unlock()
		return
	}
	d.finished = true
	d.mu.Unlock()
	e.dropPeersOf(d)
	src := strings.TrimSuffix(d.metaPath, ".json")
	dir := e.set.IncomingDir
	d.mu.Lock()
	forArr, ownDir := d.Arr, false
	d.mu.Unlock()
	if forArr { // files asked by Sonarr and the like go to their category's folder
		e.mu.Lock()
		dir = e.arrDirLocked(d.Category)
		e.mu.Unlock()
		if ownDir = arrOwnDir(d.Name); ownDir {
			dir = uniquePath(filepath.Join(dir, arrBase(d.Name))) // its own: it may be deleted as a whole later
		}
		if err := os.MkdirAll(dir, 0o755); err != nil {
			e.Logf("cannot create %s: %v", dir, err)
		}
	}
	dst := uniquePath(filepath.Join(dir, d.Name))
	d.close()
	if err := moveFile(src, dst); err != nil {
		e.Logf("download complete, but %s could not be moved to %s: %v", d.Name, dir, err)
		return
	}
	e.mu.Lock()
	delete(e.downloads, d.Hash)
	e.shared[d.Hash] = &SharedFile{Hash: d.Hash, Name: filepath.Base(dst), Path: dst, Size: d.Size, Hashset: d.Hashset}
	if st, err := os.Stat(dst); err == nil {
		e.known[dst] = knownFile{Size: d.Size, ModTime: st.ModTime().UnixNano(), Hash: d.Hash, Hashset: d.Hashset}
	}
	e.mu.Unlock()
	if forArr {
		e.arrCompleted(d, dst, ownDir)
	}
	e.discard(d.metaPath)
	e.Logf("download complete: %s", dst)
	e.events.add(Event{Kind: "completed", Hash: d.Hash.String(), Name: filepath.Base(dst), Size: d.Size})
	e.offerFiles()
	select {
	case e.rescan <- struct{}{}: // the new file gets its AICH tree
	default:
	}
}

func uniquePath(path string) string {
	if _, err := os.Stat(path); err != nil {
		return path
	}
	ext := filepath.Ext(path)
	base := strings.TrimSuffix(path, ext)
	for i := 1; ; i++ {
		p := fmt.Sprintf("%s (%d)%s", base, i, ext)
		if _, err := os.Stat(p); err != nil {
			return p
		}
	}
}

// moveFile renames, or copies when the folders are on different file
// systems: then the original stays, for the caller to delete.
func moveFile(src, dst string) error {
	if err := os.Rename(src, dst); err == nil {
		return nil
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	out, err := os.OpenFile(dst+".kmule-tmp", os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o644)
	if err != nil {
		in.Close()
		return err
	}
	_, err = out.ReadFrom(in)
	in.Close() // Windows does not remove a file that is still open
	if err != nil {
		out.Close()
		os.Remove(dst + ".kmule-tmp")
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	if err := os.Rename(dst+".kmule-tmp", dst); err != nil {
		return err
	}
	return nil
}

// tickLoop computes speeds once a second and starts source connections.
func (e *Engine) tickLoop() {
	t := time.NewTicker(time.Second)
	defer t.Stop()
	n := 0
	for {
		select {
		case <-e.stop:
			return
		case <-t.C:
		}
		n++
		e.mu.Lock()
		e.upSpeed = (e.upSpeed + (e.upBytes - e.upLast)) / 2
		e.upLast = e.upBytes
		moreSlots := e.slotTickLocked()
		for _, s := range e.upActive {
			s.speed = (s.speed + (s.sent - s.last)) / 2
			s.last = s.sent
		}
		list := make([]*Download, 0, len(e.downloads))
		for _, d := range e.downloads {
			list = append(list, d)
		}
		e.mu.Unlock()
		// Higher priorities first: they get the free connections, and a
		// peer that has several of our files serves them first.
		sort.SliceStable(list, func(i, j int) bool {
			if a, b := prioRank(list[i].Priority), prioRank(list[j].Priority); a != b {
				return a > b
			}
			return list[i].Added.Before(list[j].Added)
		})
		for _, d := range list {
			d.mu.Lock()
			d.speed = (d.speed + (d.received - d.lastRecv)) / 2
			d.lastRecv = d.received
			if len(d.sources) > 0 || d.speed > 0 || d.lastAlive.IsZero() {
				d.lastAlive = time.Now()
			}
			for _, s := range d.sources {
				s.speed = (s.speed + (s.recv - s.lastRecv)) / 2
				s.lastRecv = s.recv
			}
			d.mu.Unlock()
			e.connectSources(d)
		}
		if n%15 == 0 {
			e.mu.Lock()
			e.emptyTrashLocked()
			e.mu.Unlock()
		}
		if n%10 == 0 {
			e.purgeQueue()
		}
		if n%10 == 0 || moreSlots {
			e.fillSlots()
		}
	}
}

// --- snapshots for the interface ---

// DownloadInfo is what the interface shows for one download.
type DownloadInfo struct {
	Hash         string         `json:"hash"`
	Name         string         `json:"name"`
	Size         int64          `json:"size"`
	Done         int64          `json:"done"`
	Speed        int64          `json:"speed"`
	Paused       bool           `json:"paused"`
	Sources      int            `json:"sources"`
	Transferring int            `json:"transferring"`
	Queued       int            `json:"queued"`
	BestRank     int            `json:"best_rank"`
	Reason       string         `json:"reason"`
	States       map[string]int `json:"states"`
	Link         string         `json:"link"`
	Priority     string         `json:"priority"`
	Category     string         `json:"category"`
	Map          string         `json:"map"`
	Verified     int64          `json:"verified"`
	Added        int64          `json:"added"`
	Arr          bool           `json:"arr,omitempty"` // asked by Sonarr, Radarr or the like
}

// Downloads lists all downloads with the reason each one is in its state.
func (e *Engine) Downloads() []DownloadInfo {
	e.mu.Lock()
	list := make([]*Download, 0, len(e.downloads))
	for _, d := range e.downloads {
		list = append(list, d)
	}
	online := e.srvState.Connected
	node := e.kad
	e.mu.Unlock()
	kadUp := node != nil && node.Connected()
	sort.Slice(list, func(i, j int) bool { return list[i].Added.Before(list[j].Added) })
	out := make([]DownloadInfo, 0, len(list))
	for _, d := range list {
		d.mu.Lock()
		info := DownloadInfo{Hash: d.Hash.String(), Name: d.Name, Size: d.Size, Done: d.progress(), Speed: d.speed,
			Paused: d.Paused, Sources: len(d.sources), States: map[string]int{},
			Link:     ed2k.Link{Name: d.Name, Size: d.Size, Hash: d.Hash, AICH: d.trustedAICH()}.String(),
			Priority: d.Priority, Category: d.Category, Map: d.partMapLocked(), Verified: d.completed(), Added: d.Added.Unix(), Arr: d.Arr}
		if info.Priority == "" {
			info.Priority = "normal"
		}
		for _, s := range d.sources {
			info.States[s.state]++
			switch s.state {
			case srcTransferring:
				info.Transferring++
			case srcQueued:
				info.Queued++
				if s.rank > 0 && (info.BestRank == 0 || s.rank < info.BestRank) {
					info.BestRank = s.rank
				}
			}
		}
		info.Reason = reason(info, online || kadUp)
		d.mu.Unlock()
		out = append(out, info)
	}
	return out
}

// reason names, in one code, why a download is or is not receiving data.
func reason(i DownloadInfo, online bool) string {
	s := i.States
	switch {
	case i.Paused:
		return "paused"
	case i.Transferring > 0:
		return "transferring"
	case i.Sources == 0 && !online:
		return "offline"
	case i.Sources == 0:
		return "no_sources"
	case i.Queued > 0:
		return "queued"
	case s[srcConnecting]+s[srcAsking]+s[srcNew]+s[srcOtherFile] > 0:
		return "connecting"
	case s[srcQueueFull] > 0:
		return "queue_full"
	case s[srcNoParts] > 0 && s[srcFailed] == 0:
		return "no_needed_parts"
	case s[srcLowID] > 0 && s[srcFailed] == 0:
		return "low_id_sources"
	default:
		return "unreachable"
	}
}

// Overview is the status summary.
type Overview struct {
	Version       string         `json:"version"`
	Server        ServerState    `json:"server"`
	Kad           kad.Status     `json:"kad"`
	TCPPort       int            `json:"tcp_port"`
	DownloadSpeed int64          `json:"download_speed"`
	UploadSpeed   int64          `json:"upload_speed"`
	Uploaded      int64          `json:"uploaded"`
	Downloads     int            `json:"downloads"`
	SharedFiles   int            `json:"shared_files"`
	Peers         int            `json:"peers"`
	UploadSlots   int            `json:"upload_slots"`
	UploadActive  int            `json:"upload_active"`
	UploadQueue   int            `json:"upload_queue"`
	Scanning      bool           `json:"scanning"`
	TempFree      int64          `json:"temp_free"`
	IncomingFree  int64          `json:"incoming_free"`
	TempOK        bool           `json:"temp_ok"`
	IncomingOK    bool           `json:"incoming_ok"`
	IPFilter      IPFilterStatus `json:"ipfilter"`
	VPN           VPNBrief       `json:"vpn"`
	Orphans       []Orphan       `json:"orphans"` // part files no download uses
}

// Overview returns the status summary.
func (e *Engine) Overview() Overview {
	e.mu.Lock()
	o := Overview{Version: Version, Server: e.srvState, TCPPort: e.set.TCPPort, UploadSpeed: e.upSpeed,
		Uploaded: e.upBytes, Downloads: len(e.downloads), SharedFiles: len(e.shared), Peers: len(e.peers),
		UploadSlots: e.slotsLocked(), UploadActive: len(e.upActive), UploadQueue: len(e.upQueue), Scanning: e.scanning}
	for _, d := range e.downloads {
		d.mu.Lock()
		o.DownloadSpeed += d.speed
		d.mu.Unlock()
	}
	o.Orphans = append([]Orphan{}, e.orphans...)
	temp, incoming := e.set.TempDir, e.set.IncomingDir
	e.mu.Unlock()
	o.Kad = e.KadStatus()
	o.TempFree, o.TempOK = freeSpace(temp), writable(temp)
	o.IncomingFree, o.IncomingOK = freeSpace(incoming), writable(incoming)
	o.IPFilter = e.IPFilter()
	o.VPN = e.vpnBrief()
	return o
}

func writable(dir string) bool {
	f, err := os.CreateTemp(dir, ".kmule-write-test-*")
	if err != nil {
		return false
	}
	f.Close()
	os.Remove(f.Name())
	return true
}

// GetSettings returns a copy of the settings.
func (e *Engine) GetSettings() Settings {
	e.mu.Lock()
	defer e.mu.Unlock()
	s := e.set
	s.Shares = append([]Share{}, s.Shares...) // never null for the page
	s.Servers = append([]string(nil), s.Servers...)
	s.ServerLists = append([]string{}, s.ServerLists...)
	cats := map[string]string{}
	for k, v := range s.Arr.Categories {
		cats[k] = v
	}
	s.Arr.Categories = cats
	s.Arr.Apps = arrHideKeys(s.Arr.Apps)
	return s
}

// UpdateSettings applies changes. A changed port or folder takes effect at
// the next start; the caller tells the user.
func (e *Engine) UpdateSettings(change func(*Settings)) error {
	e.mu.Lock()
	old := e.set
	change(&e.set)
	e.set.UserHash = old.UserHash
	if e.set.UDPPort == 0 {
		e.set.UDPPort = old.UDPPort
	}
	if e.set.ServerLists == nil { // a client that does not know the setting leaves it alone
		e.set.ServerLists = old.ServerLists
	}
	e.set.ServerLists = slices.DeleteFunc(slices.Clone(e.set.ServerLists), func(id string) bool {
		return !slices.ContainsFunc(ServerListSources, func(s ServerListSource) bool { return s.ID == id })
	})
	if err := e.arrSettingsLocked(old.Arr); err != nil {
		e.set = old
		e.mu.Unlock()
		return err
	}
	e.set.DNSServer = strings.TrimSpace(e.set.DNSServer)
	if e.set.DNSServer != "" && net.ParseIP(e.set.DNSServer) == nil {
		e.set = old
		e.mu.Unlock()
		return errors.New("the DNS server must be an IP address, or empty for the system's")
	}
	if e.set.TCPPort < 1 || e.set.TCPPort > 65535 || e.set.UDPPort < 1 || e.set.UDPPort > 65535 || e.set.UploadSlots < 0 || e.set.UploadSlots > maxSlots || e.set.UploadLimitKB < 0 ||
		e.set.SlotSpeedKB < 0 || e.set.SlotSpeedKB > 100000 || e.set.SessionMB < 0 || e.set.SessionMB > 4096 {
		e.set = old
		e.mu.Unlock()
		return errors.New("port must be 1-65535, upload slots 1-100, upload limit 0 or more")
	}
	e.set.Obfuscation = e.obfModeLocked()
	e.ipfilterDefaultsLocked()
	e.limiter.set(e.set.UploadLimitKB)
	err := e.saveSettings()
	e.mu.Unlock()
	e.applyIPFilter()
	select {
	case e.rescan <- struct{}{}:
	default:
	}
	return err
}

// ipfilterDefaultsLocked fills in the IP filter settings that are not set.
func (e *Engine) ipfilterDefaultsLocked() {
	if e.set.IPFilterURL == "" {
		e.set.IPFilterURL = defaultIPFilterURL
	}
	if e.set.IPFilterLevel < 1 || e.set.IPFilterLevel > 255 {
		e.set.IPFilterLevel = 127
	}
	if e.set.IPFilterDays < 1 || e.set.IPFilterDays > 365 {
		e.set.IPFilterDays = 7
	}
}
