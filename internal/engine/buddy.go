package engine

import (
	"encoding/hex"
	"net"
	"strconv"
	"sync"
	"time"

	"kmule/internal/ed2k"
	"kmule/internal/kad"
)

// Kad buddies. See internal/kad/buddy.go for the idea. This file holds the
// TCP side: the link a firewalled node keeps to its buddy, the link an
// open node keeps for the one client it serves, and the callbacks that
// travel over them.

const (
	opCallback  = 0x99 // emule protocol, buddy to firewalled client: connect to this requester
	opBuddyPing = 0x9F
	opBuddyPong = 0xA0

	buddyPingEvery   = 10 * time.Minute
	buddyIdleTimeout = 25 * time.Minute // a buddy link is quiet between pings
	buddyOfferFor    = 2 * time.Minute  // how long we wait for a client we agreed to serve
	callbacksPerMin  = 30               // callbacks we answer; more than this is abuse
	callbackRepeat   = 15 * time.Second // the same request again within this time is a duplicate
)

// buddyState is what the engine knows about buddies, in both roles.
type buddyState struct {
	mu sync.Mutex

	// we are firewalled
	link    *peer // the connection to our buddy, once the hello is done
	dialing bool
	answers []time.Time          // callbacks answered lately
	called  map[string]time.Time // and who we connected to for them

	// we are open
	served   *peer // the firewalled client we are the buddy of
	servedID kad.ID
	offerIP  string // a client we agreed to serve and that has yet to connect
	offerID  kad.ID
	offerBy  ed2k.Hash
	offerEnd time.Time
	relayed  map[string]time.Time // requests passed on lately

	// we are downloading: firewalled sources we asked for a callback
	wanted map[ed2k.Hash]ed2k.Hash // user hash of the source -> file
}

// kadBuddy is where a firewalled Kad source can be asked for a callback.
type kadBuddy struct {
	ip   string
	port uint16
	id   kad.ID
}

// buddyFound runs when an open node agreed to be our buddy: open the TCP
// link that it will pass callbacks down.
func (e *Engine) buddyFound(ip string, tcp, udp uint16, hash ed2k.Hash, crypt byte) {
	b := &e.buddies
	b.mu.Lock()
	if b.link != nil || b.dialing {
		b.mu.Unlock()
		return
	}
	b.dialing = true
	b.mu.Unlock()
	go func() {
		defer func() {
			b.mu.Lock()
			b.dialing = false
			b.mu.Unlock()
		}()
		addr := net.JoinHostPort(ip, strconv.Itoa(int(tcp)))
		mode := e.obfMode()
		obf := wantObfuscation(mode, crypt, hash)
		e.mu.Lock()
		busy := e.busyAddrs[addr]
		e.mu.Unlock()
		if busy || e.blocked(addr) || !e.online() || (!obf && crypt&cryptRequired != 0) {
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
		p.buddyUDP = udp
		p.run() // returns when the link ends
	}()
}

// buddyLinked runs after the hello on a connection we opened to a buddy.
func (e *Engine) buddyLinked(p *peer) {
	node := e.kadNode()
	b := &e.buddies
	b.mu.Lock()
	if b.link != nil || node == nil {
		b.mu.Unlock()
		p.close()
		return
	}
	b.link = p
	b.mu.Unlock()
	p.buddy = true
	node.SetBuddy(p.ip, p.buddyUDP)
	e.Logf("Kad: %s is now our buddy and passes connection requests on to us", p.ip)
	go func() {
		tick := time.NewTicker(buddyPingEvery)
		defer tick.Stop()
		for {
			select {
			case <-p.closed:
				return
			case <-tick.C:
				// No longer firewalled: the buddy is of no use, free it.
				if !node.Firewalled() {
					p.close()
					return
				}
				if p.send(ed2k.ProtoEmule, opBuddyPing, nil) != nil {
					p.close()
					return
				}
			}
		}
	}()
}

// buddyWanted runs when a firewalled node asks us over Kad to be its
// buddy. We serve one client at a time, like every other eMule.
func (e *Engine) buddyWanted(ip string, tcp uint16, hash ed2k.Hash, id kad.ID) bool {
	if e.obfMode() == obfRequired { // callbacks cannot ask for obfuscation
		return false
	}
	b := &e.buddies
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.served != nil || b.link != nil || time.Now().Before(b.offerEnd) {
		return false
	}
	b.offerIP, b.offerBy, b.offerID, b.offerEnd = ip, hash, id, time.Now().Add(buddyOfferFor)
	return true
}

// buddyArrived checks whether an incoming peer is the client we agreed to
// serve, and keeps its connection as the buddy link if so.
func (e *Engine) buddyArrived(p *peer) bool {
	b := &e.buddies
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.served != nil || time.Now().After(b.offerEnd) || p.ip != b.offerIP || p.userHash != b.offerBy {
		return false
	}
	b.served, b.servedID, b.offerEnd = p, b.offerID, time.Time{}
	p.buddy = true
	e.Logf("Kad: serving %s, which is behind a firewall, as its buddy", p.ip)
	return true
}

// buddyGone forgets a buddy link that ended.
func (e *Engine) buddyGone(p *peer) {
	b := &e.buddies
	b.mu.Lock()
	wasLink, wasServed := b.link == p, b.served == p
	if wasLink {
		b.link = nil
	}
	if wasServed {
		b.served = nil
	}
	b.mu.Unlock()
	if wasLink {
		if node := e.kadNode(); node != nil {
			node.SetBuddy("", 0)
		}
		e.Logf("Kad: the link to our buddy %s ended", p.ip)
	}
	if wasServed {
		e.Logf("Kad: the client we served as buddy (%s) left", p.ip)
	}
}

// relayCallback passes a callback request on to the client we serve.
func (e *Engine) relayCallback(id kad.ID, payload []byte) {
	b := &e.buddies
	b.mu.Lock()
	p := b.served
	ok := p != nil && kad.SameBuddy(id, b.servedID)
	served := b.servedID
	// A requester that sends the ID in both byte orders means one request.
	if ok && len(payload) >= 16 {
		key := string(payload[16:])
		if time.Since(b.relayed[key]) < callbackRepeat {
			ok = false
		} else {
			if b.relayed == nil || len(b.relayed) > 1000 {
				b.relayed = map[string]time.Time{}
			}
			b.relayed[key] = time.Now()
		}
	}
	b.mu.Unlock()
	if ok && len(payload) >= 16 {
		// Pass the ID on in the form the client itself gave us: it checks it.
		p.send(ed2k.ProtoEmule, opCallback, append(append([]byte{}, served[:]...), payload[16:]...))
	}
}

// onBuddyCallback: our buddy tells us that someone wants one of our files.
// We connect to them; they ask for the file on that connection.
func (p *peer) onBuddyCallback(data []byte) {
	e := p.e
	node := e.kadNode()
	b := &e.buddies
	b.mu.Lock()
	fromBuddy := b.link == p
	now := time.Now()
	for len(b.answers) > 0 && now.Sub(b.answers[0]) > time.Minute {
		b.answers = b.answers[1:]
	}
	room := len(b.answers) < callbacksPerMin
	b.mu.Unlock()
	if !fromBuddy || !room || node == nil {
		return
	}
	file, addr, ok := node.ParseCallback(data)
	if !ok {
		return
	}
	e.mu.Lock()
	_, downloading := e.downloads[file]
	e.mu.Unlock()
	if !downloading && e.lookupOffered(file) == nil {
		return
	}
	b.mu.Lock()
	again := time.Since(b.called[addr]) < callbackRepeat
	if !again {
		if b.called == nil || len(b.called) > 1000 {
			b.called = map[string]time.Time{}
		}
		b.called[addr] = now
		b.answers = append(b.answers, now)
	}
	b.mu.Unlock()
	if again { // the same request twice: one connection is what the peer expects
		return
	}
	p.debugf("callback through the buddy: connecting to %s", addr)
	go e.answerCallback(addr, 0, ed2k.Hash{})
}

// addKadFirewalled records a source that sits behind a firewall and can
// only be reached through its buddy.
func (e *Engine) addKadFirewalled(d *Download, s kad.Source) {
	at := s.BuddyIP
	if s.Direct {
		at = s.IP
	}
	ip := net.ParseIP(at)
	if ip == nil || e.ipf.Blocked(ip) || s.UserHash == (ed2k.Hash{}) {
		return
	}
	e.mu.Lock()
	own := e.set.UserHash
	e.mu.Unlock()
	if s.UserHash == own {
		return
	}
	key := "kad:" + hex.EncodeToString(s.UserHash[:])
	var buddy *kadBuddy
	var direct *net.UDPAddr
	if s.Direct {
		direct = &net.UDPAddr{IP: ip.To4(), Port: int(s.UDP)}
	} else {
		buddy = &kadBuddy{ip: s.BuddyIP, port: s.BuddyPort, id: s.BuddyID}
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if old, ok := d.sources[key]; ok {
		old.buddy, old.direct, old.crypt = buddy, direct, s.Crypt // it may have changed buddy
	} else if len(d.sources) < 500 {
		d.sources[key] = &source{addr: key, origin: "kad", state: srcNew, crypt: s.Crypt, userHash: s.UserHash, buddy: buddy, direct: direct}
	}
}

// requestKadCallback asks the buddy of a firewalled source to send the
// source our way.
func (e *Engine) requestKadCallback(d *Download, hash ed2k.Hash, buddy kadBuddy) {
	node := e.kadNode()
	if node == nil {
		return
	}
	b := &e.buddies
	b.mu.Lock()
	if b.wanted == nil {
		b.wanted = map[ed2k.Hash]ed2k.Hash{}
	}
	b.wanted[hash] = d.Hash
	b.mu.Unlock()
	node.RequestCallback(kad.Source{BuddyIP: buddy.ip, BuddyPort: buddy.port, BuddyID: buddy.id}, d.Hash)
}

// attachKadCallback links an incoming peer to the download we asked its
// buddy about.
func (p *peer) attachKadCallback() {
	e := p.e
	b := &e.buddies
	b.mu.Lock()
	file, ok := b.wanted[p.userHash]
	delete(b.wanted, p.userHash)
	b.mu.Unlock()
	if !ok {
		return
	}
	e.mu.Lock()
	d := e.downloads[file]
	e.mu.Unlock()
	if d == nil {
		return
	}
	d.mu.Lock()
	src := d.sources["kad:"+hex.EncodeToString(p.userHash[:])]
	if src != nil && !src.busy && !d.Paused && !d.finished {
		src.busy, src.fails = true, 0
		p.dl, p.src = d, src
	}
	d.mu.Unlock()
}

// canBeCalled says whether other clients can open connections to us, which
// a callback needs.
func (e *Engine) canBeCalled() bool {
	e.mu.Lock()
	high := e.srvState.Connected && e.srvState.HighID
	e.mu.Unlock()
	if high {
		return true
	}
	node := e.kadNode()
	return node != nil && node.Connected() && !node.Firewalled()
}
