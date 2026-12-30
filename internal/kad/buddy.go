package kad

import (
	"encoding/hex"
	"net"
	"strings"

	"kmule/internal/ed2k"
)

// A node whose TCP port cannot be reached asks an open node to be its
// "buddy". It keeps a TCP connection to the buddy open and publishes its
// files with the buddy's address. Whoever wants one of those files asks
// the buddy, the buddy passes the request down the TCP link, and the
// firewalled node connects out to the requester.

// BuddyID is the ID we look for a buddy under: our own, with every bit
// flipped. Buddies and requesters use it to tell which client is meant.
func (n *Node) BuddyID() ID { return flip(n.id) }

func flip(id ID) ID {
	for i := range id {
		id[i] ^= 0xFF
	}
	return id
}

// SameBuddy says whether a buddy ID in a callback request means want. aMule
// 3.2.0 sends the ID with the bytes of each word reversed, so both forms
// are taken as the same client.
func SameBuddy(got, want ID) bool { return got == want || ID(swap4(got)) == want }

// findBuddy asks the nodes closest to our buddy ID whether one of them
// will be our buddy. The answers arrive in onFindBuddyRes.
func (n *Node) findBuddy() {
	target := n.BuddyID()
	me := FromHash(n.cfg.UserHash)
	var w ed2k.Writer
	w.Write(target[:])
	w.Write(me[:])
	w.U16(uint16(n.cfg.TCPPort))
	asked := n.lookup(target, findNode, func(c *contact) {
		n.sendTo(c, opFindBuddyReq, w.Bytes())
	})
	n.debugf("buddy search: %d nodes asked", asked)
}

// SetBuddy records the buddy the engine is connected to, or forgets it
// when ip is empty. Sources are published with this address.
func (n *Node) SetBuddy(ip string, udp uint16) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.buddyIP, n.buddyUDP = net.ParseIP(ip).To4(), udp
	if n.buddyIP == nil {
		n.buddyAsk = n.buddyAsk.Add(-buddyEvery) // lost: look again at once
	}
}

func (n *Node) buddy() (net.IP, uint16) {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.buddyIP, n.buddyUDP
}

// onFindBuddyReq: a firewalled node asks us to be its buddy.
func (n *Node) onFindBuddyReq(addr *net.UDPAddr, r *ed2k.Reader, reply func(byte, []byte)) {
	var buddyID, user ID
	copy(buddyID[:], r.Bytes(16))
	copy(user[:], r.Bytes(16))
	tcp := r.U16()
	if r.Err != nil || tcp == 0 || n.Firewalled() || n.cfg.BuddyWanted == nil || !n.goodIP(addr.IP) {
		return
	}
	if !n.cfg.BuddyWanted(addr.IP.String(), tcp, user.Hash(), buddyID) {
		return
	}
	me := FromHash(n.cfg.UserHash)
	var w ed2k.Writer
	w.Write(buddyID[:])
	w.Write(me[:])
	w.U16(uint16(n.cfg.TCPPort))
	w.U8(n.cfg.Crypt())
	reply(opFindBuddyRes, w.Bytes())
}

// onFindBuddyRes: a node agreed to be our buddy. The engine opens the
// TCP link and reports back with SetBuddy.
func (n *Node) onFindBuddyRes(addr *net.UDPAddr, r *ed2k.Reader) {
	if !n.asked(addr.IP, opFindBuddyReq) {
		return
	}
	var check, user ID
	copy(check[:], r.Bytes(16))
	copy(user[:], r.Bytes(16))
	tcp := r.U16()
	if r.Err != nil || tcp == 0 || flip(check) != n.id || !n.goodIP(addr.IP) {
		return
	}
	var crypt byte
	if r.Len() > 0 {
		crypt = r.U8() & 0x07
	}
	if ip, _ := n.buddy(); ip != nil || !n.Firewalled() || n.cfg.BuddyFound == nil {
		return
	}
	n.cfg.BuddyFound(addr.IP.String(), tcp, uint16(addr.Port), user.Hash(), crypt)
}

// onCallbackReq: someone wants the node we are the buddy of to connect to
// them. The engine checks the ID and passes the request down the link.
func (n *Node) onCallbackReq(addr *net.UDPAddr, r *ed2k.Reader) {
	var check, file ID
	copy(check[:], r.Bytes(16))
	copy(file[:], r.Bytes(16))
	tcp := r.U16()
	if r.Err != nil || tcp == 0 || n.cfg.Relay == nil || !n.goodIP(addr.IP) {
		return
	}
	var w ed2k.Writer
	w.Write(check[:])
	w.Write(file[:])
	putIP(&w, addr.IP)
	w.U16(tcp)
	n.cfg.Relay(check, w.Bytes())
}

// ParseCallback reads a callback request that our buddy passed on: which
// file is wanted and who to connect to. ok is false when the request is
// not meant for us.
func (n *Node) ParseCallback(data []byte) (file ed2k.Hash, addr string, ok bool) {
	r := ed2k.NewReader(data)
	var check, f ID
	copy(check[:], r.Bytes(16))
	copy(f[:], r.Bytes(16))
	ip := getIP(r)
	tcp := r.U16()
	if r.Err != nil || tcp == 0 || !SameBuddy(check, n.BuddyID()) || !n.goodIP(ip) {
		return file, "", false
	}
	return f.Hash(), net.JoinHostPort(ip.String(), itoa(int(tcp))), true
}

// RequestCallback asks the buddy of a firewalled source to tell the source
// to connect to us for file. It goes out plain: nothing tells us whether
// the buddy understands obfuscated packets.
func (n *Node) RequestCallback(s Source, file ed2k.Hash) {
	ip := net.ParseIP(s.BuddyIP).To4()
	if !n.goodIP(ip) || s.BuddyPort == 0 {
		return
	}
	f := FromHash(file)
	// The source checks the ID and drops what does not match. eMule and
	// aMule 3.2.0 write it in different byte orders in what they publish, and
	// nothing tells us which one this source is: send both, one will fit.
	for _, id := range []ID{s.BuddyID, ID(swap4(s.BuddyID))} {
		var w ed2k.Writer
		w.Write(id[:])
		w.Write(f[:])
		w.U16(uint16(n.cfg.TCPPort))
		n.send(&net.UDPAddr{IP: ip, Port: int(s.BuddyPort)}, opCallbackReq, w.Bytes(), ID{}, 0)
	}
}

// buddyTags are the tags a firewalled node adds when it publishes a file.
func (n *Node) buddyTags() []Tag {
	ip, udp := n.buddy()
	if ip == nil {
		return nil
	}
	h := n.BuddyID().Hash()
	// The buddy's address travels in eD2K byte order, unlike the source's own.
	num := uint64(ip[0]) | uint64(ip[1])<<8 | uint64(ip[2])<<16 | uint64(ip[3])<<24
	return []Tag{intTag(tagServerIP, num), intTag(tagServerPort, uint64(udp)), strTag(tagBuddyHash, strings.ToUpper(hex.EncodeToString(h[:])))}
}

// readBuddy fills in the buddy of a firewalled source from its tags.
func readBuddy(tags []Tag, s *Source) bool {
	num, port := tagInt(tags, tagServerIP), tagInt(tags, tagServerPort)
	raw, err := hex.DecodeString(tagStr(tags, tagBuddyHash))
	if num == 0 || port == 0 || port > 65535 || err != nil || len(raw) != 16 {
		return false
	}
	s.BuddyIP = net.IPv4(byte(num), byte(num>>8), byte(num>>16), byte(num>>24)).String()
	s.BuddyPort = uint16(port)
	s.BuddyID = FromHash(ed2k.Hash(raw))
	s.Firewalled = true
	return true
}
