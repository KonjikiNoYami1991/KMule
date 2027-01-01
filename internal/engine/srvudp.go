package engine

import (
	"crypto/rand"
	"encoding/binary"
	"net"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"kmule/internal/ed2k"
)

// Servers also answer over UDP, on their TCP port plus four, without a
// login. That lets a client ask every server it knows, not only the one it
// is connected to, for the sources of its downloads and for search
// results: the "global" requests of eMule.

const (
	opGlobSearchReq3  = 0x90 // tag set, then the search tree; for servers that know large files
	opGlobSearchReq2  = 0x92
	opGlobGetSources2 = 0x94 // hash and size per file
	opGlobServStatReq = 0x96
	opGlobServStatRes = 0x97
	opGlobSearchReq   = 0x98
	opGlobSearchRes   = 0x99
	opGlobGetSources  = 0x9A // hash per file
	opGlobFoundSrc    = 0x9B

	srvUDPGetSources  = 0x01 // several files per source request
	srvUDPGetFiles    = 0x02 // the newer search request
	srvUDPGetSources2 = 0x20 // source requests with the file size
	srvUDPLargeFiles  = 0x100

	srvStatEvery      = 2 * time.Hour
	srvSourcesEvery   = 20 * time.Minute // between rounds of source requests
	srvRoundGap       = 5 * time.Minute  // at least this long between rounds, also when downloads are new or still unasked
	srvSearchPace     = 750 * time.Millisecond
	srvSearchEnough   = 300 // results after which a global search stops asking
	srvUDPMaxData     = 510 // bytes of file entries in one source request
	srvWantSources    = 100 // downloads with fewer sources than this ask the other servers
	srvAnswerWindow   = 45 * time.Second
	srvSilentAfter    = 3 // unanswered status requests after which a server gets no source requests
	srvSourcesPerFile = 255
)

// udpServer is what we know of a server from its UDP answers.
type udpServer struct {
	addr       string // ip:port of the TCP side, as in the server list
	udp        *net.UDPAddr
	flags      uint32
	challenge  uint32
	statAsked  time.Time
	unanswered int
	asked      time.Time // when we last sent it a request that it may answer
}

type srvUDP struct {
	mu      sync.Mutex
	conn    *net.UDPConn
	servers map[string]*udpServer // by UDP address
	search  *Search               // the global search in progress
	users   int                   // searches of the user's going round or waiting to
	found   int                   // sources learned in the current round
}

// startServerUDP opens the socket and starts the loops. Failing is not
// fatal: the connected server keeps working.
func (e *Engine) startServerUDP() {
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{})
	if err != nil {
		e.Logf("no UDP requests to servers: %v", err)
		return
	}
	e.sudp.conn = conn
	e.sudp.servers = map[string]*udpServer{}
	go e.srvUDPRead()
	go e.srvUDPLoop()
	go func() {
		<-e.stop
		conn.Close()
	}()
}

// srvUDPServers brings the table in line with the server list and returns
// the servers in a stable order.
func (e *Engine) srvUDPServers() []*udpServer {
	e.mu.Lock()
	list := append([]string(nil), e.srvList...)
	e.mu.Unlock()
	u := &e.sudp
	u.mu.Lock()
	defer u.mu.Unlock()
	keep := map[string]bool{}
	for _, addr := range list {
		host, port, err := net.SplitHostPort(addr)
		ip := net.ParseIP(host).To4()
		tcp, _ := strconv.Atoi(port)
		if err != nil || ip == nil || tcp == 0 || tcp+4 > 65535 || e.ipf.Blocked(ip) {
			continue
		}
		udp := &net.UDPAddr{IP: ip, Port: tcp + 4}
		keep[udp.String()] = true
		if u.servers[udp.String()] == nil {
			u.servers[udp.String()] = &udpServer{addr: addr, udp: udp}
		}
	}
	out := make([]*udpServer, 0, len(u.servers))
	for k, s := range u.servers {
		if !keep[k] {
			delete(u.servers, k)
			continue
		}
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].addr < out[j].addr })
	return out
}

func (e *Engine) srvUDPSend(s *udpServer, opcode byte, data []byte) {
	if e.sudp.conn == nil || !e.online() {
		return
	}
	e.sudp.mu.Lock()
	s.asked = time.Now()
	e.sudp.mu.Unlock()
	e.sudp.conn.WriteToUDP(append([]byte{ed2k.ProtoEdonkey, opcode}, data...), s.udp)
}

// srvUDPLoop sends one request a second at most: status requests to learn
// what each server can do, then rounds of source requests.
func (e *Engine) srvUDPLoop() {
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	var round []*udpServer // servers still to ask in this round
	var roundFiles []*Download
	lastRound := time.Now().Add(-srvSourcesEvery + 30*time.Second) // first round soon after start
	const offset = 0                                               // srvUDPWanted puts the files to ask first
	for {
		select {
		case <-e.stop:
			return
		case <-tick.C:
		}
		if !e.online() {
			continue
		}
		servers := e.srvUDPServers()
		// A status request, if one is due.
		u := &e.sudp
		var stat *udpServer
		u.mu.Lock()
		for _, s := range servers {
			if time.Since(s.statAsked) > srvStatEvery {
				stat = s
				break
			}
		}
		u.mu.Unlock()
		if stat != nil {
			e.srvUDPStat(stat)
			continue
		}
		// Source requests.
		if len(round) == 0 {
			if time.Since(lastRound) < srvRoundGap {
				continue
			}
			// A round is due every so often, and sooner when a download
			// was added since the last one.
			wanted := e.srvUDPWanted()
			fresh := false
			for _, d := range wanted {
				fresh = fresh || d.Added.After(lastRound)
			}
			if len(wanted) == 0 || (!fresh && time.Since(lastRound) < srvSourcesEvery) {
				continue
			}
			lastRound = time.Now()
			roundFiles = wanted
			// One packet holds about 25 files. Those are asked now; the
			// rest come first in the next rounds.
			for i, d := range wanted {
				if i == srvUDPMaxData/20 {
					break
				}
				d.mu.Lock()
				d.udpAskedAt = lastRound
				d.mu.Unlock()
			}
			u.mu.Lock()
			if u.found > 0 {
				e.Logf("the other servers knew %d sources in the last round", u.found)
			}
			u.found = 0
			u.mu.Unlock()
			round = servers
			continue
		}
		s := round[0]
		round = round[1:]
		e.mu.Lock()
		connected := e.srvState.Connected && e.srvState.Address == s.addr
		e.mu.Unlock()
		u.mu.Lock()
		flags, silent := s.flags, s.unanswered >= srvSilentAfter
		u.mu.Unlock()
		if connected || silent { // the connected server is asked over TCP
			continue
		}
		if op, data := sourceRequest(roundFiles, flags, offset); data != nil {
			e.srvUDPSend(s, op, data)
		}
	}
}

// srvUDPStat asks a server for its status: users, files, what it can do.
func (e *Engine) srvUDPStat(s *udpServer) {
	if e.sudp.conn == nil {
		return
	}
	var b [2]byte
	rand.Read(b[:])
	e.sudp.mu.Lock()
	s.challenge = 0x55AA0000 | uint32(binary.LittleEndian.Uint16(b[:]))
	s.statAsked = time.Now()
	s.unanswered++
	challenge := s.challenge
	e.sudp.mu.Unlock()
	var w ed2k.Writer
	w.U32(challenge)
	e.srvUDPSend(s, opGlobServStatReq, w.Bytes())
}

// srvUDPWanted lists the downloads that could use more sources.
func (e *Engine) srvUDPWanted() []*Download {
	e.mu.Lock()
	list := make([]*Download, 0, len(e.downloads))
	for _, d := range e.downloads {
		list = append(list, d)
	}
	e.mu.Unlock()
	type entry struct {
		d     *Download
		at    time.Time
		empty bool
	}
	var want []entry
	for _, d := range list {
		d.mu.Lock()
		if !d.Paused && !d.finished && len(d.sources) < srvWantSources {
			want = append(want, entry{d, d.udpAskedAt, len(d.sources) == 0})
		}
		d.mu.Unlock()
	}
	// Asked longest ago first (never asked before all), and among those the
	// downloads without any source.
	sort.SliceStable(want, func(i, j int) bool {
		if !want[i].at.Equal(want[j].at) {
			return want[i].at.Before(want[j].at)
		}
		if want[i].empty != want[j].empty {
			return want[i].empty
		}
		return want[i].d.Hash.String() < want[j].d.Hash.String()
	})
	out := list[:0]
	for _, w := range want {
		out = append(out, w.d)
	}
	return out
}

// sourceRequest builds one source request for a server with the given
// abilities. offset turns the list from round to round, so that every file
// gets its turn when not all fit in a packet.
func sourceRequest(files []*Download, flags uint32, offset int) (byte, []byte) {
	if len(files) == 0 {
		return 0, nil
	}
	var w ed2k.Writer
	op := byte(opGlobGetSources)
	for i := range files {
		d := files[(i+offset)%len(files)]
		switch {
		case flags&srvUDPGetSources2 != 0:
			op = opGlobGetSources2
			if d.Size > 0xFFFFFFFF {
				if flags&srvUDPLargeFiles == 0 {
					continue
				}
				w.Hash(d.Hash)
				w.U32(0)
				w.U64(uint64(d.Size))
			} else {
				w.Hash(d.Hash)
				w.U32(uint32(d.Size))
			}
		case flags&srvUDPGetSources != 0:
			w.Hash(d.Hash)
		default: // an old server, or one we know nothing of: one file per request
			w.Hash(d.Hash)
			return op, w.Bytes()
		}
		if len(w.Bytes()) > srvUDPMaxData-28 {
			break
		}
	}
	if len(w.Bytes()) == 0 {
		return 0, nil
	}
	return op, w.Bytes()
}

func (e *Engine) srvUDPRead() {
	buf := make([]byte, 16*1024)
	u := &e.sudp
	for {
		n, addr, err := u.conn.ReadFromUDP(buf)
		if err != nil {
			select {
			case <-e.stop:
				return
			default:
				continue
			}
		}
		if n < 2 || buf[0] != ed2k.ProtoEdonkey || !e.online() {
			continue
		}
		// Only servers we asked a moment ago may answer.
		u.mu.Lock()
		s := u.servers[addr.String()]
		ok := s != nil && time.Since(s.asked) < srvAnswerWindow
		u.mu.Unlock()
		if !ok {
			continue
		}
		data := append([]byte{}, buf[2:n]...)
		switch buf[1] {
		case opGlobServStatRes:
			e.onServerStat(s, ed2k.NewReader(data))
		case opGlobFoundSrc:
			e.onGlobalSources(ed2k.NewReader(data))
		case opGlobSearchRes:
			e.onGlobalSearchResult(ed2k.NewReader(data))
		}
	}
}

func (e *Engine) onServerStat(s *udpServer, r *ed2k.Reader) {
	challenge := r.U32()
	r.U32() // users
	r.U32() // files
	if r.Err != nil {
		return
	}
	u := &e.sudp
	u.mu.Lock()
	if challenge != s.challenge {
		u.mu.Unlock()
		return
	}
	s.unanswered = 0
	s.flags = 0
	if r.Len() >= 16 {
		r.U32() // user limit
		r.U32() // soft file limit
		r.U32() // hard file limit
		s.flags = r.U32()
	}
	obf := uint16(0)
	if r.Len() >= 8 {
		r.U32() // Low ID users
		r.U16() // UDP obfuscation port
		obf = r.U16()
	}
	addr := s.addr
	u.mu.Unlock()
	e.noteObfPort(addr, obf)
}

// onGlobalSources reads one or more source lists. A server may put
// several, each with its own header, in one datagram.
func (e *Engine) onGlobalSources(r *ed2k.Reader) {
	for {
		h := r.Hash()
		n := int(r.U8())
		if r.Err != nil {
			return
		}
		e.mu.Lock()
		d := e.downloads[h]
		e.mu.Unlock()
		added := 0
		for i := 0; i < n; i++ {
			id, port := r.U32(), r.U16()
			if r.Err != nil {
				return
			}
			// A Low ID is only good on the server that gave it, and we are
			// not connected to that one.
			if d == nil || port == 0 || id < 1<<24 {
				continue
			}
			e.addSource(d, net.JoinHostPort(ipFromID(id), strconv.Itoa(int(port))), 0, "server", 0, ed2k.Hash{})
			added++
		}
		e.sudp.mu.Lock()
		e.sudp.found += added
		e.sudp.mu.Unlock()
		if r.Len() < 2+17 || r.U8() != ed2k.ProtoEdonkey || r.U8() != opGlobFoundSrc {
			return
		}
	}
}

// globalSearch sends a search to every server over UDP, one after the
// other, until the search has enough results or is closed.
// globalSearchBusy says whether a search of the user's is going round the
// servers or waiting to.
func (e *Engine) globalSearchBusy() bool {
	e.sudp.mu.Lock()
	defer e.sudp.mu.Unlock()
	return e.sudp.users > 0
}

// searchOpen says whether anybody still wants the answers of a search.
func (e *Engine) searchOpen(search *Search) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	if search.internal {
		return !search.closed
	}
	for _, o := range e.searches {
		if o == search {
			return true
		}
	}
	return false
}

func (e *Engine) globalSearch(search *Search, expr []byte, large bool) {
	servers := e.srvUDPServers()
	u := &e.sudp
	// The servers' answers do not say which search they belong to, so the
	// searches go round the servers one at a time, each waiting its turn.
	// (A newer search used to take the round over, and the older ones got
	// nothing more.)
	if !search.internal {
		u.mu.Lock()
		u.users++
		u.mu.Unlock()
		defer func() {
			u.mu.Lock()
			u.users--
			u.mu.Unlock()
		}()
	}
	for {
		u.mu.Lock()
		free := u.search == nil
		if free {
			u.search = search
		}
		u.mu.Unlock()
		if free {
			break
		}
		if !e.searchOpen(search) {
			return
		}
		select {
		case <-e.stop:
			return
		case <-time.After(200 * time.Millisecond):
		}
	}
	defer func() {
		// The last servers asked still have to answer.
		for i := 0; i < 8 && e.searchOpen(search); i++ {
			time.Sleep(200 * time.Millisecond)
		}
		u.mu.Lock()
		u.search = nil
		u.mu.Unlock()
	}()
	e.mu.Lock()
	search.Servers = len(servers)
	e.mu.Unlock()
	for _, s := range servers {
		e.mu.Lock()
		open := false
		for _, o := range e.searches {
			open = open || o == search
		}
		open = open || (search.internal && !search.closed)
		enough := len(search.Results) >= srvSearchEnough
		connected := e.srvState.Connected && e.srvState.Address == s.addr
		search.Asked++
		e.mu.Unlock()
		u.mu.Lock()
		flags, silent := s.flags, s.unanswered >= srvSilentAfter
		u.mu.Unlock()
		if !open || enough {
			break
		}
		if connected || silent {
			continue
		}
		switch {
		case flags&srvUDPGetFiles != 0 && flags&srvUDPLargeFiles != 0:
			var w ed2k.Writer
			w.U32(1)
			w.TagU32(0x0E, 0x01) // we understand the new tags and large files
			w.Write(expr)
			e.srvUDPSend(s, opGlobSearchReq3, w.Bytes())
		case large: // this server could not make sense of a 64-bit size
			continue
		case flags&srvUDPGetFiles != 0:
			e.srvUDPSend(s, opGlobSearchReq2, expr)
		default:
			e.srvUDPSend(s, opGlobSearchReq, expr)
		}
		select {
		case <-e.stop:
			return
		case <-time.After(srvSearchPace):
		}
	}
	e.mu.Lock()
	search.Asked = search.Servers
	e.mu.Unlock()
}

// onGlobalSearchResult reads the results in one datagram: one file each,
// possibly several in a row with their own headers.
func (e *Engine) onGlobalSearchResult(r *ed2k.Reader) {
	u := &e.sudp
	u.mu.Lock()
	search := u.search
	u.mu.Unlock()
	if search == nil {
		return
	}
	for {
		res, ok := readSearchItem(r)
		if r.Err != nil {
			return
		}
		// An answer that comes late, when the next search has begun, must
		// not land among that search's results.
		if ok && (search.expr == nil || search.expr.MatchText(strings.ToLower(res.Name))) {
			e.mu.Lock()
			search.addResultLocked(res)
			e.mu.Unlock()
		}
		if r.Len() < 2+22 || r.U8() != ed2k.ProtoEdonkey || r.U8() != opGlobSearchRes {
			return
		}
	}
}
