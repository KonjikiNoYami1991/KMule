package engine

import (
	"errors"
	"net"
	"sort"
	"strconv"
	"sync"
	"time"

	"kmule/internal/ed2k"
)

const (
	queuePurgeAfter = time.Hour // a queued peer that stops asking is dropped
	maxQueue        = 5000
	maxBlockRequest = 3 * ed2k.BlockSize
)

// upEntry is a peer waiting for an upload slot.
type upEntry struct {
	userHash ed2k.Hash
	ip       string
	port     int
	file     ed2k.Hash
	since    time.Time
	lastSeen time.Time
	p        *peer // the live connection, if any
	crypt    byte
	udpPort  uint16 // where its UDP reasks come from
	udpVer   byte
	dialing  bool
	name     string
	software string
	credits  bool      // its credit record counts: see creditsCount
	lastAsk  time.Time // when it last asked for its file, and the strikes for asking too often
	strikes  int
}

type upSession struct {
	sent  int64
	last  int64
	speed int64
	start time.Time
}

// limiter is a simple token bucket for the global upload limit.
type limiter struct {
	mu     sync.Mutex
	rate   float64 // bytes per second, 0 = unlimited
	tokens float64
	last   time.Time
}

func (l *limiter) set(kb int) {
	l.mu.Lock()
	l.rate, l.tokens, l.last = float64(kb)*1024, 0, time.Now()
	l.mu.Unlock()
}

func (l *limiter) wait(n int) {
	for {
		l.mu.Lock()
		if l.rate == 0 {
			l.mu.Unlock()
			return
		}
		now := time.Now()
		l.tokens = min(l.tokens+now.Sub(l.last).Seconds()*l.rate, l.rate)
		l.last = now
		if l.tokens >= float64(n) || l.tokens >= l.rate {
			l.tokens -= float64(n)
			l.mu.Unlock()
			return
		}
		need := (float64(n) - l.tokens) / l.rate
		l.mu.Unlock()
		time.Sleep(time.Duration(need*float64(time.Second)) + time.Millisecond)
	}
}

func (e *Engine) countRequest(f *offered) {
	if f.shared != nil {
		e.mu.Lock()
		f.shared.Requests++
		e.mu.Unlock()
	}
}

// requestUpload handles OP_STARTUPLOADREQ: give a slot if one is free,
// otherwise queue the peer and tell it its position.
func (e *Engine) requestUpload(p *peer) error {
	p.upRecent = nil // a new request for a slot starts a new session
	f := e.lookupOffered(p.upHash)
	if f == nil {
		return p.sendHash(ed2k.OpFileReqAnsNoFile, p.upHash)
	}
	e.mu.Lock()
	if e.bannedLocked(p.ip) {
		e.mu.Unlock()
		return nil // no answer: it finds out by waiting, like in eMule
	}
	if _, active := e.upActive[p]; active {
		e.mu.Unlock()
		p.upFile = f // the peer may go on with another file in the same session
		return p.send(ed2k.ProtoEdonkey, ed2k.OpAcceptUploadReq, nil)
	}
	var entry *upEntry
	for _, q := range e.upQueue {
		if q.userHash == p.userHash {
			entry = q
			break
		}
	}
	now := time.Now()
	if entry != nil && entry.file == p.upHash && !e.askedLocked(entry, now) {
		e.mu.Unlock()
		return nil
	}
	if entry == nil {
		if len(e.upQueue) >= maxQueue || (e.protectionOnLocked() && e.queuedFromLocked(p.ip) >= queuePerAddress) {
			e.mu.Unlock()
			return p.send(ed2k.ProtoEmule, ed2k.OpQueueRanking, make([]byte, 12)) // rank 0: queue full
		}
		entry = &upEntry{userHash: p.userHash, since: now, lastAsk: now}
		e.upQueue = append(e.upQueue, entry)
	}
	entry.ip, entry.port, entry.file, entry.lastSeen, entry.p = p.ip, p.port, p.upHash, now, p
	entry.crypt = p.crypt
	entry.udpPort, entry.udpVer = p.udpPort, p.udpVer
	entry.name, entry.software = p.name, p.software
	entry.credits = p.creditsCount()
	free := len(e.upActive) < e.slotsLocked() && !e.addressFullLocked(p.ip)
	first := e.sortedQueueLocked()[0] == entry
	rank := e.rankLocked(entry)
	e.mu.Unlock()
	if free && first {
		return e.grantSlot(p, entry)
	}
	var w ed2k.Writer
	w.U16(uint16(min(rank, 65535)))
	w.Write(make([]byte, 10))
	return p.send(ed2k.ProtoEmule, ed2k.OpQueueRanking, w.Bytes())
}

// score is what orders the queue: the seconds waited, multiplied by what
// the client's credits are worth and by the priority of the file it asks.
func (e *Engine) scoreLocked(q *upEntry, now time.Time) float64 {
	prio := ""
	if p := e.sharePrefs[q.file]; p != nil {
		prio = p.Priority
	}
	return now.Sub(q.since).Seconds() * e.credits.ratio(q.userHash, q.credits) * prioFactor(prio)
}

// sortedQueueLocked orders the queue: clients asking for a PowerShare
// file first, then by score, highest first; equal scores by who came
// first.
func (e *Engine) sortedQueueLocked() []*upEntry {
	q := append([]*upEntry(nil), e.upQueue...)
	now := time.Now()
	score := make(map[*upEntry]float64, len(q))
	power := make(map[*upEntry]bool, len(q))
	for _, x := range q {
		score[x] = e.scoreLocked(x, now)
		power[x] = e.powerSharedLocked(x.file)
	}
	sort.SliceStable(q, func(i, j int) bool {
		if power[q[i]] != power[q[j]] {
			return power[q[i]]
		}
		if score[q[i]] != score[q[j]] {
			return score[q[i]] > score[q[j]]
		}
		return q[i].since.Before(q[j].since)
	})
	return q
}

func (e *Engine) rankLocked(entry *upEntry) int {
	for i, q := range e.sortedQueueLocked() {
		if q == entry {
			return i + 1
		}
	}
	return 0
}

// grantSlot starts an upload session on p.
func (e *Engine) grantSlot(p *peer, entry *upEntry) error {
	f := e.lookupOffered(entry.file)
	e.mu.Lock()
	for i, q := range e.upQueue {
		if q == entry {
			e.upQueue = append(e.upQueue[:i], e.upQueue[i+1:]...)
			break
		}
	}
	if f == nil || len(e.upActive) >= e.slotsLocked() {
		e.mu.Unlock()
		return errProtocol
	}
	e.upActive[p] = &upSession{start: time.Now()}
	e.mu.Unlock()
	p.upFile, p.upHash = f, entry.file
	p.upOnce.Do(func() { go p.uploadLoop() })
	return p.send(ed2k.ProtoEdonkey, ed2k.OpAcceptUploadReq, nil)
}

// onRequestBlock queues a block the peer asked for, if it has a slot and the
// request is sane.
func (p *peer) onRequestBlock(h ed2k.Hash, start, end int64) {
	if p.upFile == nil || h != p.upHash || end <= start || end > p.upFile.size || end-start > maxBlockRequest {
		return
	}
	if p.upFile.parts != nil { // partial file: only verified parts may be sent
		for part := int(start / ed2k.PartSize); part <= int((end-1)/ed2k.PartSize); part++ {
			if !p.upFile.parts[part] {
				return
			}
		}
	}
	// Clients repeat the blocks they are still waiting for in every
	// request. Each block is sent once.
	want := span{start, end}
	for _, s := range p.upRecent {
		if s == want {
			return
		}
	}
	select {
	case p.upReqs <- upReq{p.upFile, p.upHash, want}:
		if p.upRecent = append(p.upRecent, want); len(p.upRecent) > 16 {
			p.upRecent = p.upRecent[1:]
		}
	default: // the peer asks faster than it reads; ignore the excess
	}
}

// upReq is one block to send. It carries its file, because a peer can move
// on to another file while earlier blocks are still being sent.
type upReq struct {
	file *offered
	hash ed2k.Hash
	rng  span
}

// uploadLoop sends the requested blocks. One runs per connection, for as
// long as the connection lives; blocks asked without a slot are dropped.
func (p *peer) uploadLoop() {
	e := p.e
	buf := make([]byte, uploadPacketSize)
	for {
		var req upReq
		select {
		case <-p.closed:
			return
		case req = <-p.upReqs:
		}
		large := req.file.size > 0xFFFFFFFF
		if p.dataComp {
			sent, err := p.sendCompressed(req, large)
			if err != nil {
				p.close()
				return
			}
			if sent {
				req.rng.start = req.rng.end // nothing left to send plain
			}
		}
		for off := req.rng.start; off < req.rng.end; {
			e.mu.Lock()
			sess := e.upActive[p]
			e.mu.Unlock()
			if sess == nil {
				break
			}
			n := int(min(int64(len(buf)), req.rng.end-off))
			if err := req.file.read(buf[:n], off); err != nil {
				e.Logf("cannot read %s for upload: %v", req.file.name, err)
				p.close()
				return
			}
			if testCorrupt.CompareAndSwap(1, 0) {
				buf[0] ^= 0xFF // lab only: one damaged byte, to try the repair of parts
			}
			e.limiter.wait(n)
			var w ed2k.Writer
			w.Hash(req.hash)
			var err error
			if large {
				w.U64(uint64(off))
				w.U64(uint64(off) + uint64(n))
				w.Write(buf[:n])
				err = p.send(ed2k.ProtoEmule, ed2k.OpSendingPart64, w.Bytes())
			} else {
				w.U32(uint32(off))
				w.U32(uint32(off) + uint32(n))
				w.Write(buf[:n])
				err = p.send(ed2k.ProtoEdonkey, ed2k.OpSendingPart, w.Bytes())
			}
			if err != nil {
				p.close()
				return
			}
			off += int64(n)
			e.mu.Lock()
			e.upBytes += int64(n)
			sess.sent += int64(n)
			p.credit(int64(n), 0)
			if req.file.shared != nil {
				req.file.shared.Uploaded += int64(n)
				e.sharePrefLocked(req.hash).Uploaded += int64(n)
				e.prefsDirty = true
			}
			e.mu.Unlock()
		}
		// After a full part, let the next peer in line have the slot.
		e.mu.Lock()
		sess := e.upActive[p]
		rotate := sess != nil && len(e.upQueue) > 0 && (sess.sent >= e.set.sessionBytes() || time.Since(sess.start) >= sessionMaxTime)
		e.mu.Unlock()
		if rotate {
			p.send(ed2k.ProtoEdonkey, ed2k.OpOutOfPartReqs, nil)
			e.endUpload(p, true)
		}
	}
}

// endUpload frees p's slot. With requeue the peer goes to the back of the
// queue, as after a completed session.
func (e *Engine) endUpload(p *peer, requeue bool) {
	e.mu.Lock()
	_, was := e.upActive[p]
	delete(e.upActive, p)
	for _, q := range e.upQueue {
		if q.p == p && !requeue {
			q.p = nil
		}
	}
	if was && requeue {
		now := time.Now()
		e.upQueue = append(e.upQueue, &upEntry{userHash: p.userHash, ip: p.ip, port: p.port, file: p.upHash, since: now, lastSeen: now, p: p, name: p.name, software: p.software, credits: p.creditsCount()})
	}
	e.mu.Unlock()
	if was {
		e.fillSlots()
	}
}

// fillSlots gives free slots to the peers that waited longest: on their
// open connection, or by connecting back to them.
func (e *Engine) fillSlots() {
	e.mu.Lock()
	free := e.slotsLocked() - len(e.upActive)
	var live []*upEntry
	var dial []*upEntry
	given := map[string]int{} // slots handed out in this round, by address
	for _, q := range e.sortedQueueLocked() {
		if free <= 0 {
			break
		}
		if given[q.ip] > 0 || e.addressFullLocked(q.ip) {
			continue // one address does not fill the slots
		}
		given[q.ip]++
		switch {
		case q.dialing:
			free--
		case q.p != nil:
			live = append(live, q)
			free--
		case q.port > 0:
			q.dialing = true
			dial = append(dial, q)
			free--
		}
	}
	e.mu.Unlock()
	for _, q := range live {
		if e.grantSlot(q.p, q) != nil {
			q.p.close()
		}
	}
	for _, q := range dial {
		go e.callBack(q)
	}
}

func (e *Engine) callBack(q *upEntry) {
	var c net.Conn
	err := errors.New("blocked by the IP filter")
	if e.online() && !e.blocked(q.ip) {
		c, err = net.DialTimeout("tcp", net.JoinHostPort(q.ip, strconv.Itoa(q.port)), connectTimeout)
	}
	if err != nil {
		e.mu.Lock()
		q.dialing, q.port = false, 0 // unreachable: it keeps its place and is served when it asks again
		e.mu.Unlock()
		return
	}
	e.mu.Lock()
	hash, crypt, mode := q.userHash, q.crypt, e.obfModeLocked()
	e.mu.Unlock()
	obf := wantObfuscation(mode, crypt, hash)
	var conn net.Conn = c
	if obf {
		conn, err = obfuscateOutgoing(c, hash)
	} else if mode == obfRequired {
		err = errPlainRefused
	}
	if err != nil {
		c.Close()
		e.mu.Lock()
		q.dialing, q.port = false, 0
		e.mu.Unlock()
		return
	}
	p := e.newPeer(conn, true)
	p.obfuscated = obf
	p.grant = q
	p.run()
	e.mu.Lock()
	q.dialing = false
	e.mu.Unlock()
}

func (e *Engine) purgeQueue() {
	e.mu.Lock()
	defer e.mu.Unlock()
	keep := e.upQueue[:0]
	for _, q := range e.upQueue {
		if time.Since(q.lastSeen) < queuePurgeAfter {
			keep = append(keep, q)
		}
	}
	e.upQueue = keep
	e.purgeProtectLocked()
}

// sendCompressed sends a requested block packed, if packing makes it
// smaller. sent is false when the block is to go out plain.
func (p *peer) sendCompressed(req upReq, large bool) (sent bool, err error) {
	e := p.e
	e.mu.Lock()
	sess := e.upActive[p]
	e.mu.Unlock()
	if sess == nil {
		return false, nil
	}
	data := make([]byte, req.rng.len())
	if err := req.file.read(data, req.rng.start); err != nil {
		e.Logf("cannot read %s for upload: %v", req.file.name, err)
		return false, err
	}
	z := compressBlock(req.file.name, data)
	if z == nil {
		return false, nil
	}
	for off := 0; off < len(z); {
		n := min(uploadPacketSize, len(z)-off)
		e.limiter.wait(n)
		var w ed2k.Writer
		w.Hash(req.hash)
		op := byte(opCompressedPart)
		if large {
			op = opCompressedPart64
			w.U64(uint64(req.rng.start))
		} else {
			w.U32(uint32(req.rng.start))
		}
		w.U32(uint32(len(z)))
		w.Write(z[off : off+n])
		if err := p.send(ed2k.ProtoEmule, op, w.Bytes()); err != nil {
			return true, err
		}
		off += n
		e.mu.Lock()
		e.upBytes += int64(n)
		e.mu.Unlock()
	}
	e.mu.Lock()
	sess.sent += req.rng.len() // the session is measured in file data, not in bytes on the wire
	p.credit(req.rng.len(), 0)
	if req.file.shared != nil {
		req.file.shared.Uploaded += req.rng.len()
	}
	e.mu.Unlock()
	return true, nil
}
