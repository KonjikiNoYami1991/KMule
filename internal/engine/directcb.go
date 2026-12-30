package engine

import (
	"net"
	"strconv"
	"sync"
	"time"

	"kmule/internal/ed2k"
)

// Direct UDP callback: a Kad node with a closed TCP port and an open UDP
// port publishes itself as source type 6. Whoever wants it sends one UDP
// packet, and the node connects back. See internal/kad/udpfw.go for how a
// node learns that its UDP port is open.

const (
	opDirectCallback = 0x95 // emule protocol over UDP: <our TCP port 2><our user hash 16><our crypt options 1>
	opFWCheckUDP     = 0xA7 // emule protocol over TCP: <UDP port 2><UDP port seen from outside 2><verify key 4>
)

// directSeen limits how often one address makes us connect back.
var directSeen = struct {
	mu sync.Mutex
	at map[string]time.Time
}{at: map[string]time.Time{}}

// udpCheck opens a connection to a Kad node and asks it to test our UDP
// port. The connection is plain: the node's user hash, which obfuscation
// needs, is not known.
func (e *Engine) udpCheck(ip string, tcp uint16, request []byte) {
	addr := net.JoinHostPort(ip, strconv.Itoa(int(tcp)))
	e.mu.Lock()
	busy := e.busyAddrs[addr] || len(e.peers) >= maxPeers
	mode := e.obfModeLocked()
	e.mu.Unlock()
	if busy || mode == obfRequired || e.blocked(addr) || !e.online() {
		return
	}
	c, err := net.DialTimeout("tcp", addr, connectTimeout)
	if err != nil {
		return
	}
	p := e.newPeer(c, true)
	p.udpCheck = request
	p.run()
}

// requestDirectCallback asks a firewalled source, over UDP, to connect to
// us for the download.
func (e *Engine) requestDirectCallback(d *Download, hash ed2k.Hash, addr *net.UDPAddr, crypt byte) {
	node := e.kadNode()
	if node == nil {
		return
	}
	e.mu.Lock()
	port, own, mode := e.set.TCPPort, e.set.UserHash, e.obfModeLocked()
	e.mu.Unlock()
	b := &e.buddies
	b.mu.Lock()
	if b.wanted == nil {
		b.wanted = map[ed2k.Hash]ed2k.Hash{}
	}
	b.wanted[hash] = d.Hash
	b.mu.Unlock()
	var w ed2k.Writer
	w.U16(uint16(port))
	w.Hash(own)
	w.U8(ownCryptOptions(mode))
	to := ed2k.Hash{}
	if crypt&cryptSupported != 0 {
		to = hash // obfuscate the packet for a source that reads it
	}
	node.SendClient(addr, opDirectCallback, w.Bytes(), to)
}

// onDirectCallback: a client asks us, the firewalled side, to connect to
// it.
func (e *Engine) onDirectCallback(addr *net.UDPAddr, data []byte) {
	node := e.kadNode()
	if node == nil || !node.DirectCallback() {
		return
	}
	r := ed2k.NewReader(data)
	port, hash, crypt := r.U16(), r.Hash(), r.U8()
	if r.Err != nil || port == 0 {
		return
	}
	ip := addr.IP.String()
	directSeen.mu.Lock()
	now := time.Now()
	last, seen := directSeen.at[ip]
	if len(directSeen.at) > 2000 {
		for k, at := range directSeen.at {
			if now.Sub(at) > time.Minute {
				delete(directSeen.at, k)
			}
		}
	}
	if seen && now.Sub(last) < 20*time.Second {
		directSeen.mu.Unlock()
		return
	}
	directSeen.at[ip] = now
	directSeen.mu.Unlock()
	go e.answerCallback(net.JoinHostPort(ip, strconv.Itoa(int(port))), crypt&0x07, hash)
}
