package engine

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"kmule/internal/ed2k"
)

// ServerState is the connection to an eD2K server.
type ServerState struct {
	Connected bool   `json:"connected"`
	HighID    bool   `json:"high_id"`
	ClientID  uint32 `json:"client_id"`
	Name      string `json:"name"`
	Address   string `json:"address"`
	Users     uint32 `json:"users"`
	Files     uint32 `json:"files"`
	Message   string `json:"message"`
	Trying    string `json:"trying"`
	Known     int    `json:"known_servers"`
	ip        uint32
	port      uint16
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

// SearchResult is one file found by a search.
type SearchResult struct {
	Hash     string `json:"hash"`
	Name     string `json:"name"`
	Size     int64  `json:"size"`
	Sources  int    `json:"sources"`
	Complete int    `json:"complete"`
	Type     string `json:"type"`
	Link     string `json:"link"`
}

// Search is the current search and its results.
type Search struct {
	Query   string         `json:"query"`
	Started time.Time      `json:"started"`
	Results []SearchResult `json:"results"`
}

// serverLoop keeps one server connection up, moving down the list on failure.
func (e *Engine) serverLoop() {
	for i := 0; ; i++ {
		servers := e.serverList()
		e.mu.Lock()
		e.srvState.Known = len(servers)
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

// serverList returns the configured servers followed by those from server.met.
func (e *Engine) serverList() []string {
	e.mu.Lock()
	list := append([]string(nil), e.set.Servers...)
	url := e.set.ServerMetURL
	e.mu.Unlock()
	if url == "" {
		return list
	}
	client := http.Client{Timeout: 20 * time.Second}
	resp, err := client.Get(url)
	if err != nil {
		e.Logf("cannot fetch the server list from %s: %v", url, err)
		return list
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	more, err := parseServerMet(b)
	if err != nil {
		e.Logf("server list from %s is not usable: %v", url, err)
	}
	return append(list, more...)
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
	c, err := net.DialTimeout("tcp", addr, connectTimeout)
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
			loggedIn = true
			host, _, _ := net.SplitHostPort(addr)
			ip := net.ParseIP(host).To4()
			e.mu.Lock()
			e.srv = s
			st := &e.srvState
			st.Connected, st.ClientID, st.HighID, st.Address, st.Trying = true, id, id >= 1<<24, addr, ""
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
			go func() {
				e.offerFiles()
				for _, d := range list {
					e.askServerForSources(d)
					time.Sleep(2 * time.Second)
				}
			}()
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

// StartSearch sends a keyword search to the connected server.
func (e *Engine) StartSearch(query string) error {
	words := strings.Fields(query)
	if len(words) == 0 {
		return errors.New("empty search")
	}
	s := e.server()
	node := e.kadNode()
	if s == nil && (node == nil || !node.Connected()) {
		return errors.New("not connected to a server or to Kad yet")
	}
	var w ed2k.Writer
	for i, word := range words { // AND(w1, AND(w2, ...))
		if i < len(words)-1 {
			w.U16(0)
		}
		w.U8(0x01)
		w.Str(word)
	}
	e.mu.Lock()
	search := &Search{Query: query, Started: time.Now(), Results: []SearchResult{}}
	e.search = search
	e.mu.Unlock()
	go e.kadSearch(query, search)
	if s == nil {
		return nil
	}
	return s.send(ed2k.OpSearchRequest, w.Bytes())
}

func (e *Engine) onSearchResult(r *ed2k.Reader) {
	n := r.U32()
	var results []SearchResult
	for i := uint32(0); i < n && i < 500 && r.Err == nil; i++ {
		h := r.Hash()
		r.U32()
		r.U16()
		res := SearchResult{Hash: h.String()}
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
			case ed2k.TagType:
				res.Type = t.Str
			}
		}
		if r.Err == nil && res.Name != "" && res.Size > 0 {
			res.Link = ed2k.Link{Name: res.Name, Size: res.Size, Hash: h}.String()
			results = append(results, res)
		}
	}
	e.mu.Lock()
	if e.search != nil {
		e.search.Results = append(e.search.Results, results...)
	}
	e.mu.Unlock()
}

// SearchState returns the current search, or nil.
func (e *Engine) SearchState() *Search {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.search == nil {
		return nil
	}
	s := *e.search
	s.Results = append([]SearchResult(nil), s.Results...)
	return &s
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
	if busy || (!obf && mode == obfRequired) {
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
