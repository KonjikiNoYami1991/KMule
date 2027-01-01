package engine

import (
	"bufio"
	"errors"
	"fmt"
	"net"
	"os"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"kmule/internal/ed2k"
)

const (
	maxPeers         = 300
	maxPeersPerFile  = 60
	retryInterval    = 20 * time.Minute
	minReask         = 11 * time.Minute // sources refuse a second request for a file within 10
	connectTimeout   = 15 * time.Second
	idleTimeout      = 90 * time.Second
	uploadPacketSize = 10240
)

// Source states, also used as keys in the interface.
const (
	srcNew          = "new"
	srcConnecting   = "connecting"
	srcAsking       = "asking"
	srcQueued       = "queued"
	srcQueueFull    = "queue_full"
	srcTransferring = "transferring"
	srcNoParts      = "no_needed_parts"
	srcLowID        = "low_id"
	srcOtherFile    = "other_file" // the peer is busy sending us another file
	srcFailed       = "failed"
)

// source is a peer known to have a file we are downloading.
type source struct {
	addr     string // ip:port, or "low:<id>" for Low ID sources
	lowID    uint32
	origin   string
	sxAsked  time.Time // when we last asked it for other sources
	state    string
	rank     int
	userHash ed2k.Hash
	crypt    byte         // crypt options, as the server or the client itself reported them
	plain    bool         // an obfuscated attempt failed: use a plain connection next
	buddy    *kadBuddy    // set for a firewalled Kad source: where to ask for a callback
	direct   *net.UDPAddr // set for a firewalled Kad source with an open UDP port: where to send the direct callback
	udpPort  uint16       // its UDP port and version, from the hello: for reasks without a connection
	udpVer   byte
	udpTries int // reasks over UDP left unanswered
	nextTry  time.Time
	busy     bool
	fails    int

	// what the interface shows about the source
	name     string
	software string
	obf      bool
	parts    []bool // the parts it has; nil with full set means all of them
	full     bool
	recv     int64
	lastRecv int64
	speed    int64
	since    time.Time // when it started sending
	yield    bool      // a faster source took its blocks: stop at the next packet
}

// peer is one TCP connection to another client. The same connection can
// carry a download from the peer and an upload to it.
type peer struct {
	e        *Engine
	c        net.Conn
	r        *bufio.Reader
	wmu      sync.Mutex
	outgoing bool
	ip       string
	port     int
	userHash ed2k.Hash
	name     string
	software string
	since    time.Time
	clientID uint32
	gotHello bool
	crypt    byte // crypt options from the peer's hello
	sx1      byte // source exchange 1 version the peer announced
	sx2      bool // the peer does source exchange 2
	sxServed bool // we answered its source request on this connection
	udpPort  uint16
	udpVer   byte
	dataComp bool // it takes compressed blocks
	aich     peerAICH

	// secure identification
	ident         atomic.Int32 // identNone and the others
	secVer        byte         // versions the peer announced: bit 0 the first, bit 1 the second
	challengeFor  uint32       // what we asked it to sign
	challengeFrom uint32       // what it asked us to sign
	sigWanted     byte         // it asked for our signature (1) or key and signature (2)
	extReq        byte         // version of extended file requests it reads
	peerKey       []byte       // its public key
	aichServed    time.Time    // when we last sent it recovery data
	obfuscated    bool
	buddy         bool   // a Kad buddy link, in either role: kept open, quiet for long
	buddyUDP      uint16 // set on a connection we open to a node that agreed to be our buddy
	udpCheck      []byte // set on a connection we open to ask for a test of our UDP port

	// download side
	dl      *Download
	src     *source
	parts   []bool
	pending []*pendingBlock
	active  bool

	// upload side
	upFile   *offered
	upHash   ed2k.Hash
	upReqs   chan upReq
	upOnce   sync.Once
	upRecent []span   // blocks asked lately, to send each one once
	grant    *upEntry // set on a connection opened to give a queued peer its slot
	closed   chan struct{}
	closeOne sync.Once
}

type pendingBlock struct {
	ref  blockRef
	rng  span
	got  int64
	zbuf []byte // compressed data of the block, collected until it is all there
}

func (e *Engine) newPeer(c net.Conn, outgoing bool) *peer {
	host, portStr, _ := net.SplitHostPort(c.RemoteAddr().String())
	port, _ := strconv.Atoi(portStr)
	p := &peer{e: e, c: c, r: bufio.NewReaderSize(c, 64*1024), outgoing: outgoing, ip: host, port: port, closed: make(chan struct{}), upReqs: make(chan upReq, 16), since: time.Now()}
	e.mu.Lock()
	e.peers[p] = struct{}{}
	e.mu.Unlock()
	return p
}

func (p *peer) send(proto, opcode byte, data []byte) error {
	p.wmu.Lock()
	defer p.wmu.Unlock()
	p.c.SetWriteDeadline(time.Now().Add(60 * time.Second))
	_, err := p.c.Write(ed2k.Packet{Proto: proto, Opcode: opcode, Data: data}.Bytes())
	return err
}

func (p *peer) sendHash(opcode byte, h ed2k.Hash) error {
	return p.send(ed2k.ProtoEdonkey, opcode, h[:])
}

func (p *peer) close() { p.closeOne.Do(func() { close(p.closed); p.c.Close() }) }

// hello builds the OP_HELLO / OP_HELLOANSWER payload.
func (e *Engine) hello(answer bool) []byte {
	e.mu.Lock()
	id, nick, port := e.srvState.ClientID, e.set.Nick, e.set.TCPPort
	hash, srvIP, srvPort := e.set.UserHash, e.srvState.ip, e.srvState.port
	crypt := uint32(ownCryptOptions(e.obfModeLocked()))
	kadVer, udp, direct := uint32(0), uint32(0), uint32(0)
	node := e.kad
	if e.kad != nil {
		kadVer = 8 // buddies ignore pings from clients that do not announce Kad
		udp = uint32(e.set.UDPPort)
	}
	e.mu.Unlock()
	if node != nil && node.DirectCallback() {
		direct = 1
	}
	var w ed2k.Writer
	if !answer {
		w.U8(16)
	}
	w.Hash(hash)
	w.U32(id)
	w.U16(uint16(port))
	tags := uint32(5)
	if udp != 0 {
		tags++
	}
	w.U32(tags)
	w.TagStr(ed2k.TagName, nick)
	w.TagU32(ed2k.TagVersion, 0x3C)
	udpVer := uint32(0)
	if udp != 0 {
		udpVer = udpVersion
	}
	w.TagU32(ed2k.TagMiscOpts1, 1<<29|1<<28|udpVer<<24|1<<20|secIdent<<16|4<<12|2<<8|1<<2) // AICH; unicode; (secure identification, both versions); (extended requests 2); UDP version; compressed blocks; source exchange 1 version 4; shared files are not browsable
	w.TagU32(ed2k.TagMiscOpts2, direct<<12|1<<10|1<<4|crypt<<7|kadVer)                     // direct UDP callback taken; source exchange 2; large files; crypt layer supported, requested, required; Kad version
	w.TagU32(ed2k.TagEmuleVer, compatClient<<24|0<<17|1<<10|0<<7)
	if udp != 0 {
		// Kad port and client UDP port, the same socket here. A firewalled
		// client publishes its buddy's port from this tag.
		w.TagU32(0xF9, udp<<16|udp)
	}
	w.U32(srvIP)
	w.U16(srvPort)
	return w.Bytes()
}

// compatClient identifies the software in the hello. KMule announces itself
// honestly with its own number instead of pretending to be another client.
const compatClient = 0x4B

func (p *peer) run() {
	e := p.e
	defer func() {
		p.close()
		p.endDownload()
		e.endUpload(p, false)
		e.buddyGone(p)
		e.mu.Lock()
		delete(e.peers, p)
		e.mu.Unlock()
	}()
	p.debugf("connection open, outgoing=%v obfuscated=%v", p.outgoing, p.obfuscated)
	if p.outgoing {
		if p.send(ed2k.ProtoEdonkey, ed2k.OpHello, e.hello(false)) != nil {
			return
		}
	}
	for {
		wait := idleTimeout
		if p.buddy {
			wait = buddyIdleTimeout
		}
		p.c.SetReadDeadline(time.Now().Add(wait))
		pkt, err := ed2k.ReadPacket(p.r)
		if err != nil {
			p.debugf("connection ended: %v", err)
			return
		}
		if pkt.Proto == ed2k.ProtoPacked {
			pkt.Proto = ed2k.ProtoEmule
		}
		p.debugf("received proto %02x opcode %02x (%d bytes)", pkt.Proto, pkt.Opcode, len(pkt.Data))
		if err := p.handle(pkt); err != nil {
			p.debugf("closing after opcode %02x: %v", pkt.Opcode, err)
			return
		}
	}
}

// reaskInterval is how often we show up in a queue we wait in. Asking more
// often gets a client banned. KMULE_TEST_REASK_SECONDS shortens it for lab
// tests between KMule nodes.
var reaskInterval = 29 * time.Minute

func init() {
	if v, err := strconv.Atoi(os.Getenv("KMULE_TEST_REASK_SECONDS")); err == nil && v >= 30 {
		reaskInterval = time.Duration(v) * time.Second
	}
}

var errProtocol = errors.New("protocol error")

// debugPeers, set with KMULE_DEBUG=1, prints every packet exchanged with peers.
var debugPeers = os.Getenv("KMULE_DEBUG") != ""

func (p *peer) debugf(format string, args ...any) {
	if debugPeers {
		fmt.Printf("peer %s:%d: "+format+"\n", append([]any{p.ip, p.port}, args...)...)
	}
}

func (p *peer) handle(pkt ed2k.Packet) error {
	r := ed2k.NewReader(pkt.Data)
	if !p.gotHello && !(pkt.Proto == ed2k.ProtoEdonkey && (pkt.Opcode == ed2k.OpHello || pkt.Opcode == ed2k.OpHelloAnswer)) {
		return errProtocol
	}
	if pkt.Proto == ed2k.ProtoEmule {
		switch pkt.Opcode {
		case ed2k.OpQueueRanking:
			p.setQueued(int(r.U16()))
		case 0xA8: // OP_KAD_FWTCPCHECK_ACK: the peer reached us for a Kad firewall check
			if node := p.e.kadNode(); node != nil {
				node.TCPAck(p.ip)
			}
		case opFWCheckUDP:
			intern, extern, key := r.U16(), r.U16(), r.U32()
			if node := p.e.kadNode(); node != nil && r.Err == nil {
				node.AnswerUDPCheck(net.ParseIP(p.ip), intern, extern, key, p.dl != nil)
			}
		case opCallback:
			p.onBuddyCallback(pkt.Data)
		case opBuddyPing:
			p.e.buddies.mu.Lock()
			served := p.e.buddies.served == p
			p.e.buddies.mu.Unlock()
			if served {
				return p.send(ed2k.ProtoEmule, opBuddyPong, nil)
			}
		case opRequestSources, opRequestSources2:
			return p.onSourceRequest(r, pkt.Opcode == opRequestSources2)
		case opAnswerSources, opAnswerSources2:
			p.onSourceAnswer(r, pkt.Opcode == opAnswerSources2)
		case opSecIdentState:
			return p.onSecIdentState(pkt.Data)
		case opPublicKey:
			return p.onPublicKey(pkt.Data)
		case opSignature:
			return p.onSignature(pkt.Data)
		case opAICHFileHashReq:
			return p.onAICHFileHashReq(pkt.Data)
		case opAICHFileHashAns:
			return p.onAICHFileHashAns(pkt.Data)
		case opAICHRequest:
			return p.onAICHRequest(pkt.Data)
		case opAICHAnswer:
			return p.onAICHAnswer(pkt.Data)
		case opCompressedPart, opCompressedPart64:
			h := r.Hash()
			var start int64
			if pkt.Opcode == opCompressedPart64 {
				start = int64(r.U64())
			} else {
				start = int64(r.U32())
			}
			size := r.U32()
			if r.Err != nil {
				return r.Err
			}
			return p.onCompressed(h, start, int(size), r.Rest())
		case ed2k.OpSendingPart64:
			h := r.Hash()
			start, end := r.U64(), r.U64()
			return p.onData(h, int64(start), int64(end), r.Rest())
		case ed2k.OpRequestParts64:
			h := r.Hash()
			var s, en [3]uint64
			for i := range s {
				s[i] = r.U64()
			}
			for i := range en {
				en[i] = r.U64()
			}
			if r.Err != nil {
				return r.Err
			}
			for i := range s {
				p.onRequestBlock(h, int64(s[i]), int64(en[i]))
			}
		}
		return nil
	}
	switch pkt.Opcode {
	case ed2k.OpHello, ed2k.OpHelloAnswer:
		if pkt.Opcode == ed2k.OpHello {
			r.U8()
		}
		p.userHash = r.Hash()
		p.clientID = r.U32()
		mod := ""
		listenPort := int(r.U16())
		for _, t := range r.Tags() {
			switch t.ID {
			case ed2k.TagName:
				p.name = ed2k.SafeName(t.Str)
			case ed2k.TagEmuleVer:
				p.software = softwareName(uint32(t.Int))
			case 0x55: // mod name and version
				if t.IsStr && t.Str != "" {
					mod = ed2k.SafeName(t.Str)
				}
			case 0xF9: // UDP ports: Kad in the high half, client in the low half
				p.udpPort = uint16(t.Int)
			case ed2k.TagMiscOpts1:
				p.sx1 = byte(t.Int>>12) & 0x0f
				p.udpVer = byte(t.Int>>24) & 0x0f
				p.dataComp = t.Int>>20&0x0f != 0
				p.aich.can.Store(t.Int>>29&0x07 != 0)
				p.secVer = byte(t.Int>>16) & 0x03
				p.extReq = byte(t.Int>>8) & 0x0f
			case ed2k.TagMiscOpts2:
				p.crypt = byte(t.Int>>7) & 0x07
				p.sx2 = t.Int>>10&1 == 1
			}
		}
		if r.Err != nil {
			return r.Err
		}
		if p.crypt&cryptSupported == 0 {
			p.crypt = 0
		}
		if p.software == "" {
			p.software = "eDonkey"
		}
		if mod != "" {
			p.software += " [" + mod + "]"
		}
		if len(p.software) > 60 {
			p.software = p.software[:60]
		}
		if p.e.obfMode() == obfRequired && !p.obfuscated {
			return errPlainRefused
		}
		first := !p.gotHello
		p.gotHello = true
		if !p.outgoing {
			p.port = listenPort
		}
		if !p.e.helloCheck(p, listenPort) {
			return errProtocol
		}
		if pkt.Opcode == ed2k.OpHello {
			if err := p.send(ed2k.ProtoEdonkey, ed2k.OpHelloAnswer, p.e.hello(true)); err != nil {
				return err
			}
		}
		if first {
			return p.afterHello()
		}

	// --- we are downloading from the peer ---
	case ed2k.OpReqFilenameAns:
		if p.dl != nil && r.Hash() == p.dl.Hash && ed2k.PartCount(p.dl.Size) <= 1 {
			p.askSources()
			return p.askForSlot()
		}
	case ed2k.OpFileStatus:
		if p.dl == nil || r.Hash() != p.dl.Hash {
			return nil
		}
		parts, ok := readParts(r, p.dl.Size)
		if !ok {
			return errProtocol
		}
		p.parts = parts
		if p.src != nil {
			p.dl.mu.Lock()
			p.src.parts, p.src.full = p.parts, p.parts == nil
			p.dl.availVer++
			p.dl.mu.Unlock()
		}
		p.askSources()
		if p.dl.needsHashset() {
			return p.sendHash(ed2k.OpHashsetRequest, p.dl.Hash)
		}
		return p.askForSlot()
	case ed2k.OpHashsetAnswer:
		if p.dl == nil || r.Hash() != p.dl.Hash {
			return nil
		}
		n := int(r.U16())
		if n > ed2k.HashsetCount(p.dl.Size) {
			return errProtocol
		}
		set := make([]ed2k.Hash, n)
		for i := range set {
			set[i] = r.Hash()
		}
		if r.Err != nil {
			return r.Err
		}
		if p.dl.needsHashset() {
			if err := p.dl.setHashset(set); err != nil {
				return err
			}
			p.e.recheck(p.dl) // now there is something to compare with
		}
		return p.askForSlot()
	case ed2k.OpFileReqAnsNoFile:
		p.setState(srcFailed)
		return errProtocol
	case ed2k.OpAcceptUploadReq:
		if p.dl == nil {
			p.attachByUserHash()
		}
		if p.dl == nil {
			return p.send(ed2k.ProtoEdonkey, ed2k.OpCancelTransfer, nil)
		}
		p.active = true
		p.setState(srcTransferring)
		return p.requestMore()
	case ed2k.OpQueueRank:
		p.setQueued(int(r.U32()))
	case ed2k.OpSendingPart:
		h := r.Hash()
		start, end := r.U32(), r.U32()
		return p.onData(h, int64(start), int64(end), r.Rest())
	case ed2k.OpOutOfPartReqs, ed2k.OpCancelTransfer:
		if pkt.Opcode == ed2k.OpCancelTransfer {
			p.e.endUpload(p, false) // the peer has what it wanted from us
		}
		if p.active {
			p.active = false
			p.releasePending()
			return p.askForSlot() // back into the peer's queue
		}

	// --- the peer is downloading from us ---
	case ed2k.OpRequestFilename:
		h := r.Hash()
		if r.Err != nil {
			return r.Err
		}
		f := p.e.lookupOffered(h)
		if f == nil {
			return p.sendHash(ed2k.OpFileReqAnsNoFile, h)
		}
		p.e.countRequest(f)
		// A client that knows we read them adds its parts and how many
		// complete sources of the file it knows.
		if f.shared != nil && r.Len() >= 2 {
			r.Bytes((int(r.U16()) + 7) / 8)
			if r.Err == nil && r.Len() >= 2 {
				p.e.noteComplete(h, p.userHash, int(r.U16()))
			}
		}
		var w ed2k.Writer
		w.Hash(h)
		w.Str(f.name)
		return p.send(ed2k.ProtoEdonkey, ed2k.OpReqFilenameAns, w.Bytes())
	case ed2k.OpSetReqFileID:
		h := r.Hash()
		if r.Err != nil {
			return r.Err
		}
		f := p.e.lookupOffered(h)
		if f == nil {
			return p.sendHash(ed2k.OpFileReqAnsNoFile, h)
		}
		var w ed2k.Writer
		w.Hash(h)
		writeParts(&w, f.parts, f.size)
		return p.send(ed2k.ProtoEdonkey, ed2k.OpFileStatus, w.Bytes())
	case ed2k.OpHashsetRequest:
		h := r.Hash()
		f := p.e.lookupOffered(h)
		if r.Err != nil || f == nil {
			return nil
		}
		var w ed2k.Writer
		w.Hash(h)
		w.U16(uint16(len(f.hashset)))
		for _, ph := range f.hashset {
			w.Hash(ph)
		}
		return p.send(ed2k.ProtoEdonkey, ed2k.OpHashsetAnswer, w.Bytes())
	case ed2k.OpStartUploadReq:
		if r.Len() >= 16 {
			p.upHash = r.Hash()
		}
		return p.e.requestUpload(p)
	case ed2k.OpRequestParts:
		h := r.Hash()
		var s, en [3]uint32
		for i := range s {
			s[i] = r.U32()
		}
		for i := range en {
			en[i] = r.U32()
		}
		if r.Err != nil {
			return r.Err
		}
		for i := range s {
			p.onRequestBlock(h, int64(s[i]), int64(en[i]))
		}
	case ed2k.OpEndOfDownload:
		p.e.endUpload(p, false)
	}
	return nil
}

// afterHello runs once both sides know each other.
func (p *peer) afterHello() error {
	e := p.e
	p.startIdent()
	if p.grant != nil { // we called back a queued peer to give it its slot
		return e.grantSlot(p, p.grant)
	}
	if p.buddyUDP != 0 {
		e.buddyLinked(p)
		return nil
	}
	if p.udpCheck != nil {
		// The answer comes over UDP; the connection has nothing else to do.
		time.AfterFunc(15*time.Second, p.close)
		return p.send(ed2k.ProtoEmule, opFWCheckUDP, p.udpCheck)
	}
	if !p.outgoing && e.buddyArrived(p) {
		return nil
	}
	if !p.outgoing {
		p.attachKadCallback() // a firewalled Kad source that we asked its buddy to send
	}
	if !p.outgoing && p.dl == nil {
		// A Low ID source that we asked the server to send to us.
		e.mu.Lock()
		h, ok := e.callbacks[p.clientID]
		if ok {
			delete(e.callbacks, p.clientID)
		}
		d := e.downloads[h]
		e.mu.Unlock()
		if ok && d != nil {
			d.mu.Lock()
			src := d.sources["low:"+strconv.FormatUint(uint64(p.clientID), 10)]
			if src != nil && !src.busy {
				src.busy = true
				p.dl, p.src = d, src
			}
			d.mu.Unlock()
		}
	}
	if p.dl != nil {
		return p.requestFile()
	}
	return nil
}

func (p *peer) requestFile() error {
	p.dl.mu.Lock()
	p.src.userHash, p.src.crypt = p.userHash, p.crypt
	p.src.name, p.src.software, p.src.obf = p.name, p.software, p.obfuscated
	p.src.udpPort, p.src.udpVer, p.src.udpTries = p.udpPort, p.udpVer, 0
	p.dl.mu.Unlock()
	p.setState(srcAsking)
	// For a client that reads them, the request also carries the parts we
	// have and how many complete sources we know.
	var w ed2k.Writer
	w.Hash(p.dl.Hash)
	if p.extReq > 0 {
		writeParts(&w, p.dl.partBits(), p.dl.Size)
	}
	if p.extReq > 1 {
		w.U16(uint16(min(p.dl.completeSources(), 0xFFFF)))
	}
	if err := p.send(ed2k.ProtoEdonkey, ed2k.OpRequestFilename, w.Bytes()); err != nil {
		return err
	}
	if ed2k.PartCount(p.dl.Size) > 1 {
		if err := p.sendHash(ed2k.OpSetReqFileID, p.dl.Hash); err != nil {
			return err
		}
	}
	p.askAICHRoot()
	return nil
}

// attachByUserHash finds which download an incoming peer is a source of:
// a peer whose queue we waited in connects back when our turn comes.
func (p *peer) attachByUserHash() {
	e := p.e
	e.mu.Lock()
	list := make([]*Download, 0, len(e.downloads))
	for _, d := range e.downloads {
		list = append(list, d)
	}
	e.mu.Unlock()
	for _, d := range list {
		d.mu.Lock()
		for _, s := range d.sources {
			if s.userHash == p.userHash && !s.busy && !d.Paused && !d.finished {
				s.busy = true
				p.dl, p.src = d, s
				break
			}
		}
		d.mu.Unlock()
		if p.dl != nil {
			return
		}
	}
}

func (p *peer) askForSlot() error {
	if p.dl == nil {
		return nil
	}
	if p.parts != nil {
		need := false
		done := p.dl.partBits()
		for i, has := range p.parts {
			if has && !done[i] {
				need = true
				break
			}
		}
		if !need {
			p.setState(srcNoParts)
			return errProtocol // nothing to get from this peer now
		}
	}
	return p.sendHash(ed2k.OpStartUploadReq, p.dl.Hash)
}

func (p *peer) setState(state string) {
	if p.src == nil {
		return
	}
	p.dl.mu.Lock()
	if state == srcTransferring && p.src.state != srcTransferring {
		p.src.since = time.Now()
		p.src.yield = false
	}
	p.src.state = state
	if state != srcQueued {
		p.src.rank = 0
	}
	p.dl.mu.Unlock()
}

func (p *peer) setQueued(rank int) {
	if p.src == nil {
		return
	}
	p.dl.mu.Lock()
	if rank == 0 {
		p.src.state = srcQueueFull
	} else {
		p.src.state, p.src.rank = srcQueued, rank
	}
	p.dl.mu.Unlock()
}

// requestMore keeps up to three blocks requested, as eMule does.
func (p *peer) requestMore() error {
	if !p.active {
		return nil
	}
	if len(p.pending) > 1 {
		return nil
	}
	refs := p.dl.reserve(p.parts, 3-len(p.pending), p.src)
	if len(refs) == 0 && len(p.pending) == 0 {
		refs = p.dl.takeOver(p.parts, 3, p.src)
		if len(refs) > 0 {
			p.debugf("took %d blocks over from a slower source", len(refs))
		}
	}
	for _, ref := range refs {
		p.pending = append(p.pending, &pendingBlock{ref: ref, rng: blockRange(p.dl.Size, ref.part, ref.block)})
	}
	if len(p.pending) == 0 {
		p.active = false
		p.send(ed2k.ProtoEdonkey, ed2k.OpCancelTransfer, nil)
		if p.dl.allDone() {
			return nil
		}
		p.setState(srcNoParts)
		return errProtocol
	}
	if len(refs) == 0 {
		return nil
	}
	var w ed2k.Writer
	w.Hash(p.dl.Hash)
	large := p.dl.Size > 0xFFFFFFFF
	put := func(v int64) {
		if large {
			w.U64(uint64(v))
		} else {
			w.U32(uint32(v))
		}
	}
	for i := 0; i < 3; i++ {
		if i < len(p.pending) {
			put(p.pending[i].rng.start)
		} else {
			put(0)
		}
	}
	for i := 0; i < 3; i++ {
		if i < len(p.pending) {
			put(p.pending[i].rng.end)
		} else {
			put(0)
		}
	}
	if large {
		return p.send(ed2k.ProtoEmule, ed2k.OpRequestParts64, w.Bytes())
	}
	return p.send(ed2k.ProtoEdonkey, ed2k.OpRequestParts, w.Bytes())
}

func (p *peer) onData(h ed2k.Hash, start, end int64, data []byte) error {
	if p.dl == nil || !p.active || h != p.dl.Hash || end-start != int64(len(data)) || len(data) == 0 {
		return errProtocol
	}
	if p.yielded() {
		return errProtocol
	}
	for i, pb := range p.pending {
		if start != pb.rng.start+pb.got || end > pb.rng.end {
			continue
		}
		if testCorruptDown.CompareAndSwap(1, 0) {
			data[0] ^= 0xFF
		}
		if err := p.dl.write(start, data); err != nil {
			p.e.Logf("cannot write %s: %v", p.dl.Name, err)
			return err
		}
		pb.got += int64(len(data))
		p.credit(0, int64(len(data)))
		if p.src != nil {
			p.dl.mu.Lock()
			p.src.recv += int64(len(data))
			p.dl.mu.Unlock()
		}
		if pb.got == pb.rng.len() {
			p.pending = append(p.pending[:i], p.pending[i+1:]...)
			p.dl.noteSender(pb.ref, p.ip)
			verified, err := p.dl.blockArrived(pb.ref)
			if err != nil {
				p.e.Logf("%s: %v", p.dl.Name, err)
				if p.dl.isRecovering(pb.ref.part) {
					go p.e.recoverPart(p.dl, pb.ref.part)
				}
			}
			if verified && p.dl.allDone() {
				p.active = false
				p.send(ed2k.ProtoEdonkey, ed2k.OpCancelTransfer, nil)
				go p.e.completeDownload(p.dl)
				return nil
			}
		}
		return p.requestMore()
	}
	// Not something we are waiting for: most often the second copy of a
	// block that was asked twice. It costs the peer upload, not us safety.
	return nil
}

// yielded says whether a faster source has taken this one's blocks, and if
// so ends the session: what it still sends would only be a second copy.
func (p *peer) yielded() bool {
	if p.src == nil {
		return false
	}
	p.dl.mu.Lock()
	yield := p.src.yield
	p.src.yield = false
	p.dl.mu.Unlock()
	if yield {
		p.active = false
		p.send(ed2k.ProtoEdonkey, ed2k.OpCancelTransfer, nil)
		p.setState(srcNoParts)
	}
	return yield
}

func (p *peer) releasePending() {
	if p.dl == nil {
		return
	}
	refs := make([]blockRef, len(p.pending))
	for i, pb := range p.pending {
		refs[i] = pb.ref
	}
	p.pending = nil
	p.dl.release(refs, p.src)
}

// endDownload runs when the connection ends: the source stays known and is
// asked again later, unless it failed for good.
func (p *peer) endDownload() {
	if p.dl == nil {
		return
	}
	p.releasePending()
	d, s := p.dl, p.src
	d.mu.Lock()
	s.busy = false
	switch s.state {
	case srcQueued, srcQueueFull:
		s.nextTry = time.Now().Add(reaskInterval)
	case srcTransferring:
		// The source ended the session. Asking it again for the same file
		// within ten minutes counts as aggressive in eMule and aMule, and
		// twice gets a client banned.
		s.state, s.nextTry = srcNew, time.Now().Add(minReask)
	case srcNoParts:
		s.nextTry = time.Now().Add(reaskInterval)
	default:
		s.fails++
		s.state, s.nextTry = srcFailed, time.Now().Add(retryInterval)
		if s.fails >= 3 && s.origin != "link" {
			delete(d.sources, s.addr)
		}
	}
	d.mu.Unlock()
}

// addSource records a peer as a source of d.
func (e *Engine) addSource(d *Download, addr string, lowID uint32, origin string, crypt byte, hash ed2k.Hash) {
	if lowID == 0 {
		host, _, err := net.SplitHostPort(addr)
		ip := net.ParseIP(host)
		if err != nil || ip == nil {
			return
		}
		if !e.set.AllowLAN && (ip.IsLoopback() || ip.IsPrivate() || ip.IsUnspecified() || ip.IsLinkLocalUnicast() || ip.IsMulticast()) {
			return
		}
		if e.ipf.Blocked(ip) {
			return
		}
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if s, ok := d.sources[addr]; ok {
		if hash != (ed2k.Hash{}) {
			s.userHash, s.crypt = hash, crypt
		}
	} else if len(d.sources) < 500 {
		d.sources[addr] = &source{addr: addr, lowID: lowID, origin: origin, state: srcNew, crypt: crypt, userHash: hash}
	}
}

// connectSources opens connections to sources that are due.
func (e *Engine) connectSources(d *Download) {
	e.mu.Lock()
	total := len(e.peers)
	highID, connected := e.srvState.HighID, e.srvState.Connected
	e.mu.Unlock()
	callable := e.canBeCalled()
	kadOn := e.kadNode() != nil
	var reask []*source
	d.mu.Lock()
	if d.Paused || d.finished {
		d.mu.Unlock()
		return
	}
	busy := 0
	for _, s := range d.sources {
		if s.busy {
			busy++
		}
	}
	var due []*source
	now := time.Now()
	for _, s := range d.sources {
		if busy+len(due) >= maxPeersPerFile || total+len(due) >= maxPeers || len(due) >= 10 {
			break
		}
		if s.busy || now.Before(s.nextTry) {
			continue
		}
		if s.buddy != nil || s.direct != nil {
			// A firewalled Kad source connects to us when its buddy tells it
			// to, or when our UDP packet asks it.
			if !callable {
				s.state = srcLowID
				continue
			}
			s.fails++
			if s.fails > 4 { // never an answer: gone
				delete(d.sources, s.addr)
				continue
			}
			s.state, s.nextTry = srcConnecting, now.Add(retryInterval)
			if s.direct != nil {
				go e.requestDirectCallback(d, s.userHash, s.direct, s.crypt)
			} else {
				go e.requestKadCallback(d, s.userHash, *s.buddy)
			}
			continue
		}
		if s.lowID != 0 {
			// A Low ID source can only connect to us, and only if we have a High ID.
			if !connected || !highID {
				s.state = srcLowID
				continue
			}
			s.state, s.nextTry = srcConnecting, now.Add(retryInterval)
			go e.requestCallback(d, s.lowID)
			continue
		}
		// Still in its queue? One UDP packet asks, when the source takes them.
		// Without an answer the next turn tries again, then TCP takes over.
		if s.state == srcQueued && s.udpPort != 0 && s.udpVer > 0 && s.udpTries < udpReaskTries && kadOn {
			s.udpTries++
			s.nextTry = now.Add(udpReaskTimeout)
			reask = append(reask, s)
			continue
		}
		// One connection per peer: a peer that is a source of several of our
		// files serves them one after the other.
		e.mu.Lock()
		taken := e.busyAddrs[s.addr]
		if !taken {
			e.busyAddrs[s.addr] = true
		}
		e.mu.Unlock()
		if taken {
			if s.state == srcNew || s.state == srcFailed {
				s.state = srcOtherFile
			}
			continue
		}
		s.busy, s.state = true, srcConnecting
		due = append(due, s)
	}
	d.mu.Unlock()
	for _, s := range reask {
		go e.udpReask(d, s)
	}
	for _, s := range due {
		go e.dialSource(d, s)
	}
}

func (e *Engine) dialSource(d *Download, s *source) {
	defer func() {
		e.mu.Lock()
		delete(e.busyAddrs, s.addr)
		e.mu.Unlock()
	}()
	var c net.Conn
	err := errors.New("blocked by the IP filter")
	if !e.online() {
		err = errors.New("off the network")
	} else if !e.blocked(s.addr) {
		c, err = net.DialTimeout("tcp", s.addr, connectTimeout)
	}
	if err != nil {
		d.mu.Lock()
		s.busy, s.state, s.nextTry = false, srcFailed, time.Now().Add(retryInterval)
		s.fails++
		if s.fails >= 3 && s.origin != "link" {
			delete(d.sources, s.addr)
		}
		d.mu.Unlock()
		return
	}
	d.mu.Lock()
	hash, crypt, plain := s.userHash, s.crypt, s.plain
	d.mu.Unlock()
	mode := e.obfMode()
	obf := !plain && wantObfuscation(mode, crypt, hash)
	if !obf && (mode == obfRequired || crypt&cryptRequired != 0 && mode == obfOff) {
		// One side insists on obfuscation and it cannot be done.
		d.mu.Lock()
		s.busy, s.state, s.nextTry = false, srcFailed, time.Now().Add(reaskInterval)
		d.mu.Unlock()
		c.Close()
		return
	}
	var conn net.Conn = c
	if obf {
		if conn, err = obfuscateOutgoing(c, hash); err != nil {
			c.Close()
			d.mu.Lock()
			s.busy, s.state, s.nextTry = false, srcFailed, time.Now().Add(retryInterval)
			// The hash may be stale. Unless someone insists, try plain next.
			s.plain = mode != obfRequired && crypt&cryptRequired == 0
			if !s.plain {
				s.fails++
			} else {
				s.nextTry = time.Now().Add(5 * time.Second)
			}
			d.mu.Unlock()
			return
		}
	}
	p := e.newPeer(conn, true)
	p.obfuscated = obf
	p.dl, p.src = d, s
	p.run()
}

func ipFromID(id uint32) string {
	return fmt.Sprintf("%d.%d.%d.%d", byte(id), byte(id>>8), byte(id>>16), byte(id>>24))
}
