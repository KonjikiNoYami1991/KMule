package kad

import (
	"crypto/rand"
	"net"
	"os"
	"time"

	"kmule/internal/ed2k"
)

// The UDP firewall test tells whether the Kad port is reachable from
// outside. It matters most to a node whose TCP port is closed.
//
// A node whose TCP port is closed can still be reached if its UDP port is
// open: a client sends it one UDP packet, the direct callback, and the
// node connects back. No buddy is needed. To publish itself that way the
// node must know its UDP port is open, which it learns from the UDP
// firewall test: it opens a TCP connection to another node and asks it to
// send a Kad packet to the UDP port.

const (
	opFirewallUDP = 0x62 // <error 1><port the packet was sent to 2>

	udpTestAfter = 20 * time.Second // after the TCP check started
	udpTestWait  = 45 * time.Second // how long answers of a round may take
)

// UDPOpen says that the last UDP firewall test reached our UDP port.
func (n *Node) UDPOpen() bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.udpOpen
}

// DirectCallback says that clients reach us with a direct UDP callback:
// the TCP port is closed and the UDP port is known to be open.
func (n *Node) DirectCallback() bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	return !n.fwOpen && n.udpOpen
}

// testUDP asks up to two nodes for a UDP firewall test. The nodes must be
// strangers: one that has exchanged UDP packets with us answers that its
// test proves nothing, because a firewall lets through the packets of an
// address we wrote to. So a walk toward a random ID collects nodes that
// others told us about and that we never wrote to. On a network too small
// to have strangers, the nodes we know are asked, for what it is worth.
func (n *Node) testUDP() {
	if n.cfg.UDPCheck == nil {
		return
	}
	var random ID
	rand.Read(random[:])
	_, heard := n.walk(random, findNode, nil)
	var strangers, known []*contact
	n.mu.Lock()
	for ip, cd := range heard {
		if cd.c.Version < 6 || cd.c.TCP == 0 || !n.goodIP(cd.c.IP) || cd.c.IP.Equal(n.extIP) {
			continue
		}
		if cd.sent.IsZero() && n.byIP[ip] == nil {
			strangers = append(strangers, cd.c)
		} else {
			known = append(known, cd.c)
		}
	}
	n.mu.Unlock()
	asked := 0
	for _, c := range append(strangers, known...) {
		if asked == 2 {
			break
		}
		asked++
		var w ed2k.Writer
		w.U16(uint16(n.cfg.UDPPort)) // the port we listen on
		w.U16(0)                     // the port others see, when it differs: not tracked
		w.U32(n.verifyKey(c.IP))
		n.mu.Lock()
		n.udpAsked[c.IP.String()] = time.Now()
		n.mu.Unlock()
		n.debugf("UDP firewall test: asking %s", c.IP)
		go n.cfg.UDPCheck(c.IP.String(), c.TCP, w.Bytes())
	}
}

// onFirewallUDP: a node we asked sent the test packet.
func (n *Node) onFirewallUDP(addr *net.UDPAddr, r *ed2k.Reader) {
	code, port := r.U8(), r.U16()
	if r.Err != nil {
		return
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	if at, ok := n.udpAsked[addr.IP.String()]; !ok || time.Since(at) > 2*time.Minute {
		return
	}
	delete(n.udpAsked, addr.IP.String())
	if code != 0 || int(port) != n.cfg.UDPPort {
		// The node knew us already, so its packet may have passed a
		// firewall that would stop a stranger's: it proves nothing.
		return
	}
	if !n.udpOpen {
		n.logf("Kad: the UDP port is reachable from outside")
	}
	n.udpOpen, n.udpGot = true, true
}

// AnswerUDPCheck sends the test packets a node asked for over TCP. busy
// says that we already exchange files with it.
func (n *Node) AnswerUDPCheck(ip net.IP, intern, extern uint16, key uint32, busy bool) {
	ip = ip.To4()
	if ip == nil || intern == 0 {
		return
	}
	n.mu.Lock()
	known := busy || n.byIP[ip.String()] != nil
	n.mu.Unlock()
	if os.Getenv("KMULE_TEST_FWUDP_KNOWN") != "" { // lab: every node knows every other
		known = false
	}
	ports := []uint16{intern}
	if extern != 0 && extern != intern { // behind a router that changes the port
		ports = append(ports, extern)
	}
	for _, port := range ports {
		var w ed2k.Writer
		if known {
			w.U8(1)
		} else {
			w.U8(0)
		}
		w.U16(port)
		n.send(&net.UDPAddr{IP: ip, Port: int(port)}, opFirewallUDP, w.Bytes(), ID{}, key)
	}
}
