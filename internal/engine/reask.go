package engine

import (
	"net"
	"time"

	"kmule/internal/ed2k"
)

// A client that waits in a queue has to show up now and then, or it loses
// its place. Doing that over TCP costs a connection and a handshake each
// time. eMule clients do it with one UDP packet instead, and fall back to
// TCP when no answer comes. This file is both sides of that.

const (
	opReaskFilePing = 0x90 // file hash, then what the asker has of the file
	opReaskAck      = 0x91 // what the answerer has of the file, then the queue rank
	opFileNotFound  = 0x92
	opQueueFullUDP  = 0x93

	udpVersion      = 4                // what we announce: reasks carry part maps
	udpReaskTimeout = 20 * time.Second // then the next try, or TCP
	udpReaskTries   = 2
)

// writeParts writes a part map the way OP_FILESTATUS does: a count and one
// bit per part, or a count of zero for a complete file. The count is the
// eD2K one: a file that ends exactly on a part boundary has one more,
// empty part, as in its hashset.
func writeParts(w *ed2k.Writer, parts []bool, size int64) {
	if parts == nil {
		w.U16(0)
		return
	}
	if size%ed2k.PartSize == 0 {
		parts = append(append([]bool{}, parts...), false)
	}
	w.U16(uint16(len(parts)))
	bits := make([]byte, (len(parts)+7)/8)
	for i, ok := range parts {
		if ok {
			bits[i/8] |= 1 << (i % 8)
		}
	}
	w.Write(bits)
}

// readParts is the reverse, for a file of the given size; a map of
// another length is an error.
func readParts(r *ed2k.Reader, size int64) (parts []bool, ok bool) {
	n := int(r.U16())
	if n == 0 {
		return nil, r.Err == nil
	}
	want := ed2k.PartCount(size)
	if n != want && !(size%ed2k.PartSize == 0 && n == want+1) {
		return nil, false
	}
	bits := r.Bytes((n + 7) / 8)
	if r.Err != nil {
		return nil, false
	}
	n = want // the extra part of a file ending on a boundary holds nothing
	parts = make([]bool, n)
	for i := range parts {
		parts[i] = bits[i/8]>>(i%8)&1 == 1
	}
	return parts, true
}

// pendingReask is a UDP reask we wait the answer of.
type pendingReask struct {
	d    *Download
	s    *source
	sent time.Time
}

// udpReask asks a source over UDP whether we are still in its queue.
func (e *Engine) udpReask(d *Download, s *source) {
	node := e.kadNode()
	d.mu.Lock()
	host, _, _ := net.SplitHostPort(s.addr)
	port, ver, hash, crypt := s.udpPort, s.udpVer, s.userHash, s.crypt
	d.mu.Unlock()
	ip := net.ParseIP(host).To4()
	if node == nil || ip == nil || port == 0 {
		return
	}
	addr := &net.UDPAddr{IP: ip, Port: int(port)}
	var w ed2k.Writer
	w.Hash(d.Hash)
	if ver > 3 {
		writeParts(&w, d.partBits(), d.Size)
	}
	if ver > 2 {
		w.U16(0) // complete sources we know of: not counted yet
	}
	e.mu.Lock()
	if e.reasks == nil {
		e.reasks = map[string]*pendingReask{}
	}
	for k, p := range e.reasks {
		if time.Since(p.sent) > time.Minute {
			delete(e.reasks, k)
		}
	}
	e.reasks[addr.String()] = &pendingReask{d: d, s: s, sent: time.Now()}
	mode := e.obfModeLocked()
	e.mu.Unlock()
	if !wantObfuscation(mode, crypt, hash) {
		hash = ed2k.Hash{} // plain
	}
	node.SendClient(addr, opReaskFilePing, w.Bytes(), hash)
}

// onClientUDP handles the client packets that arrive on the Kad socket.
func (e *Engine) onClientUDP(addr *net.UDPAddr, opcode byte, data []byte) {
	switch opcode {
	case opReaskFilePing:
		e.onReaskPing(addr, data)
	case opReaskAck, opQueueFullUDP, opFileNotFound:
		e.onReaskAnswer(addr, opcode, data)
	case opDirectCallback:
		e.onDirectCallback(addr, data)
	}
}

// onReaskAnswer: a source answered our reask.
func (e *Engine) onReaskAnswer(addr *net.UDPAddr, opcode byte, data []byte) {
	e.mu.Lock()
	p := e.reasks[addr.String()]
	delete(e.reasks, addr.String())
	e.mu.Unlock()
	if p == nil || time.Since(p.sent) > time.Minute {
		return
	}
	d, s := p.d, p.s
	r := ed2k.NewReader(data)
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.sources[s.addr] != s || s.busy {
		return
	}
	switch opcode {
	case opReaskAck:
		if udpVersion > 3 { // the answer is shaped by the version we announce
			parts, ok := readParts(r, d.Size)
			if !ok {
				return
			}
			s.parts, s.full = parts, parts == nil
		}
		rank := int(r.U16())
		if r.Err != nil {
			return
		}
		s.udpTries = 0
		s.nextTry = time.Now().Add(reaskInterval)
		if rank == 0 {
			s.state = srcQueueFull
		} else {
			s.state, s.rank = srcQueued, rank
		}
	case opQueueFullUDP:
		s.udpTries = 0
		s.state, s.nextTry = srcQueueFull, time.Now().Add(reaskInterval)
	case opFileNotFound:
		delete(d.sources, s.addr)
	}
}

// onReaskPing: a client in our upload queue shows that it still waits.
func (e *Engine) onReaskPing(addr *net.UDPAddr, data []byte) {
	node := e.kadNode()
	r := ed2k.NewReader(data)
	h := r.Hash()
	if r.Err != nil || node == nil {
		return
	}
	f := e.lookupOffered(h)
	if f == nil {
		node.SendClient(addr, opFileNotFound, nil, ed2k.Hash{})
		return
	}
	ip := addr.IP.String()
	e.mu.Lock()
	var entry *upEntry
	sameIP := 0
	for _, q := range e.upQueue {
		if q.ip != ip {
			continue
		}
		sameIP++
		if int(q.udpPort) == addr.Port || entry == nil {
			entry = q
		}
	}
	// Several clients behind one address and none with this port: we cannot
	// tell who asks. No answer makes the client come over TCP.
	if entry != nil && sameIP > 1 && int(entry.udpPort) != addr.Port {
		entry = nil
	}
	if entry == nil || entry.file != h {
		full := len(e.upQueue)+50 > maxQueue
		e.mu.Unlock()
		if entry == nil && sameIP == 0 && full {
			node.SendClient(addr, opQueueFullUDP, nil, ed2k.Hash{})
		}
		return
	}
	if !e.askedLocked(entry, time.Now()) {
		e.mu.Unlock()
		return
	}
	entry.lastSeen = time.Now()
	entry.udpPort = uint16(addr.Port)
	rank := e.rankLocked(entry)
	ver, hash, crypt := entry.udpVer, entry.userHash, entry.crypt
	mode := e.obfModeLocked()
	e.mu.Unlock()
	var w ed2k.Writer
	if ver > 3 {
		writeParts(&w, f.parts, f.size)
	}
	w.U16(uint16(min(rank, 65535)))
	if !wantObfuscation(mode, crypt, hash) {
		hash = ed2k.Hash{}
	}
	node.SendClient(addr, opReaskAck, w.Bytes(), hash)
}
