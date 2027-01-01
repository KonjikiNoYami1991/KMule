package kad

import (
	"crypto/md5"
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"sort"
	"sync"
	"time"

	"kmule/internal/ed2k"
)

const (
	bucketSize     = 10
	maxPerSubnet   = 10 // contacts from one /24 in the whole table
	trackFor       = 3 * time.Minute
	contactTimeout = 2 * time.Hour // a contact not heard from for this long is asked again
	maxFails       = 2
	buddyAfter     = 45 * time.Second // how long a firewall check may take before we believe "firewalled"
	buddyEvery     = 5 * time.Minute  // between searches while we have no buddy
)

// Config is what the node needs from its owner.
type Config struct {
	UserHash ed2k.Hash
	TCPPort  int
	UDPPort  int
	BindIP   string      // empty for all addresses
	AllowLAN bool        // accept contacts and sources with private addresses (tests, LAN use)
	Crypt    func() byte // our crypt options for sources we publish
	Logf     func(string, ...any)
	Debug    bool
	Probe    func(addr string) bool // can a TCP connection be opened to addr?
	// UDPCheck opens a TCP connection to a node and asks it, with request,
	// to test our UDP port.
	UDPCheck func(ip string, tcp uint16, request []byte)
	Blocked  func(ip net.IP) bool // the IP filter, or nil
	Allowed  func() bool          // may packets be sent and read right now? nil = always

	// Buddies: an open node that passes connection requests on to a node
	// behind a firewall, over a TCP link the firewalled node keeps open.
	NoBuddy     func() bool                                                      // true when we must not look for a buddy
	BuddyFound  func(ip string, tcp, udp uint16, userHash ed2k.Hash, crypt byte) // a node agreed to be our buddy
	BuddyWanted func(ip string, tcp uint16, userHash ed2k.Hash, buddyID ID) bool // a firewalled node asks us to be its buddy
	Relay       func(buddyID ID, payload []byte)                                 // a callback request for the node we serve

	// ClientUDP gets the packets that clients, not Kad nodes, send to the
	// socket: the two share the port.
	ClientUDP func(addr *net.UDPAddr, opcode byte, data []byte)
	StateDir  string
}

type contact struct {
	ID       ID
	IP       net.IP
	UDP, TCP uint16
	Version  byte
	udpKey   uint32 // verify key the contact gave us, echoed back to it
	verified bool   // it answered one of our requests
	lastSeen time.Time
	asked    time.Time
	fails    int
}

func (c *contact) addr() *net.UDPAddr { return &net.UDPAddr{IP: c.IP, Port: int(c.UDP)} }

// Node is a running Kad node.
type Node struct {
	cfg    Config
	id     ID
	secret [8]byte
	conn   *net.UDPConn

	mu       sync.Mutex
	buckets  [129][]*contact
	byIP     map[string]*contact
	subnets  map[string]int
	tracked  map[string]time.Time // "ip/opcode" of requests we sent
	lookups  map[ID][]*lookup
	searches map[ID][]*func(answer ID, tags []Tag)
	flood    map[string]int
	extIP    net.IP
	fwAcks   int
	fwNeed   int // acks that show our TCP port is open: two, or one on a tiny network
	fwAsked  time.Time
	fwOpen   bool // result of the last finished check: our TCP port is reachable
	buddyIP  net.IP
	buddyUDP uint16
	buddyAsk time.Time            // when we last looked for a buddy
	udpOpen  bool                 // the last UDP firewall test reached our UDP port
	udpGot   bool                 // the running test got an answer
	udpRound time.Time            // when the running or last test started
	udpAsked map[string]time.Time // nodes asked for a test packet
	stores   map[ID]int           // publish answers per target

	index *index
	stop  chan struct{}
}

// Status is a summary for the interface.
type Status struct {
	Running    bool   `json:"running"`
	Contacts   int    `json:"contacts"`
	Verified   int    `json:"verified"`
	Firewalled bool   `json:"firewalled"`
	Buddy      string `json:"buddy"`    // the node that relays callbacks to us while we are firewalled
	UDPOpen    bool   `json:"udp_open"` // firewalled, but clients can call back over UDP
	// UDP is what the UDP firewall test says about the Kad port: "open"
	// when a node that did not know us reached it, "unconfirmed" when a
	// test ended without such an answer, "unknown" before the first test.
	UDP        string `json:"udp"`
	ExternalIP string `json:"external_ip"`
	Indexed    int    `json:"indexed"`
}

type savedState struct {
	ID       ID
	Contacts []savedContact
}

type savedContact struct {
	ID       ID
	IP       string
	UDP, TCP uint16
	Version  byte
}

// New opens the UDP port. The node's own ID is kept in the state folder.
func New(cfg Config) (*Node, error) {
	n := &Node{cfg: cfg, byIP: map[string]*contact{}, subnets: map[string]int{}, tracked: map[string]time.Time{}, udpAsked: map[string]time.Time{},
		lookups: map[ID][]*lookup{}, searches: map[ID][]*func(ID, []Tag){}, flood: map[string]int{}, stores: map[ID]int{},
		index: newIndex(), stop: make(chan struct{}), fwNeed: 2}
	rand.Read(n.secret[:])
	var st savedState
	if b, err := os.ReadFile(n.statePath()); err == nil {
		json.Unmarshal(b, &st)
	}
	fresh := st.ID.IsZero()
	if fresh {
		rand.Read(st.ID[:])
	}
	n.id = st.ID
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.ParseIP(cfg.BindIP), Port: cfg.UDPPort})
	if err != nil {
		return nil, fmt.Errorf("cannot listen on UDP port %d: %w", cfg.UDPPort, err)
	}
	n.conn = conn
	for _, c := range st.Contacts {
		if ip := net.ParseIP(c.IP).To4(); ip != nil {
			n.add(&contact{ID: c.ID, IP: ip, UDP: c.UDP, TCP: c.TCP, Version: c.Version}, false)
		}
	}
	if fresh {
		n.save()
	}
	go n.readLoop()
	go n.maintain()
	return n, nil
}

func (n *Node) statePath() string { return n.cfg.StateDir + "/kad.json" }

// Stop closes the socket and saves the contacts.
func (n *Node) Stop() {
	close(n.stop)
	n.conn.Close()
	n.save()
}

func (n *Node) save() {
	n.mu.Lock()
	st := savedState{ID: n.id}
	for _, c := range n.all() {
		if c.verified && len(st.Contacts) < 300 {
			st.Contacts = append(st.Contacts, savedContact{c.ID, c.IP.String(), c.UDP, c.TCP, c.Version})
		}
	}
	n.mu.Unlock()
	b, _ := json.Marshal(st)
	tmp := n.statePath() + ".tmp"
	if os.WriteFile(tmp, b, 0o600) == nil {
		os.Rename(tmp, n.statePath())
	}
}

func (n *Node) logf(format string, args ...any) {
	if n.cfg.Logf != nil {
		n.cfg.Logf(format, args...)
	}
}

func (n *Node) debugf(format string, args ...any) {
	if n.cfg.Debug {
		n.logf("kad: "+format, args...)
	}
}

// Status reports the state of the node.
func (n *Node) Status() Status {
	n.mu.Lock()
	defer n.mu.Unlock()
	s := Status{Running: true, Firewalled: !n.fwOpen, UDPOpen: !n.fwOpen && n.udpOpen, Indexed: n.index.size(), UDP: "unknown"}
	switch {
	case n.udpOpen:
		s.UDP = "open"
	case !n.udpRound.IsZero() && time.Since(n.udpRound) > udpTestWait:
		s.UDP = "unconfirmed"
	}
	if n.buddyIP != nil {
		s.Buddy = n.buddyIP.String()
	}
	if n.extIP != nil {
		s.ExternalIP = n.extIP.String()
	}
	for _, c := range n.all() {
		s.Contacts++
		if c.verified {
			s.Verified++
		}
	}
	return s
}

// Firewalled says whether other nodes failed to reach our TCP port.
func (n *Node) Firewalled() bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	return !n.fwOpen
}

// Connected says whether the node knows contacts that answer.
func (n *Node) Connected() bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	for _, c := range n.all() {
		if c.verified {
			return true
		}
	}
	return false
}

// --- contacts ---

func (n *Node) all() []*contact {
	var out []*contact
	for _, b := range n.buckets {
		out = append(out, b...)
	}
	return out
}

func (n *Node) goodIP(ip net.IP) bool {
	if ip == nil || ip.IsUnspecified() || ip.IsMulticast() || ip[0] == 0 || ip.Equal(net.IPv4bcast) {
		return false
	}
	if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() {
		return n.cfg.AllowLAN
	}
	return n.cfg.Blocked == nil || !n.cfg.Blocked(ip)
}

func subnetOf(ip net.IP) string { return string(ip[:3]) }

// add puts a contact in the table or refreshes the one already there. It
// returns the stored contact, or nil when the contact is not acceptable.
// The caller must not hold n.mu when locked is false.
func (n *Node) add(c *contact, heard bool) *contact {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.addLocked(c, heard)
}

func (n *Node) addLocked(c *contact, heard bool) *contact {
	if c.ID == n.id || c.ID.IsZero() || c.UDP == 0 || c.Version < 2 || !n.goodIP(c.IP) {
		return nil
	}
	now := time.Now()
	if old := n.byIP[c.IP.String()]; old != nil {
		if old.ID != c.ID {
			if !heard {
				return nil // hearsay does not replace a contact we know
			}
			n.removeLocked(old)
		} else {
			if heard {
				old.UDP, old.TCP, old.Version, old.lastSeen, old.fails = c.UDP, c.TCP, c.Version, now, 0
				if c.udpKey != 0 {
					old.udpKey = c.udpKey
				}
			}
			return old
		}
	}
	b := bucketOf(distance(n.id, c.ID))
	if len(n.buckets[b]) >= bucketSize || n.subnets[subnetOf(c.IP)] >= maxPerSubnet && !n.cfg.AllowLAN {
		return nil
	}
	for _, o := range n.buckets[b] {
		if o.ID == c.ID {
			return nil // same ID from another address: keep the first
		}
	}
	if heard {
		c.lastSeen = now
	}
	n.buckets[b] = append(n.buckets[b], c)
	n.byIP[c.IP.String()] = c
	n.subnets[subnetOf(c.IP)]++
	return c
}

func (n *Node) removeLocked(c *contact) {
	b := bucketOf(distance(n.id, c.ID))
	for i, o := range n.buckets[b] {
		if o == c {
			n.buckets[b] = append(n.buckets[b][:i], n.buckets[b][i+1:]...)
			delete(n.byIP, c.IP.String())
			n.subnets[subnetOf(c.IP)]--
			return
		}
	}
}

// closest returns up to max contacts nearest to target.
func (n *Node) closest(target ID, max int, verifiedOnly bool, skip net.IP) []*contact {
	n.mu.Lock()
	var list []*contact
	for _, c := range n.all() {
		if (c.verified || !verifiedOnly) && !c.IP.Equal(skip) {
			list = append(list, c)
		}
	}
	n.mu.Unlock()
	sort.Slice(list, func(i, j int) bool {
		return closer(distance(list[i].ID, target), distance(list[j].ID, target))
	})
	if len(list) > max {
		list = list[:max]
	}
	return list
}

// --- sending ---

// verifyKey is the key we hand to the node at ip. It comes back in its
// packets, which shows that the node really receives what we send there.
func (n *Node) verifyKey(ip net.IP) uint32 {
	sum := md5.Sum(append(n.secret[:], ip.To4()...))
	v := binary.LittleEndian.Uint32(sum[:4]) ^ binary.LittleEndian.Uint32(sum[4:8])
	return v%0xFFFFFFFE + 1
}

// send writes one packet. target is the receiver's Kad ID when it is known
// and the receiver understands obfuscation; key is the verify key it gave
// us. With neither, the packet goes out plain.
func (n *Node) send(addr *net.UDPAddr, opcode byte, data []byte, target ID, key uint32) {
	if n.cfg.Allowed != nil && !n.cfg.Allowed() {
		return
	}
	packet := append([]byte{protoKad, opcode}, data...)
	if !target.IsZero() || key != 0 {
		packet = encrypt(packet, target, key, n.verifyKey(addr.IP))
	}
	n.mu.Lock()
	n.tracked[fmt.Sprintf("%s/%d", addr.IP, opcode)] = time.Now()
	n.mu.Unlock()
	n.debugf("send opcode %02x to %s (%d bytes)", opcode, addr, len(data))
	n.conn.WriteToUDP(packet, addr)
}

func (n *Node) sendTo(c *contact, opcode byte, data []byte) {
	var target ID
	if c.Version >= 6 {
		target = c.ID
	}
	n.send(c.addr(), opcode, data, target, c.udpKey)
}

// asked says whether we sent the request that an answer belongs to.
func (n *Node) asked(ip net.IP, opcode byte) bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	t, ok := n.tracked[fmt.Sprintf("%s/%d", ip, opcode)]
	return ok && time.Since(t) < trackFor
}

// details is the body of a hello: who we are.
func (n *Node) details() []byte {
	var w ed2k.Writer
	w.Write(n.id[:])
	w.U16(uint16(n.cfg.TCPPort))
	w.U8(version)
	if n.Firewalled() {
		writeTags(&w, []Tag{intTag(tagMiscOpts, 0x02)}) // our TCP port is not reachable
	} else {
		w.U8(0)
	}
	return w.Bytes()
}

// Bootstrap asks nodes known only by address for contacts.
func (n *Node) Bootstrap(addrs []string) {
	for _, a := range addrs {
		if ua, err := net.ResolveUDPAddr("udp4", a); err == nil && ua.IP.To4() != nil {
			ua.IP = ua.IP.To4()
			n.send(ua, opBootstrapReq, nil, ID{}, 0)
		}
	}
}

// AddNodesDat loads contacts from the contents of a nodes.dat file.
func (n *Node) AddNodesDat(b []byte) int {
	r := ed2k.NewReader(b)
	count := r.U32()
	format := uint32(0)
	if count == 0 {
		format = r.U32()
		if format == 3 {
			if r.U32() != 1 { // only the bootstrap edition differs
				format = 2
			}
		}
		count = r.U32()
	}
	added := 0
	for i := uint32(0); i < count && r.Err == nil && i < 5000; i++ {
		var c contact
		copy(c.ID[:], r.Bytes(16))
		c.IP = getIP(r)
		c.UDP, c.TCP = r.U16(), r.U16()
		c.Version = r.U8()
		switch format {
		case 0:
			c.Version = 0 // the old format has a type here, and only Kad1 nodes
		case 2:
			r.Bytes(9) // verify key and whether the contact was verified
		}
		if r.Err == nil && n.add(&c, false) != nil {
			added++
		}
	}
	return added
}

// --- upkeep ---

func (n *Node) maintain() {
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for i := 1; ; i++ {
		select {
		case <-n.stop:
			return
		case <-tick.C:
		}
		n.mu.Lock()
		n.flood = map[string]int{}
		if i%60 == 0 {
			for k, t := range n.tracked {
				if time.Since(t) > trackFor {
					delete(n.tracked, k)
				}
			}
		}
		// Say hello to a few contacts that are new or have been quiet.
		var hello []*contact
		verified := 0
		for _, c := range n.all() {
			if c.verified {
				verified++
			}
			due := (!c.verified || time.Since(c.lastSeen) > contactTimeout) && time.Since(c.asked) > 30*time.Second
			if due && c.fails >= maxFails {
				n.removeLocked(c)
			} else if due && len(hello) < 5 {
				if !c.asked.IsZero() {
					c.fails++
				}
				c.asked = time.Now()
				hello = append(hello, c)
			}
		}
		// Ask sooner while the answer is still "firewalled": the first nodes may not have replied.
		again := time.Hour
		if !n.fwOpen {
			again = 5 * time.Minute
		}
		checkFW := verified >= 1 && time.Since(n.fwAsked) > again
		if checkFW {
			if !n.fwAsked.IsZero() && n.fwAcks < n.fwNeed {
				n.fwOpen = false // the round that just ended brought too few acks
			}
			n.fwAsked, n.fwAcks = time.Now(), 0
		}
		// Firewalled for a while and without a buddy: look for one.
		// Firewalled: see whether at least the UDP port is open. The result
		// of a test replaces the old one only when the test is over.
		every := 10 * time.Minute
		if n.udpOpen {
			every = time.Hour
		}
		if !n.udpRound.IsZero() && time.Since(n.udpRound) > udpTestWait && n.udpOpen && !n.udpGot {
			n.udpOpen = false
			n.logf("Kad: the UDP port is no longer reachable")
		}
		// The test also runs with an open TCP port: Kad itself lives on UDP,
		// and a closed UDP port is worth knowing about.
		testUDP := !checkFW && verified >= 1 && !n.fwAsked.IsZero() &&
			time.Since(n.fwAsked) > udpTestAfter && time.Since(n.udpRound) > every
		if testUDP {
			n.udpRound, n.udpGot = time.Now(), false
			for ip, at := range n.udpAsked {
				if time.Since(at) > 2*time.Minute {
					delete(n.udpAsked, ip)
				}
			}
		}
		findBuddy := !checkFW && !n.fwOpen && !n.udpOpen && n.buddyIP == nil && verified >= 1 && !n.fwAsked.IsZero() &&
			time.Since(n.fwAsked) > buddyAfter && time.Since(n.buddyAsk) > buddyEvery &&
			n.cfg.BuddyFound != nil && (n.cfg.NoBuddy == nil || !n.cfg.NoBuddy())
		if findBuddy {
			n.buddyAsk = time.Now()
		}
		n.mu.Unlock()
		if findBuddy {
			go n.findBuddy()
		}
		if testUDP {
			go n.testUDP() // it walks the network first
		}
		body := n.details()
		for _, c := range hello {
			n.sendTo(c, opHelloReq, body)
		}
		if checkFW {
			n.checkFirewall()
		}
		if i%10 == 0 {
			n.index.expire()
		}
		if i%900 == 0 {
			n.save()
		}
		small := i%60 == 0 && verified < 20 && verified > 0 // few contacts: keep looking
		if i == 20 || i%3600 == 0 || small {                // learn the neighbourhood, then refresh it
			go n.lookup(n.id, findNode, nil)
			var random ID
			rand.Read(random[:])
			go n.lookup(random, findNode, nil)
		}
	}
}

// checkFirewall asks a few nodes to connect to our TCP port.
func (n *Node) checkFirewall() {
	var w ed2k.Writer
	w.U16(uint16(n.cfg.TCPPort))
	me := FromHash(n.cfg.UserHash) // the user hash travels in Kad order here
	w.Write(me[:])
	w.U8(n.cfg.Crypt())
	var random ID
	rand.Read(random[:])
	list := n.closest(random, 4, true, nil)
	n.mu.Lock()
	n.fwNeed = max(1, min(2, len(list)))
	n.mu.Unlock()
	for _, c := range list {
		if c.Version >= 7 {
			n.sendTo(c, opFirewalled2, w.Bytes())
		} else {
			n.sendTo(c, opFirewalledReq, w.Bytes()[:2])
		}
	}
}

// TCPAck records that a node reached our TCP port during a firewall check
// and said so on that connection, as newer clients do.
func (n *Node) TCPAck(ip string) {
	if parsed := net.ParseIP(ip).To4(); parsed != nil && (n.asked(parsed, opFirewalled2) || n.asked(parsed, opFirewalledReq)) {
		n.fwAck()
	}
}

// fwAck counts one proof that our TCP port is reachable.
func (n *Node) fwAck() {
	n.mu.Lock()
	n.fwAcks++
	if n.fwAcks >= n.fwNeed {
		n.fwOpen = true
	}
	n.mu.Unlock()
}

// SendClient sends a client packet (emule protocol) from the Kad socket.
// It is obfuscated when the peer's user hash is given and our public
// address is known, which the key needs.
func (n *Node) SendClient(addr *net.UDPAddr, opcode byte, data []byte, peer ed2k.Hash) {
	if n.cfg.Allowed != nil && !n.cfg.Allowed() {
		return
	}
	packet := append([]byte{protoClient, opcode}, data...)
	n.mu.Lock()
	own := n.extIP
	n.mu.Unlock()
	if peer != (ed2k.Hash{}) && own != nil {
		packet = encryptClient(packet, peer, own)
	}
	n.debugf("send client opcode %02x to %s (%d bytes)", opcode, addr, len(data))
	n.conn.WriteToUDP(packet, addr)
}
