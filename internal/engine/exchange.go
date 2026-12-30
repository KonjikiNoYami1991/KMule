package engine

import (
	"net"
	"strconv"
	"time"

	"kmule/internal/ed2k"
)

// Source exchange: clients that download the same file tell each other
// which sources they know. It finds sources that neither the server nor
// Kad returned, and it is how a file with a full queue everywhere still
// gathers enough sources to start.
//
// Two generations exist. The first (OP_REQUESTSOURCES) carries its version
// in the hello; the second (OP_REQUESTSOURCES2) carries it in the request.
// The answer lists, per source: ID, port, server address, and from version
// 2 the user hash, from version 4 the crypt options. From version 3 the ID
// of a High ID source is its address in network order ("hybrid").
const (
	opRequestSources  = 0x81
	opAnswerSources   = 0x82
	opRequestSources2 = 0x83
	opAnswerSources2  = 0x84

	sxVersion  = 4
	sxInterval = 40 * time.Minute // between two questions to the same source
	sxWanted   = 300              // above this many sources we stop asking
	sxMaxSent  = 500
)

// askSources asks the source on this connection for the sources it knows.
func (p *peer) askSources() {
	if p.dl == nil || p.src == nil || (!p.sx2 && p.sx1 < 2) {
		return
	}
	p.dl.mu.Lock()
	due := len(p.dl.sources) < sxWanted && time.Since(p.src.sxAsked) > sxInterval
	if due {
		p.src.sxAsked = time.Now()
	}
	p.dl.mu.Unlock()
	if !due {
		return
	}
	var w ed2k.Writer
	if p.sx1 >= 2 {
		// The first generation is preferred where the peer has it: aMule
		// 3.2.0 drops the connection on a second-generation request sent
		// on its own (it accepts it only inside a multi-packet).
		w.Hash(p.dl.Hash)
		p.send(ed2k.ProtoEmule, opRequestSources, w.Bytes())
		return
	}
	w.U8(sxVersion)
	w.U16(0) // options, reserved
	w.Hash(p.dl.Hash)
	p.send(ed2k.ProtoEmule, opRequestSources2, w.Bytes())
}

// sxEntrySize is the size of one source in an answer of the given version.
func sxEntrySize(version byte) int {
	switch {
	case version >= 4:
		return 4 + 2 + 4 + 2 + 16 + 1
	case version >= 2:
		return 4 + 2 + 4 + 2 + 16
	}
	return 4 + 2 + 4 + 2
}

// onSourceAnswer adds the sources a peer sent for the file we get from it.
func (p *peer) onSourceAnswer(r *ed2k.Reader, second bool) {
	version := p.sx1
	if second {
		version = r.U8()
	}
	h := r.Hash()
	n := int(r.U16())
	if r.Err != nil || p.dl == nil || h != p.dl.Hash {
		return
	}
	if second {
		if version == 0 || version > sxVersion || r.Len() != n*sxEntrySize(version) {
			return
		}
	} else {
		// The first generation does not say its version: the size tells.
		switch r.Len() {
		case n * sxEntrySize(1):
			version = 1
		case n * sxEntrySize(2):
			version = min(max(version, 2), 3)
		case n * sxEntrySize(4):
			version = 4
		default:
			return
		}
	}
	added := 0
	for i := 0; i < n; i++ {
		id, port := r.U32(), r.U16()
		r.U32() // the source's server, not used
		r.U16()
		var hash ed2k.Hash
		var crypt byte
		if version >= 2 {
			hash = r.Hash()
		}
		if version >= 4 {
			crypt = r.U8() & 0x07
		}
		if r.Err != nil {
			return
		}
		addr, ok := sxAddr(id, port, version >= 3)
		if !ok {
			continue // a Low ID source is of no use without its server
		}
		p.e.addSource(p.dl, addr, 0, "exchange", crypt, hash)
		added++
	}
	p.debugf("source exchange v%d: %d sources offered, %d usable", version, n, added)
}

// sxAddr turns an exchanged ID into an address; hybrid IDs carry the
// address in network order, the others in eD2K order.
func sxAddr(id uint32, port uint16, hybrid bool) (string, bool) {
	if id < 1<<24 || port == 0 {
		return "", false
	}
	ip := net.IPv4(byte(id), byte(id>>8), byte(id>>16), byte(id>>24))
	if hybrid {
		ip = net.IPv4(byte(id>>24), byte(id>>16), byte(id>>8), byte(id))
	}
	return net.JoinHostPort(ip.String(), strconv.Itoa(int(port))), true
}

// sxID is the reverse of sxAddr.
func sxID(addr string, hybrid bool) (uint32, uint16, bool) {
	host, portText, err := net.SplitHostPort(addr)
	ip := net.ParseIP(host).To4()
	port, perr := strconv.Atoi(portText)
	if err != nil || perr != nil || ip == nil || port <= 0 || port > 65535 {
		return 0, 0, false
	}
	if hybrid {
		return uint32(ip[0])<<24 | uint32(ip[1])<<16 | uint32(ip[2])<<8 | uint32(ip[3]), uint16(port), true
	}
	return uint32(ip[0]) | uint32(ip[1])<<8 | uint32(ip[2])<<16 | uint32(ip[3])<<24, uint16(port), true
}

// onSourceRequest answers a peer that asks which sources we know for a
// file we are downloading. Only sources that work are passed on: those
// sending to us or holding us in their queue, with a High ID.
func (p *peer) onSourceRequest(r *ed2k.Reader, second bool) error {
	version := p.sx1
	if second {
		version = min(r.U8(), sxVersion)
		r.U16() // options, none known
	}
	h := r.Hash()
	if r.Err != nil || version == 0 || p.sxServed {
		return nil
	}
	p.sxServed = true // one answer per connection
	version = min(version, sxVersion)
	p.e.mu.Lock()
	d := p.e.downloads[h]
	p.e.mu.Unlock()
	if d == nil {
		return nil
	}
	var list ed2k.Writer
	n := 0
	d.mu.Lock()
	for _, s := range d.sources {
		if n >= sxMaxSent {
			break
		}
		if s.lowID != 0 || s.buddy != nil || (s.state != srcTransferring && s.state != srcQueued) || s.addr == net.JoinHostPort(p.ip, strconv.Itoa(p.port)) {
			continue
		}
		id, port, ok := sxID(s.addr, version >= 3)
		if !ok {
			continue
		}
		list.U32(id)
		list.U16(port)
		list.U32(0) // server of the source: unknown to us
		list.U16(0)
		if version >= 2 {
			list.Hash(s.userHash)
		}
		if version >= 4 {
			list.U8(s.crypt & 0x07)
		}
		n++
	}
	d.mu.Unlock()
	if n == 0 {
		return nil
	}
	var w ed2k.Writer
	if second {
		w.U8(version)
	}
	w.Hash(h)
	w.U16(uint16(n))
	w.Write(list.Bytes())
	p.debugf("source exchange: sent %d sources", n)
	if second {
		return p.send(ed2k.ProtoEmule, opAnswerSources2, w.Bytes())
	}
	return p.send(ed2k.ProtoEmule, opAnswerSources, w.Bytes())
}
