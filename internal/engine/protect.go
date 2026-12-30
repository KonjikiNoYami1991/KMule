package engine

import (
	"encoding/json"
	"net"
	"os"
	"sort"
	"strconv"
	"time"

	"kmule/internal/ed2k"
)

// Protection against clients that take without playing by the rules.
// Every rule here looks at what a client does, never at its name or at
// the mod it says it is: lists of names age badly and hit honest users,
// which is what the old string-based anti-leech filters were blamed for.
//
// A client that breaks a rule is refused upload for two hours (eMule's
// ban time). It is not hidden from: we still answer its other requests
// and still download from it, except when the rule is about bad data.

const (
	banTime = 2 * time.Hour

	// eMule's rule on asking too often: a client asks again for the same
	// file every 29 minutes or so; asking sooner than this is a strike, an
	// ask on time takes one strike away, and four strikes are a ban.
	minAskGap  = 590 * time.Second
	askStrikes = 4

	queuePerAddress = 3 // clients of one address waiting in the queue

	// A client is one user hash at one address and port. More than this
	// many different hashes there within the hour is someone shedding its
	// identity to start over with a clean record.
	hashChangesAllowed = 3

	// Of the blocks a client sent for a part that then needed repair, this
	// share being damaged, and at least two blocks, is no accident.
	corruptPercent = 32
)

type banRec struct {
	until  time.Time
	reason string // own_hash, hash_changes, aggressive, corrupt_data
	name   string
}

type hashSeen struct {
	last    ed2k.Hash
	changes []time.Time
}

// BanInfo is one refused client as the interface shows it.
type BanInfo struct {
	Address string `json:"address"`
	Name    string `json:"name"`
	Reason  string `json:"reason"`
	Seconds int64  `json:"seconds"` // until it ends
}

func (e *Engine) protectionOnLocked() bool { return !e.set.ProtectionOff }

// banLocked refuses a client for the ban time and drops it from the queue.
func (e *Engine) banLocked(ip, name, reason string) {
	if !e.protectionOnLocked() {
		return
	}
	if e.bans == nil {
		e.bans = map[string]*banRec{}
	}
	if b := e.bans[ip]; b != nil && time.Now().Before(b.until) {
		return
	}
	e.bans[ip] = &banRec{until: time.Now().Add(banTime), reason: reason, name: name}
	e.bansDirty = true
	go e.saveBans()
	keep := e.upQueue[:0]
	for _, q := range e.upQueue {
		if q.ip != ip {
			keep = append(keep, q)
		}
	}
	e.upQueue = keep
	go e.Logf("protection: %s (%s) gets no upload for %d hours: %s", ip, name, int(banTime.Hours()), banReasons[reason])
}

var banReasons = map[string]string{
	"own_hash":     "it presents our own user hash",
	"hash_changes": "it keeps changing its user hash",
	"aggressive":   "it asks for the same file far more often than the protocol allows",
	"corrupt_data": "it sent damaged data",
}

func (e *Engine) bannedLocked(ip string) bool {
	b := e.bans[ip]
	if b == nil {
		return false
	}
	if time.Now().After(b.until) || !e.protectionOnLocked() {
		delete(e.bans, ip)
		return false
	}
	return true
}

// Unban lifts a ban by hand.
func (e *Engine) Unban(ip string) {
	e.mu.Lock()
	delete(e.bans, ip)
	e.bansDirty = true
	e.mu.Unlock()
	e.saveBans()
}

type banFile struct {
	Until  int64  `json:"until"`
	Reason string `json:"reason"`
	Name   string `json:"name,omitempty"`
}

// loadBans brings back the bans that had not run out at the last stop.
func (e *Engine) loadBans() {
	b, err := os.ReadFile(e.path("bans.json"))
	if err != nil {
		return
	}
	var in map[string]banFile
	if json.Unmarshal(b, &in) != nil {
		return
	}
	e.bans = map[string]*banRec{}
	now := time.Now()
	for ip, f := range in {
		until := time.Unix(f.Until, 0)
		if net.ParseIP(ip) != nil && until.After(now) && until.Before(now.Add(banTime+time.Minute)) && banReasons[f.Reason] != "" {
			e.bans[ip] = &banRec{until: until, reason: f.Reason, name: ed2k.SafeName(f.Name)}
		}
	}
}

func (e *Engine) saveBans() {
	e.mu.Lock()
	if !e.bansDirty || e.dataDir == "" {
		e.mu.Unlock()
		return
	}
	out := map[string]banFile{}
	now := time.Now()
	for ip, b := range e.bans {
		if b.until.After(now) {
			out[ip] = banFile{b.until.Unix(), b.reason, b.name}
		}
	}
	e.bansDirty = false
	e.mu.Unlock()
	if b, err := json.Marshal(out); err == nil {
		writeFileAtomic(e.path("bans.json"), b, 0o600)
	}
}

// Banned lists the clients refused right now.
func (e *Engine) Banned() []BanInfo {
	e.mu.Lock()
	defer e.mu.Unlock()
	out := []BanInfo{}
	now := time.Now()
	for ip, b := range e.bans {
		if now.Before(b.until) {
			out = append(out, BanInfo{Address: ip, Name: b.name, Reason: b.reason, Seconds: int64(b.until.Sub(now).Seconds())})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Address < out[j].Address })
	return out
}

// helloCheck looks at who a peer says it is. It returns false when the
// connection is not worth keeping.
func (e *Engine) helloCheck(p *peer, listenPort int) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	if !e.protectionOnLocked() {
		return true
	}
	if p.userHash == e.set.UserHash && p.userHash != (ed2k.Hash{}) {
		e.banLocked(p.ip, p.name, "own_hash")
		return false
	}
	if p.userHash == (ed2k.Hash{}) || listenPort == 0 {
		return true
	}
	if e.hashSeen == nil {
		e.hashSeen = map[string]*hashSeen{}
	}
	key := net.JoinHostPort(p.ip, strconv.Itoa(listenPort))
	now := time.Now()
	s := e.hashSeen[key]
	if s == nil {
		e.hashSeen[key] = &hashSeen{last: p.userHash}
		return true
	}
	if s.last != p.userHash {
		s.last = p.userHash
		keep := s.changes[:0]
		for _, t := range s.changes {
			if now.Sub(t) < time.Hour {
				keep = append(keep, t)
			}
		}
		s.changes = append(keep, now)
		if len(s.changes) > hashChangesAllowed {
			e.banLocked(p.ip, p.name, "hash_changes")
		}
	}
	return true
}

// askedLocked applies the rule on asking too often to a queued client
// that asks again for the same file. It returns false when the client
// was banned by it.
func (e *Engine) askedLocked(q *upEntry, now time.Time) bool {
	if !e.protectionOnLocked() || reaskInterval < minAskGap { // the lab shortens the interval
		q.lastAsk = now
		return true
	}
	if !q.lastAsk.IsZero() && now.Sub(q.lastAsk) < minAskGap {
		if q.strikes++; q.strikes >= askStrikes {
			e.banLocked(q.ip, q.name, "aggressive")
			return false
		}
	} else if q.strikes > 0 {
		q.strikes--
	}
	q.lastAsk = now
	return true
}

// queuedFromLocked counts the clients of an address in the queue.
func (e *Engine) queuedFromLocked(ip string) int {
	n := 0
	for _, q := range e.upQueue {
		if q.ip == ip {
			n++
		}
	}
	return n
}

// purgeProtectLocked forgets what is over.
func (e *Engine) purgeProtectLocked() {
	now := time.Now()
	for ip, b := range e.bans {
		if now.After(b.until) {
			delete(e.bans, ip)
		}
	}
	for k, s := range e.hashSeen {
		if len(s.changes) == 0 || now.Sub(s.changes[len(s.changes)-1]) > time.Hour {
			if len(e.hashSeen) > 10000 || len(s.changes) > 0 {
				delete(e.hashSeen, k)
			}
		}
	}
}

// corruptSenders is called after a part was repaired: it knows which
// blocks were damaged and who sent each block. Whoever sent a large share
// of damaged blocks is refused and no longer used for this file.
func (e *Engine) corruptSenders(d *Download, sent, bad map[string]int) {
	for ip, n := range bad {
		if n < 2 || n*100 < corruptPercent*sent[ip] {
			continue
		}
		e.mu.Lock()
		on := e.protectionOnLocked()
		e.banLocked(ip, "", "corrupt_data")
		e.mu.Unlock()
		if !on {
			continue
		}
		d.mu.Lock()
		for _, s := range d.sources {
			if host, _, err := net.SplitHostPort(s.addr); err == nil && host == ip {
				s.state, s.nextTry = srcFailed, time.Now().Add(banTime)
			}
		}
		d.mu.Unlock()
	}
}
