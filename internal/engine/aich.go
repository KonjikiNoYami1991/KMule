package engine

import (
	"crypto/sha1"
	"encoding/binary"
	"os"
	"sync/atomic"
	"time"

	"kmule/internal/ed2k"
)

// AICH: when a part fails its check, the blocks of 180 KB that are fine
// are kept and only the damaged ones are downloaded again. For that a
// source that has the whole file sends the part's block hashes, which are
// checked against the root of the file's hash tree. The root comes from
// the link, or from the sources themselves once enough of them agree.

const (
	opAICHRequest     = 0x9B // file hash, part, root
	opAICHAnswer      = 0x9C // file hash, part, root, recovery data; the file hash alone = no
	opAICHFileHashAns = 0x9D // file hash, root
	opAICHFileHashReq = 0x9E // file hash

	// A root reported by sources is believed when this many addresses
	// reported the same one and they are this share of all who reported:
	// eMule's rule.
	aichTrustIPs     = 10
	aichTrustPercent = 92

	aichAnswerWait = 45 * time.Second
)

// For the lab: with KMULE_TEST_CORRUPT_UPLOAD=1 the first piece of data
// uploaded goes out with one byte changed, with KMULE_TEST_CORRUPT_DOWNLOAD=1
// the first piece received is stored with one byte changed.
var testCorrupt, testCorruptDown atomic.Int32

func init() {
	if os.Getenv("KMULE_TEST_CORRUPT_UPLOAD") == "1" {
		testCorrupt.Store(1)
	}
	if os.Getenv("KMULE_TEST_CORRUPT_DOWNLOAD") == "1" {
		testCorruptDown.Store(1)
	}
}

// peerAICH is what a connection knows about AICH. Other goroutines read
// it when they look for someone to ask, hence the atomics.
type peerAICH struct {
	can   atomic.Bool                   // the peer announced AICH in its hello
	root  atomic.Pointer[ed2k.AICHHash] // the root it reported for the file we get from it
	of    atomic.Pointer[Download]
	asked atomic.Int32 // part we wait recovery data for, plus one
}

// askAICHRoot asks the peer which root it has for the file.
func (p *peer) askAICHRoot() {
	if p.aich.can.Load() && p.dl != nil && p.dl.Size > ed2k.BlockSize {
		p.send(ed2k.ProtoEmule, opAICHFileHashReq, p.dl.Hash[:])
	}
}

func (p *peer) onAICHFileHashAns(data []byte) error {
	if len(data) < 16+sha1.Size {
		return errProtocol
	}
	var h ed2k.Hash
	var root ed2k.AICHHash
	copy(h[:], data)
	copy(root[:], data[16:])
	if p.dl == nil || h != p.dl.Hash {
		return nil
	}
	p.aich.of.Store(p.dl)
	p.aich.root.Store(&root)
	if p.dl.aichVote(root, p.ip) {
		p.e.Logf("%s: %d sources agree on the AICH hash, parts can now be repaired", p.dl.Name, aichTrustIPs)
	}
	return nil
}

// aichVote counts a root reported by a source. It returns true when this
// report made the root trusted.
func (d *Download) aichVote(root ed2k.AICHHash, ip string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.AICHTrusted {
		return false
	}
	if d.aichVotes == nil {
		d.aichVotes = map[string]ed2k.AICHHash{}
	}
	d.aichVotes[ip] = root // one voice per address
	count := map[ed2k.AICHHash]int{}
	var best ed2k.AICHHash
	for _, r := range d.aichVotes {
		count[r]++
		if count[r] > count[best] {
			best = r
		}
	}
	d.AICH = &best
	if count[best] >= aichTrustIPs && 100*count[best]/len(d.aichVotes) >= aichTrustPercent {
		d.AICHTrusted = true
		d.save()
		return true
	}
	return false
}

func (p *peer) onAICHFileHashReq(data []byte) error {
	if len(data) < 16 {
		return errProtocol
	}
	var h ed2k.Hash
	copy(h[:], data)
	p.e.mu.Lock()
	sf := p.e.shared[h]
	p.e.mu.Unlock()
	if sf == nil || sf.AICH == nil || !p.aich.can.Load() {
		return nil
	}
	return p.send(ed2k.ProtoEmule, opAICHFileHashAns, append(h[:], sf.AICH.Root[:]...))
}

// onAICHRequest sends the recovery data of a part of a file we have
// complete: the part's block hashes are computed from the file.
func (p *peer) onAICHRequest(data []byte) error {
	if len(data) != 16+2+sha1.Size {
		return errProtocol
	}
	var h ed2k.Hash
	var root ed2k.AICHHash
	copy(h[:], data)
	part := int(binary.LittleEndian.Uint16(data[16:]))
	copy(root[:], data[18:])
	no := func() error { return p.send(ed2k.ProtoEmule, opAICHAnswer, h[:]) }
	p.e.mu.Lock()
	sf := p.e.shared[h]
	p.e.mu.Unlock()
	if sf == nil || sf.AICH == nil || sf.AICH.Root != root || !ed2k.AICHRecoverable(sf.Size, part) {
		return no()
	}
	if time.Since(p.aichServed) < 10*time.Second { // each answer reads a whole part from disk
		return no()
	}
	p.aichServed = time.Now()
	buf := make([]byte, partLen(sf.Size, part))
	f, err := os.Open(sf.Path)
	if err != nil {
		return no()
	}
	_, err = f.ReadAt(buf, int64(part)*ed2k.PartSize)
	f.Close()
	if err != nil {
		return no()
	}
	rec, err := sf.AICH.Recovery(sf.Size, part, ed2k.AICHBlocks(buf))
	if err != nil {
		return no()
	}
	out := append(append([]byte{}, data...), rec...)
	p.debugf("sending AICH recovery data for part %d of %s", part, sf.Name)
	return p.send(ed2k.ProtoEmule, opAICHAnswer, out)
}

// recoverPart is called when a part failed its check and was kept for
// repair: it asks a source for the part's recovery data.
func (e *Engine) recoverPart(d *Download, part int) {
	d.mu.Lock()
	root := d.AICH
	d.mu.Unlock()
	var w ed2k.Writer
	w.Hash(d.Hash)
	w.U16(uint16(part))
	w.Write(root[:])
	e.mu.Lock()
	var ask []*peer
	for q := range e.peers {
		if r := q.aich.root.Load(); r != nil && *r == *root && q.aich.of.Load() == d && q.aich.asked.Load() == 0 {
			ask = append(ask, q)
		}
	}
	e.mu.Unlock()
	for _, q := range ask {
		if !q.aich.asked.CompareAndSwap(0, int32(part)+1) {
			continue
		}
		if q.send(ed2k.ProtoEmule, opAICHRequest, w.Bytes()) == nil {
			time.AfterFunc(aichAnswerWait, func() {
				q.aich.asked.CompareAndSwap(int32(part)+1, 0)
				if d.recoveryOver(part, nil) {
					e.Logf("%s: no recovery data came for part %d, it will be downloaded again as a whole", d.Name, part)
				}
			})
			return
		}
		q.aich.asked.Store(0)
	}
	if d.recoveryOver(part, nil) {
		e.Logf("%s: no connected source can send recovery data for part %d, it will be downloaded again as a whole", d.Name, part)
	}
}

func (p *peer) onAICHAnswer(data []byte) error {
	asked := int(p.aich.asked.Swap(0)) - 1
	d := p.aich.of.Load()
	if asked < 0 || d == nil {
		return errProtocol // nothing was asked
	}
	fail := func(why string) error {
		if d.recoveryOver(asked, nil) {
			p.e.Logf("%s: %s for part %d, it will be downloaded again as a whole", d.Name, why, asked)
		}
		return nil
	}
	if len(data) <= 16 {
		return fail("the source has no recovery data")
	}
	d.mu.Lock()
	root := d.AICH
	d.mu.Unlock()
	if len(data) < 16+2+sha1.Size || string(data[:16]) != string(d.Hash[:]) || int(binary.LittleEndian.Uint16(data[16:])) != asked ||
		root == nil || string(data[18:18+sha1.Size]) != string(root[:]) {
		return fail("the answer is about something else")
	}
	blocks, err := ed2k.AICHVerifyRecovery(d.Size, asked, *root, data[18+sha1.Size:])
	if err != nil {
		return fail("the recovery data is not valid")
	}
	bad, total, ok := d.repair(asked, blocks)
	switch {
	case !ok:
	case bad == 0:
		// Every block is fine by AICH and still the part fails: the two
		// hashes disagree about this file.
		return fail("the recovery data finds nothing wrong")
	default:
		p.e.Logf("%s: part %d had %d damaged blocks out of %d; the rest is kept", d.Name, asked, bad, total)
		d.mu.Lock()
		who := d.lastBlame
		d.mu.Unlock()
		p.e.corruptSenders(d, who.sent, who.bad)
	}
	return nil
}

// trustedAICH is the root to put in links. Call with d.mu held.
func (d *Download) trustedAICH() *ed2k.AICHHash {
	if d.AICHTrusted {
		return d.AICH
	}
	return nil
}

// keepForRecovery says whether a part that failed its check can be
// repaired, and marks it as waiting for recovery data. Call with d.mu held.
func (d *Download) keepForRecovery(part int) bool {
	if d.AICH == nil || !d.AICHTrusted || !ed2k.AICHRecoverable(d.Size, part) || d.repaired[part] {
		return false
	}
	if d.recovering == nil {
		d.recovering = map[int]bool{}
	}
	d.recovering[part] = true
	return true
}

func (d *Download) isRecovering(part int) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.recovering[part]
}

// recoveryOver ends the wait for a part's recovery data. Without block
// states the whole part is given back for download. It returns false when
// the part was not waiting any more.
func (d *Download) recoveryOver(part int, states []uint8) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.recovering[part] {
		return false
	}
	delete(d.recovering, part)
	if states == nil {
		delete(d.blocks, part)
	} else {
		d.blocks[part] = states
	}
	return true
}

// noteSender remembers who sent a block, for the day its part needs repair.
func (d *Download) noteSender(r blockRef, ip string) {
	d.mu.Lock()
	if d.blockFrom == nil {
		d.blockFrom = map[blockRef]string{}
	}
	d.blockFrom[r] = ip
	d.mu.Unlock()
}

// blame counts, for the last repaired part, how many blocks each sender
// sent and how many of them were damaged.
type blame struct{ sent, bad map[string]int }

// repair compares the blocks of a part with their hashes and gives back
// only the damaged ones.
func (d *Download) repair(part int, hashes []ed2k.AICHHash) (bad, total int, ok bool) {
	if !d.isRecovering(part) {
		return 0, 0, false
	}
	d.mu.Lock()
	f := d.file
	d.mu.Unlock()
	if f == nil {
		return 0, 0, false
	}
	buf := make([]byte, partLen(d.Size, part))
	if _, err := f.ReadAt(buf, int64(part)*ed2k.PartSize); err != nil {
		d.recoveryOver(part, nil)
		return 0, 0, false
	}
	have := ed2k.AICHBlocks(buf)
	if len(have) != len(hashes) {
		d.recoveryOver(part, nil)
		return 0, 0, false
	}
	states := make([]uint8, len(have))
	var kept int64
	for i := range have {
		if have[i] == hashes[i] {
			states[i] = blockDone
			kept += blockRange(d.Size, part, i).len()
		} else {
			bad++
		}
	}
	if bad == 0 {
		return 0, len(have), true
	}
	if !d.recoveryOver(part, states) {
		return 0, 0, false
	}
	d.mu.Lock()
	d.lastBlame = blame{map[string]int{}, map[string]int{}}
	for i := range states {
		if ip := d.blockFrom[blockRef{part, i}]; ip != "" {
			d.lastBlame.sent[ip]++
			if states[i] != blockDone {
				d.lastBlame.bad[ip]++
			}
		}
	}
	d.Saved += kept
	if d.repaired == nil {
		d.repaired = map[int]bool{}
	}
	d.repaired[part] = true // if it fails again, download it whole
	d.mu.Unlock()
	return bad, len(have), true
}
