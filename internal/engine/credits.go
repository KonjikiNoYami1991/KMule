package engine

import (
	"bytes"
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"math"
	"net"
	"os"
	"sync"
	"time"

	"kmule/internal/ed2k"
)

// Credits, as in eMule: for every client, by user hash, how much it gave
// us and how much we gave it. A client that gave more than it took waits
// less in our upload queue. The figures count only for a client that
// proved its identity, when it is able to (see ident.go).

const (
	opPublicKey     = 0x85 // length, key
	opSignature     = 0x86 // length, signature, then the kind of address in a version 2 signature
	opSecIdentState = 0x87 // what the sender wants from us (1 signature, 2 key and signature), its challenge

	creditsKeep = 150 * 24 * time.Hour // a client not seen for this long is forgotten
)

const secIdent = 3 // what the hello announces: both versions of the exchange

// Identification states of a connection.
const (
	identNone   = iota // the client does not identify itself and no key is known for its hash
	identNeeded        // a key is known or announced: it has to prove it
	identOK
	identFailed // a signature that does not match
	identBad    // another key than the one known for this user hash
)

var identNames = [...]string{"", "pending", "ok", "failed", "bad_key"}

type creditRec struct {
	Up   int64  `json:"up"`            // bytes we sent it
	Down int64  `json:"down"`          // bytes it sent us
	Key  []byte `json:"key,omitempty"` // its public key, once it signed with it
	Seen int64  `json:"seen"`
}

type creditStore struct {
	mu    sync.Mutex
	m     map[ed2k.Hash]*creditRec
	dirty bool
}

func (c *creditStore) load(path string) {
	c.m = map[ed2k.Hash]*creditRec{}
	b, err := os.ReadFile(path)
	if err != nil {
		return
	}
	var in map[string]*creditRec
	if json.Unmarshal(b, &in) != nil {
		return
	}
	old := time.Now().Add(-creditsKeep).Unix()
	for k, v := range in {
		var h ed2k.Hash
		if raw, err := hex.DecodeString(k); err == nil && len(raw) == len(h) && v != nil && v.Seen > old {
			copy(h[:], raw)
			c.m[h] = v
		}
	}
}

func (c *creditStore) save(path string) {
	c.mu.Lock()
	if !c.dirty {
		c.mu.Unlock()
		return
	}
	out := make(map[string]*creditRec, len(c.m))
	for h, v := range c.m {
		if v.Up > 0 || v.Down > 0 || v.Key != nil {
			cp := *v
			out[hex.EncodeToString(h[:])] = &cp
		}
	}
	c.dirty = false
	c.mu.Unlock()
	if b, err := json.Marshal(out); err == nil {
		writeFileAtomic(path, b, 0o600)
	}
}

func (c *creditStore) rec(h ed2k.Hash) *creditRec {
	r := c.m[h]
	if r == nil {
		r = &creditRec{}
		c.m[h] = r
	}
	r.Seen = time.Now().Unix()
	return r
}

func (c *creditStore) key(h ed2k.Hash) []byte {
	c.mu.Lock()
	defer c.mu.Unlock()
	if r := c.m[h]; r != nil {
		return r.Key
	}
	return nil
}

func (c *creditStore) add(h ed2k.Hash, up, down int64) {
	c.mu.Lock()
	r := c.rec(h)
	r.Up += up
	r.Down += down
	c.dirty = true
	c.mu.Unlock()
}

// creditRatio is eMule's formula: what a client's waiting time in the
// queue is multiplied by, from 1 to 10.
func creditRatio(up, down int64) float64 {
	if down < 1000000 {
		return 1
	}
	r := 10.0
	if up > 0 {
		r = float64(down) * 2 / float64(up)
	}
	r = min(r, math.Sqrt(float64(down)/1048576+2))
	return max(1, min(r, 10))
}

// ratio returns the queue multiplier of a client; counts says whether the
// client is entitled to its credits right now.
func (c *creditStore) ratio(h ed2k.Hash, counts bool) float64 {
	if !counts {
		return 1
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if r := c.m[h]; r != nil {
		return creditRatio(r.Up, r.Down)
	}
	return 1
}

// creditsCount says whether transfers with this peer go on its credit
// record and its record counts in the queue: yes when it proved its
// identity, or when no key was ever seen for its user hash.
func (p *peer) creditsCount() bool {
	switch p.ident.Load() {
	case identOK:
		return true
	case identNone:
		return p.e.credits.key(p.userHash) == nil
	}
	return false
}

func (p *peer) credit(up, down int64) {
	if p.userHash != (ed2k.Hash{}) && p.creditsCount() {
		p.e.credits.add(p.userHash, up, down)
	}
}

// startIdent asks the peer to prove its identity, after the hellos.
func (p *peer) startIdent() {
	if p.secVer == 0 || p.e.identity == nil || p.userHash == (ed2k.Hash{}) {
		return
	}
	known := p.e.credits.key(p.userHash)
	want := byte(2) // its key and a signature
	if known != nil {
		want = 1
		p.peerKey = known
	}
	var b [4]byte
	for p.challengeFor == 0 {
		rand.Read(b[:])
		p.challengeFor = binary.LittleEndian.Uint32(b[:])
	}
	p.ident.Store(identNeeded)
	var w ed2k.Writer
	w.U8(want)
	w.U32(p.challengeFor)
	p.send(ed2k.ProtoEmule, opSecIdentState, w.Bytes())
}

func (p *peer) onSecIdentState(data []byte) error {
	if len(data) != 5 || p.e.identity == nil {
		return nil
	}
	p.sigWanted, p.challengeFrom = data[0], binary.LittleEndian.Uint32(data[1:])
	if p.sigWanted == 2 {
		id := p.e.identity
		if err := p.send(ed2k.ProtoEmule, opPublicKey, append([]byte{byte(len(id.pub))}, id.pub...)); err != nil {
			return err
		}
	}
	return p.sendSignature()
}

// sendSignature signs the peer's public key and its challenge, once the
// peer asked for it and its key is known.
func (p *peer) sendSignature() error {
	if p.sigWanted == 0 || p.challengeFrom == 0 || p.peerKey == nil || p.e.identity == nil {
		return nil
	}
	msg := binary.LittleEndian.AppendUint32(append([]byte{}, p.peerKey...), p.challengeFrom)
	kind := byte(0)
	if p.secVer&1 == 0 { // the peer only takes version 2: the signature also covers an address
		ip := p.e.publicIP()
		kind = identIPLocal
		if ip == nil {
			ip, kind = net.ParseIP(p.ip).To4(), identIPRemote
		}
		if ip == nil {
			ip, kind = net.IPv4zero.To4(), identIPNone
		}
		msg = append(append(msg, ip...), kind)
	}
	sig := p.e.identity.sign(msg)
	out := append([]byte{byte(len(sig))}, sig...)
	if kind != 0 {
		out = append(out, kind)
	}
	p.sigWanted = 0
	return p.send(ed2k.ProtoEmule, opSignature, out)
}

func (p *peer) onPublicKey(data []byte) error {
	if len(data) < 2 || int(data[0]) != len(data)-1 || p.e.identity == nil {
		return nil
	}
	key := data[1:]
	if _, err := parsePub(key); err != nil {
		return nil
	}
	if known := p.e.credits.key(p.userHash); known != nil && !bytes.Equal(known, key) {
		// Someone else used this user hash before, and proved it.
		p.ident.Store(identBad)
		p.e.identChanged(p)
		return nil
	}
	p.peerKey = append([]byte{}, key...)
	return p.sendSignature()
}

func (p *peer) onSignature(data []byte) error {
	if len(data) < 2 || len(data) > 250 || p.e.identity == nil {
		return nil
	}
	kind := byte(0)
	switch int(data[0]) {
	case len(data) - 1:
	case len(data) - 2:
		kind = data[len(data)-1]
	default:
		return nil
	}
	if p.challengeFor == 0 || p.peerKey == nil || p.ident.Load() != identNeeded {
		return nil // nothing asked, or already answered: one signature per connection
	}
	msg := binary.LittleEndian.AppendUint32(append([]byte{}, p.e.identity.pub...), p.challengeFor)
	p.challengeFor = 0
	switch kind {
	case 0:
	case identIPLocal: // the signer's address, as we see it
		ip := net.ParseIP(p.ip).To4()
		if ip == nil {
			return nil
		}
		msg = append(append(msg, ip...), kind)
	case identIPRemote: // our address, as the signer sees it
		ip := p.e.publicIP()
		if ip == nil {
			p.ident.Store(identNone) // cannot be checked: neither proved nor failed
			return nil
		}
		msg = append(append(msg, ip...), kind)
	case identIPNone:
		msg = append(msg, 0, 0, 0, 0, kind)
	default:
		return nil
	}
	if !verifySignature(p.peerKey, msg, data[1:1+int(data[0])]) {
		p.ident.Store(identFailed)
		p.e.identChanged(p)
		return nil
	}
	c := &p.e.credits
	c.mu.Lock()
	if r := c.rec(p.userHash); r.Key == nil {
		r.Key = p.peerKey
		c.dirty = true
	}
	c.mu.Unlock()
	p.ident.Store(identOK)
	p.e.identChanged(p)
	return nil
}

// identChanged carries a connection's identification result to its place
// in the upload queue, where it decides whether its credits count.
func (e *Engine) identChanged(p *peer) {
	counts := p.creditsCount()
	e.mu.Lock()
	for _, q := range e.upQueue {
		if q.p == p {
			q.credits = counts
		}
	}
	e.mu.Unlock()
	p.debugf("identification: %s", identNames[p.ident.Load()])
}

// publicIP is our address as others see it, when we know it: from a High
// ID or from Kad.
func (e *Engine) publicIP() net.IP {
	e.mu.Lock()
	st := e.srvState
	node := e.kad
	e.mu.Unlock()
	if st.Connected && st.HighID {
		return net.IPv4(byte(st.ClientID), byte(st.ClientID>>8), byte(st.ClientID>>16), byte(st.ClientID>>24)).To4()
	}
	if node != nil {
		if ip := net.ParseIP(node.Status().ExternalIP).To4(); ip != nil {
			return ip
		}
	}
	return nil
}

// creditsLoop saves the credit records now and then.
func (e *Engine) creditsLoop() {
	t := time.NewTicker(5 * time.Minute)
	defer t.Stop()
	for {
		select {
		case <-e.stop:
			e.credits.save(e.path("credits.json"))
			return
		case <-t.C:
			e.credits.save(e.path("credits.json"))
			e.saveSharePrefs()
		}
	}
}
