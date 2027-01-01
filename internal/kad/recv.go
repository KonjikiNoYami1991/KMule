package kad

import (
	"net"
	"slices"
	"strings"
	"time"

	"kmule/internal/ed2k"
)

const floodLimit = 40 // packets a second from one address

func (n *Node) readLoop() {
	buf := make([]byte, 16*1024)
	for {
		size, addr, err := n.conn.ReadFromUDP(buf)
		if err != nil {
			select {
			case <-n.stop:
				return
			default:
				continue
			}
		}
		ip := addr.IP.To4()
		if ip == nil {
			continue
		}
		addr.IP = ip
		if n.cfg.Blocked != nil && n.cfg.Blocked(ip) || n.cfg.Allowed != nil && !n.cfg.Allowed() {
			continue
		}
		n.mu.Lock()
		n.flood[ip.String()]++
		tooMany := n.flood[ip.String()] > floodLimit
		n.mu.Unlock()
		if tooMany {
			continue
		}
		raw := append([]byte{}, buf[:size]...)
		packet, receiverKey, senderKey, ok := decrypt(raw, n.id, n.verifyKey(ip))
		if !ok {
			// Not a Kad packet: maybe one from a client, keyed by our user hash.
			if packet, ok = decryptClient(raw, n.cfg.UserHash, ip); !ok {
				continue
			}
		}
		if len(packet) >= 2 && packet[0] == protoClient {
			if n.cfg.ClientUDP != nil {
				n.debugf("received client opcode %02x from %s (%d bytes)", packet[1], addr, len(packet)-2)
				n.cfg.ClientUDP(addr, packet[1], packet[2:])
			}
			continue
		}
		opcode, data, err := unpack(packet)
		if err != nil {
			continue
		}
		n.debugf("received opcode %02x from %s (%d bytes)", opcode, addr, len(data))
		n.handle(addr, opcode, data, senderKey, receiverKey != 0 && receiverKey == n.verifyKey(ip))
	}
}

// heard notes that the contact at addr is alive.
func (n *Node) heard(addr *net.UDPAddr, senderKey uint32, proven bool) {
	n.mu.Lock()
	if c := n.byIP[addr.IP.String()]; c != nil && int(c.UDP) == addr.Port {
		c.lastSeen, c.fails, c.asked = time.Now(), 0, time.Time{}
		if senderKey != 0 {
			c.udpKey = senderKey
		}
		if proven {
			c.verified = true
		}
	}
	n.mu.Unlock()
}

// readDetails parses a hello body and stores the contact.
func (n *Node) readDetails(addr *net.UDPAddr, data []byte, senderKey uint32, proven bool) (c *contact, wantsAck bool) {
	r := ed2k.NewReader(data)
	nc := &contact{IP: addr.IP, UDP: uint16(addr.Port), udpKey: senderKey}
	copy(nc.ID[:], r.Bytes(16))
	nc.TCP = r.U16()
	nc.Version = r.U8()
	tags := readTags(r)
	if r.Err != nil {
		return nil, false
	}
	if p := tagInt(tags, tagSourceUDP); p > 0 && p < 65536 {
		nc.UDP = uint16(p)
	}
	opts := tagInt(tags, tagMiscOpts)
	wantsAck = opts&0x04 != 0 && nc.Version >= 8
	if opts&0x01 != 0 {
		return nil, wantsAck // its UDP port is firewalled: useless as a contact
	}
	c = n.add(nc, true)
	if c != nil && proven {
		n.mu.Lock()
		c.verified = true
		n.mu.Unlock()
	}
	return c, wantsAck
}

func (n *Node) handle(addr *net.UDPAddr, opcode byte, data []byte, senderKey uint32, validKey bool) {
	r := ed2k.NewReader(data)
	// An answer to a request of ours proves that the address is real.
	answerTo := map[byte]byte{opBootstrapRes: opBootstrapReq, opHelloRes: opHelloReq, opRes: opReq, opPong: opPing}
	if req, isAnswer := answerTo[opcode]; isAnswer {
		if !n.asked(addr.IP, req) {
			return
		}
		validKey = true
	}
	n.heard(addr, senderKey, validKey)
	reply := func(op byte, body []byte) { n.send(addr, op, body, ID{}, senderKey) }

	switch opcode {
	case opBootstrapReq:
		list := n.closest(n.id, 20, true, addr.IP)
		var w ed2k.Writer
		w.Write(n.id[:])
		w.U16(uint16(n.cfg.TCPPort))
		w.U8(version)
		w.U16(uint16(len(list)))
		for _, c := range list {
			writeContact(&w, c)
		}
		reply(opBootstrapRes, w.Bytes())

	case opBootstrapRes:
		c := &contact{IP: addr.IP, UDP: uint16(addr.Port), udpKey: senderKey}
		copy(c.ID[:], r.Bytes(16))
		c.TCP, c.Version = r.U16(), r.U8()
		count := int(r.U16())
		if r.Err != nil {
			return
		}
		if sc := n.add(c, true); sc != nil {
			n.mu.Lock()
			sc.verified = true
			n.mu.Unlock()
			n.sendTo(sc, opHelloReq, n.details()) // so that it knows us too
		}
		for i := 0; i < count && r.Err == nil; i++ {
			if nc := readContact(r); nc != nil {
				n.add(nc, false)
			}
		}

	case opHelloReq:
		c, _ := n.readDetails(addr, data, senderKey, validKey)
		if c == nil {
			return
		}
		var target ID
		if c.Version >= 6 {
			target = c.ID
		}
		n.send(c.addr(), opHelloRes, n.details(), target, senderKey)

	case opHelloRes:
		_, wantsAck := n.readDetails(addr, data, senderKey, true)
		if wantsAck && senderKey != 0 {
			var w ed2k.Writer
			w.Write(n.id[:])
			w.U8(0)
			reply(opHelloResAck, w.Bytes())
		}

	case opReq:
		count := int(r.U8() & 0x1F)
		var target, check ID
		copy(target[:], r.Bytes(16))
		copy(check[:], r.Bytes(16))
		if r.Err != nil || count == 0 || check != n.id {
			return
		}
		list := n.closest(target, count, true, addr.IP)
		var w ed2k.Writer
		w.Write(target[:])
		w.U8(uint8(len(list)))
		for _, c := range list {
			writeContact(&w, c)
		}
		reply(opRes, w.Bytes())

	case opRes:
		var target ID
		copy(target[:], r.Bytes(16))
		count := int(r.U8())
		var found []*contact
		for i := 0; i < count && r.Err == nil; i++ {
			if c := readContact(r); c != nil && n.goodIP(c.IP) {
				found = append(found, c)
				n.add(&contact{ID: c.ID, IP: c.IP, UDP: c.UDP, TCP: c.TCP, Version: c.Version}, false)
			}
		}
		n.mu.Lock()
		waiting := append([]*lookup{}, n.lookups[target]...)
		n.mu.Unlock()
		for _, l := range waiting {
			select {
			case l.answers <- answer{from: addr.IP, contacts: found}:
			default:
			}
		}

	case opSearchSrcReq:
		var target ID
		copy(target[:], r.Bytes(16))
		start := int(r.U16() & 0x7FFF)
		size := r.U64()
		if r.Err == nil {
			n.sendResults(reply, target, n.index.sources(target, size), start)
		}

	case opSearchKeyReq:
		var target ID
		copy(target[:], r.Bytes(16))
		start := r.U16()
		if r.Err != nil {
			return
		}
		entries := n.index.keywords(target)
		if start&0x8000 != 0 { // the names must also satisfy an expression
			expr := ed2k.ParseExpr(r)
			if expr == nil {
				return
			}
			kept := entries[:0]
			for _, e := range entries {
				if expr.MatchText(strings.ToLower(tagStr(e.tags, tagFileName))) {
					kept = append(kept, e)
				}
			}
			entries, start = kept, 0
		}
		n.sendResults(reply, target, entries, int(start&0x7FFF))

	case opSearchRes:
		r.Bytes(16) // the sender's ID
		var target ID
		copy(target[:], r.Bytes(16))
		count := int(r.U16())
		n.mu.Lock()
		cbs := slices.Clone(n.searches[target])
		n.mu.Unlock()
		if len(cbs) == 0 || !(n.asked(addr.IP, opSearchSrcReq) || n.asked(addr.IP, opSearchKeyReq)) {
			return
		}
		for i := 0; i < count && r.Err == nil; i++ {
			var id ID
			copy(id[:], r.Bytes(16))
			tags := readTags(r)
			if r.Err == nil {
				for _, cb := range cbs {
					(*cb)(id, tags)
				}
			}
		}

	case opPublishSrcReq:
		var file, source ID
		copy(file[:], r.Bytes(16))
		copy(source[:], r.Bytes(16))
		tags := readTags(r)
		if r.Err != nil || !n.mayStore(file, addr.IP) {
			return
		}
		if tagInt(tags, tagSourceType) == 0 {
			return
		}
		// The address is the one we see, never one the sender claims.
		clean := []Tag{intTag(tagSourceIP, uint64(ipNumber(addr.IP)))}
		hasUDP := false
		for _, t := range tags {
			if t.Name == tagSourceIP {
				continue
			}
			hasUDP = hasUDP || t.Name == tagSourceUDP
			clean = append(clean, t)
		}
		if !hasUDP {
			clean = append(clean, intTag(tagSourceUDP, uint64(addr.Port)))
		}
		if load, ok := n.index.addSource(file, source, clean, tagInt(tags, tagFileSize)); ok {
			var w ed2k.Writer
			w.Write(file[:])
			w.U8(load)
			reply(opPublishRes, w.Bytes())
		}

	case opPublishKeyReq:
		var key ID
		copy(key[:], r.Bytes(16))
		count := int(r.U16())
		if r.Err != nil || !n.mayStore(key, addr.IP) {
			return
		}
		load, stored := byte(0), false
		for i := 0; i < count && r.Err == nil; i++ {
			var file ID
			copy(file[:], r.Bytes(16))
			tags := readTags(r)
			if r.Err == nil && tagStr(tags, tagFileName) != "" && tagInt(tags, tagFileSize) > 0 {
				if l, ok := n.index.addKeyword(key, file, tags); ok {
					load, stored = l, true
				}
			}
		}
		if stored {
			var w ed2k.Writer
			w.Write(key[:])
			w.U8(load)
			reply(opPublishRes, w.Bytes())
		}

	case opPublishRes:
		if !n.asked(addr.IP, opPublishSrcReq) && !n.asked(addr.IP, opPublishKeyReq) {
			return
		}
		var target ID
		copy(target[:], r.Bytes(16))
		r.U8() // load
		if r.Err != nil {
			return
		}
		n.mu.Lock()
		n.stores[target]++
		n.mu.Unlock()
		if r.Len() > 0 && r.U8()&0x01 != 0 && senderKey != 0 {
			reply(opPublishResAck, nil)
		}

	case opFirewallUDP:
		n.onFirewallUDP(addr, r)

	case opFirewalledReq, opFirewalled2:
		port := r.U16()
		if r.Err != nil || port == 0 {
			return
		}
		var w ed2k.Writer
		putIP(&w, addr.IP)
		reply(opFirewalledRes, w.Bytes())
		go func() {
			if n.cfg.Probe != nil && n.cfg.Probe(net.JoinHostPort(addr.IP.String(), itoa(int(port)))) {
				reply(opFirewalledAck, nil)
			}
		}()

	case opFirewalledRes:
		if !n.asked(addr.IP, opFirewalled2) && !n.asked(addr.IP, opFirewalledReq) {
			return
		}
		if ip := getIP(r); r.Err == nil && n.goodIP(ip) {
			n.mu.Lock()
			n.extIP = ip
			n.mu.Unlock()
		}

	case opFirewalledAck:
		if n.asked(addr.IP, opFirewalled2) || n.asked(addr.IP, opFirewalledReq) {
			n.fwAck()
		}

	case opFindBuddyReq:
		n.onFindBuddyReq(addr, r, reply)

	case opFindBuddyRes:
		n.onFindBuddyRes(addr, r)

	case opCallbackReq:
		n.onCallbackReq(addr, r)

	case opPing:
		var w ed2k.Writer
		w.U16(uint16(addr.Port))
		reply(opPong, w.Bytes())
	}
}

func itoa(v int) string {
	if v == 0 {
		return "0"
	}
	var b []byte
	for ; v > 0; v /= 10 {
		b = append([]byte{byte('0' + v%10)}, b...)
	}
	return string(b)
}

// mayStore says whether we are close enough to a target to keep entries
// for it. On a private network every node may.
func (n *Node) mayStore(target ID, from net.IP) bool {
	return inTolerance(distance(n.id, target)) || n.lan(from)
}

func writeContact(w *ed2k.Writer, c *contact) {
	w.Write(c.ID[:])
	putIP(w, c.IP)
	w.U16(c.UDP)
	w.U16(c.TCP)
	w.U8(c.Version)
}

func readContact(r *ed2k.Reader) *contact {
	c := &contact{}
	copy(c.ID[:], r.Bytes(16))
	c.IP = getIP(r)
	c.UDP, c.TCP, c.Version = r.U16(), r.U16(), r.U8()
	if r.Err != nil || c.Version < 2 {
		return nil
	}
	return c
}

// sendResults answers a search with the stored entries, 50 to a packet.
func (n *Node) sendResults(reply func(byte, []byte), target ID, entries []entry, start int) {
	if start >= len(entries) {
		return
	}
	entries = entries[start:]
	if len(entries) > 300 {
		entries = entries[:300]
	}
	for len(entries) > 0 {
		batch := entries[:min(50, len(entries))]
		entries = entries[len(batch):]
		var w ed2k.Writer
		w.Write(n.id[:])
		w.Write(target[:])
		w.U16(uint16(len(batch)))
		for _, e := range batch {
			w.Write(e.id[:])
			writeTags(&w, e.tags)
		}
		reply(opSearchRes, w.Bytes())
	}
}

// lan says whether an address is on a private network that we were told
// to work with. There the few nodes present store everything.
func (n *Node) lan(ip net.IP) bool {
	return n.cfg.AllowLAN && (ip.IsPrivate() || ip.IsLoopback())
}
