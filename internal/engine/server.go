package engine

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"kmule/internal/ed2k"
)

// ServerState is the connection to an eD2K server.
type ServerState struct {
	Connected  bool   `json:"connected"`
	HighID     bool   `json:"high_id"`
	ClientID   uint32 `json:"client_id"`
	Name       string `json:"name"`
	Address    string `json:"address"`
	Obfuscated bool   `json:"obfuscated"` // the connection to the server is obfuscated
	Users      uint32 `json:"users"`
	Files      uint32 `json:"files"`
	Message    string `json:"message"`
	Trying     string `json:"trying"`
	Known      int    `json:"known_servers"`
	ip         uint32
	port       uint16
}

type serverConn struct {
	c     net.Conn
	wmu   sync.Mutex
	flags uint32 // what the server said it supports
}

func (s *serverConn) send(opcode byte, data []byte) error {
	s.wmu.Lock()
	defer s.wmu.Unlock()
	s.c.SetWriteDeadline(time.Now().Add(30 * time.Second))
	_, err := s.c.Write(ed2k.Packet{Proto: ed2k.ProtoEdonkey, Opcode: opcode, Data: data}.Bytes())
	return err
}

// serverLoop keeps one server connection up, moving down the list on failure.
func (e *Engine) serverLoop() {
	for i := 0; ; i++ {
		servers := e.serverList()
		e.mu.Lock()
		e.srvState.Known = len(servers)
		e.srvList = servers
		e.mu.Unlock()
		if len(servers) == 0 {
			e.Logf("no eD2K servers known yet; trying again in a minute")
		} else {
			e.runServer(servers[i%len(servers)])
		}
		wait := 5 * time.Second
		if len(servers) == 0 || (i+1)%max(len(servers), 1) == 0 {
			wait = time.Minute
		}
		select {
		case <-e.stop:
			return
		case <-e.changedSrv:
		case <-time.After(wait):
		}
	}
}

// srvCache is what the server lists held when they were last fetched.
type srvCache struct {
	key     string
	at      time.Time
	list    []string
	fetched int
}

// serverList returns the configured servers followed by those from server.met.
func (e *Engine) serverList() []string {
	e.mu.Lock()
	list := append([]string(nil), e.set.Servers...)
	urls := serverListURLs(&e.set)
	key := strings.Join(urls, " ")
	cache := e.srvCache
	e.mu.Unlock()
	add := func(more []string) {
		for _, s := range more {
			if !slices.Contains(list, s) {
				list = append(list, s)
			}
		}
	}
	// The lists change rarely: they are fetched again after six hours, after
	// ten minutes when none could be fetched, or when the choice changes.
	age := time.Since(cache.at)
	if cache.key == key && !cache.at.IsZero() && (age < 10*time.Minute || (cache.fetched > 0 && age < 6*time.Hour)) {
		add(cache.list)
		return list
	}
	fetched := 0
	var got []string
	for _, url := range urls {
		b, err := e.fetch(url, 1<<20)
		if err != nil {
			e.Logf("cannot fetch the server list from %s: %v", url, err)
			continue
		}
		more, err := parseServerMet(b)
		if err != nil {
			e.Logf("server list from %s is not usable: %v", url, err)
			continue
		}
		fetched++
		got = append(got, more...)
	}
	if fetched > 0 {
		e.saveServerLists(key, got)
	} else if len(urls) > 0 {
		// Nothing could be fetched: what these lists held the last time.
		if got = e.savedServerLists(key); len(got) > 0 {
			e.Logf("using the %d servers the lists held when they were last fetched", len(got))
		}
	}
	if e.online() { // a failure while off the network says nothing about the lists
		e.mu.Lock()
		e.srvCache = srvCache{key: key, at: time.Now(), list: got, fetched: fetched}
		e.mu.Unlock()
	}
	add(got)
	return list
}

// savedLists is the last good content of the chosen lists, on disk.
type savedLists struct {
	Lists   string   `json:"lists"` // their addresses: other lists, other servers
	Servers []string `json:"servers"`
}

func (e *Engine) saveServerLists(key string, servers []string) {
	b, _ := json.Marshal(savedLists{key, servers})
	if err := writeFileAtomic(e.path("server-lists.json"), b, 0o600); err != nil {
		e.Logf("cannot keep the server lists: %v", err)
	}
}

func (e *Engine) savedServerLists(key string) []string {
	var s savedLists
	b, err := os.ReadFile(e.path("server-lists.json"))
	if err != nil || json.Unmarshal(b, &s) != nil || s.Lists != key {
		return nil
	}
	return s.Servers
}

func parseServerMet(b []byte) ([]string, error) {
	r := ed2k.NewReader(b)
	if h := r.U8(); h != 0x0E && h != 0xE0 {
		return nil, errors.New("not a server.met file")
	}
	n := r.U32()
	var out []string
	for i := uint32(0); i < n && i < 2000; i++ {
		ip := r.Bytes(4)
		port := r.U16()
		r.Tags()
		if r.Err != nil {
			break
		}
		if port != 0 {
			out = append(out, fmt.Sprintf("%d.%d.%d.%d:%d", ip[0], ip[1], ip[2], ip[3], port))
		}
	}
	return out, nil
}

func (e *Engine) runServer(addr string) {
	e.mu.Lock()
	e.srvState.Trying = addr
	e.mu.Unlock()
	if e.blocked(addr) {
		e.Logf("server %s is blocked by the IP filter", addr)
		return
	}
	c, obfuscated, err := e.dialServer(addr)
	if err != nil {
		return
	}
	s := &serverConn{c: c}
	defer func() {
		c.Close()
		e.mu.Lock()
		was := e.srvState.Connected
		e.srv = nil
		e.srvState = ServerState{Known: e.srvState.Known}
		e.mu.Unlock()
		if was {
			e.Logf("lost the connection to server %s", addr)
		}
	}()
	e.mu.Lock()
	hash, nick, port := e.set.UserHash, e.set.Nick, e.set.TCPPort
	crypt := uint32(ownCryptOptions(e.obfModeLocked()))
	e.mu.Unlock()
	var w ed2k.Writer
	w.Hash(hash)
	w.U32(0)
	w.U16(uint16(port))
	w.U32(4)
	w.TagStr(ed2k.TagName, nick)
	w.TagU32(ed2k.TagVersion, 0x3C)
	w.TagU32(ed2k.TagServerFlags, 0x0001|0x0008|0x0010|0x0100|crypt<<9) // zlib, new tags, unicode, large files; crypt supported, requested, required
	w.TagU32(ed2k.TagEmuleVer, compatClient<<24|0<<17|1<<10|0<<7)
	if s.send(ed2k.OpLoginRequest, w.Bytes()) != nil {
		return
	}
	rd := bufio.NewReaderSize(c, 64*1024)
	loggedIn := false
	for {
		timeout := 20 * time.Second // a server that does not answer the login is skipped
		if loggedIn {
			timeout = 0
		}
		if timeout > 0 {
			c.SetReadDeadline(time.Now().Add(timeout))
		} else {
			c.SetReadDeadline(time.Time{})
		}
		pkt, err := ed2k.ReadPacket(rd)
		if err != nil {
			return
		}
		r := ed2k.NewReader(pkt.Data)
		switch pkt.Opcode {
		case ed2k.OpServerMessage:
			msg := strings.TrimSpace(r.Str())
			e.mu.Lock()
			e.srvState.Message = msg
			e.mu.Unlock()
			for _, line := range strings.Split(msg, "\n") {
				if line = strings.TrimSpace(line); line != "" {
					e.Logf("server: %s", line)
				}
			}
		case ed2k.OpIDChange:
			id := r.U32()
			if r.Err != nil {
				return
			}
			s.flags = r.U32() // absent on very old servers: reads as 0
			if r.Len() >= 12 {
				r.U32() // its main port
				r.U32() // our address as it sees it
				e.noteObfPort(addr, uint16(r.U32()))
			}
			loggedIn = true
			host, _, _ := net.SplitHostPort(addr)
			ip := net.ParseIP(host).To4()
			e.mu.Lock()
			e.srv = s
			st := &e.srvState
			st.Connected, st.ClientID, st.HighID, st.Address, st.Trying = true, id, id >= 1<<24, addr, ""
			st.Obfuscated = obfuscated
			if ip != nil {
				st.ip = uint32(ip[0]) | uint32(ip[1])<<8 | uint32(ip[2])<<16 | uint32(ip[3])<<24
			}
			if _, p, err := net.SplitHostPort(addr); err == nil {
				fmt.Sscanf(p, "%d", &st.port)
			}
			high := st.HighID
			list := make([]*Download, 0, len(e.downloads))
			for _, d := range e.downloads {
				list = append(list, d)
			}
			e.mu.Unlock()
			if high {
				e.Logf("connected to server %s with a High ID", addr)
			} else {
				e.Logf("connected to server %s with a LOW ID: TCP port %d is not reachable from the internet", addr, port)
			}
			_ = list
			go e.offerFiles() // srvSourceLoop asks this server for sources, at its pace
		case ed2k.OpServerStatus:
			users, files := r.U32(), r.U32()
			e.mu.Lock()
			e.srvState.Users, e.srvState.Files = users, files
			e.mu.Unlock()
		case ed2k.OpServerIdent:
			r.Hash()
			r.U32()
			r.U16()
			for _, t := range r.Tags() {
				if t.ID == ed2k.TagName {
					e.mu.Lock()
					e.srvState.Name = t.Str
					e.mu.Unlock()
				}
			}
		case ed2k.OpCallbackReqd:
			// We have a Low ID and someone asked the server to make us call.
			id, port := r.U32(), r.U16()
			var crypt byte
			var hash ed2k.Hash
			if r.Len() >= 17 {
				crypt, hash = r.U8()&0x07, r.Hash()
			}
			if r.Err == nil && port != 0 {
				go e.answerCallback(net.JoinHostPort(ipFromID(id), strconv.Itoa(int(port))), crypt, hash)
			}
		case ed2k.OpFoundSources, ed2k.OpFoundSrcObfu:
			e.onFoundSources(r, pkt.Opcode == ed2k.OpFoundSrcObfu)
		case ed2k.OpSearchResult:
			e.onSearchResult(r)
		case ed2k.OpReject:
			e.Logf("server %s rejected a request", addr)
		}
	}
}

func (e *Engine) server() *serverConn {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.srv
}

func (e *Engine) askServerForSources(d *Download) {
	s := e.server()
	if s == nil {
		return
	}
	var w ed2k.Writer
	w.Hash(d.Hash)
	if d.Size > 0xFFFFFFFF {
		w.U32(0)
		w.U64(uint64(d.Size))
	} else {
		w.U32(uint32(d.Size))
	}
	op := byte(ed2k.OpGetSources)
	if s.flags&srvObfuscation != 0 && e.obfMode() != obfOff {
		op = ed2k.OpGetSrcObfu // the answer then carries crypt options and user hashes
	}
	s.send(op, w.Bytes())
}

func (e *Engine) onFoundSources(r *ed2k.Reader, obfuscated bool) {
	h := r.Hash()
	n := int(r.U8())
	e.mu.Lock()
	d := e.downloads[h]
	e.mu.Unlock()
	added := 0
	for i := 0; i < n && r.Err == nil; i++ {
		id, port := r.U32(), r.U16()
		var crypt byte
		var hash ed2k.Hash
		if obfuscated {
			crypt = r.U8()
			if crypt&0x80 != 0 {
				hash = r.Hash()
			}
			crypt &= 0x07
		}
		if r.Err != nil || d == nil || port == 0 {
			continue
		}
		if id < 1<<24 {
			e.addSource(d, fmt.Sprintf("low:%d", id), id, "server", crypt, hash)
		} else {
			e.addSource(d, fmt.Sprintf("%s:%d", ipFromID(id), port), 0, "server", crypt, hash)
		}
		added++
	}
	if d != nil && n > 0 {
		e.Logf("server knows %d sources for %s", added, d.Name)
	}
}

// requestCallback asks the server to make a Low ID source connect to us.
func (e *Engine) requestCallback(d *Download, id uint32) {
	s := e.server()
	if s == nil {
		return
	}
	e.mu.Lock()
	e.callbacks[id] = d.Hash
	e.mu.Unlock()
	var w ed2k.Writer
	w.U32(id)
	s.send(0x1C, w.Bytes()) // OP_CALLBACKREQUEST
}

// offerFiles tells the server which files we share, so that others find us.
func (e *Engine) offerFiles() {
	s := e.server()
	if s == nil {
		return
	}
	e.mu.Lock()
	id, port := e.srvState.ClientID, e.set.TCPPort
	files := make([]*SharedFile, 0, len(e.shared))
	for _, f := range e.shared {
		files = append(files, f)
	}
	e.mu.Unlock()
	const perPacket = 150
	for start := 0; start < len(files); start += perPacket {
		chunk := files[start:min(start+perPacket, len(files))]
		var w ed2k.Writer
		w.U32(uint32(len(chunk)))
		for _, f := range chunk {
			w.Hash(f.Hash)
			w.U32(id)
			w.U16(uint16(port))
			if f.Size > 0xFFFFFFFF {
				w.U32(3)
				w.TagStr(ed2k.TagName, f.Name)
				w.TagU32(ed2k.TagSize, uint32(f.Size))
				w.TagU32(ed2k.TagSizeHi, uint32(f.Size>>32))
			} else {
				w.U32(2)
				w.TagStr(ed2k.TagName, f.Name)
				w.TagU32(ed2k.TagSize, uint32(f.Size))
			}
		}
		if s.send(ed2k.OpOfferFiles, w.Bytes()) != nil {
			return
		}
		time.Sleep(time.Second)
	}
}

// Reconnect drops the server connection so that the loop picks the next one.
func (e *Engine) Reconnect() {
	if s := e.server(); s != nil {
		s.c.Close()
	}
	select {
	case e.changedSrv <- struct{}{}:
	default:
	}
}

// srvObfuscation is the server flag for obfuscation-aware source answers.
const srvObfuscation = 0x0400

// answerCallback connects to a client that asked for us through the
// server. It then asks for what it wants on that connection.
func (e *Engine) answerCallback(addr string, crypt byte, hash ed2k.Hash) {
	e.mu.Lock()
	busy := e.busyAddrs[addr] || len(e.peers) >= maxPeers
	mode := e.obfModeLocked()
	e.mu.Unlock()
	obf := wantObfuscation(mode, crypt, hash)
	if busy || (!obf && mode == obfRequired) || e.blocked(addr) || !e.online() {
		return
	}
	c, err := net.DialTimeout("tcp", addr, connectTimeout)
	if err != nil {
		return
	}
	var conn net.Conn = c
	if obf {
		if conn, err = obfuscateOutgoing(c, hash); err != nil {
			c.Close()
			return
		}
	}
	p := e.newPeer(conn, true)
	p.obfuscated = obf
	p.run()
}

// Servers give each client a credit for source requests and ignore, or drop,
// a client that asks faster. KMule keeps eMule's pace: a request costs 20
// seconds of credit and up to 15 may be sent in a row. A download is asked
// again after srvSourcesEvery.
const (
	srvAskCost  = 20 * time.Second
	srvAskBurst = 15
)

// srvSourceLoop asks the connected server for sources, one download at a
// time: first those it was never asked about and that have no source, then
// the ones asked longest ago.
func (e *Engine) srvSourceLoop() {
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	var conn *serverConn
	credit := time.Duration(0)
	last := time.Now()
	for {
		select {
		case <-e.stop:
			return
		case <-tick.C:
		}
		now := time.Now()
		e.mu.Lock()
		s, loggedIn := e.srv, e.srvState.Connected
		list := make([]*Download, 0, len(e.downloads))
		for _, d := range e.downloads {
			list = append(list, d)
		}
		e.mu.Unlock()
		if s == nil || !loggedIn || !e.online() {
			conn, last = nil, now
			continue
		}
		if s != conn { // a new connection starts with full credit
			conn, credit = s, srvAskBurst*srvAskCost
		} else {
			credit = min(credit+now.Sub(last), srvAskBurst*srvAskCost)
		}
		last = now
		for credit >= srvAskCost {
			d := nextForServer(list, s, now)
			if d == nil {
				break
			}
			d.mu.Lock()
			d.srvAsked, d.srvAskedAt = s, now
			d.mu.Unlock()
			e.askServerForSources(d)
			credit -= srvAskCost
		}
	}
}

// nextForServer picks the download that most needs asking, or nil.
func nextForServer(list []*Download, s *serverConn, now time.Time) *Download {
	var best *Download
	bestRank, bestAt := 3, time.Time{}
	for _, d := range list {
		d.mu.Lock()
		idle := d.Paused || d.finished || len(d.sources) >= srvWantSources
		never := d.srvAsked != s
		rank, at := 2, d.srvAskedAt
		switch {
		case never && len(d.sources) == 0:
			rank, at = 0, d.Added
		case never:
			rank, at = 1, d.Added
		case now.Sub(d.srvAskedAt) < srvSourcesEvery:
			idle = true
		}
		d.mu.Unlock()
		if idle {
			continue
		}
		if best == nil || rank < bestRank || (rank == bestRank && at.Before(bestAt)) {
			best, bestRank, bestAt = d, rank, at
		}
	}
	return best
}
