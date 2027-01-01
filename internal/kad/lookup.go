package kad

import (
	"net"
	"sort"
	"strings"
	"time"
	"unicode"

	"kmule/internal/ed2k"
)

const (
	alpha         = 3
	lookupTime    = 25 * time.Second
	answerTimeout = 3 * time.Second
	resultsWait   = 6 * time.Second
)

type answer struct {
	from     net.IP
	contacts []*contact
}

type lookup struct {
	target  ID
	answers chan answer
}

type candidate struct {
	c        *contact
	sent     time.Time
	answered bool
}

// lookup walks through the network toward target. act, when given, runs
// for up to maxActs nodes that answered and are close enough to the target
// to be responsible for it. It returns how many nodes act ran for.
func (n *Node) lookup(target ID, kind byte, act func(c *contact)) int {
	acted, _ := n.walk(target, kind, act)
	return acted
}

// walk is lookup, and also returns every node the walk heard of, asked or
// not.
func (n *Node) walk(target ID, kind byte, act func(c *contact)) (int, map[string]*candidate) {
	const maxActs = 10
	cands := map[string]*candidate{}
	for _, c := range n.closest(target, 50, false, nil) {
		cands[c.IP.String()] = &candidate{c: c}
	}
	if len(cands) == 0 {
		return 0, cands
	}
	l := &lookup{target: target, answers: make(chan answer, 64)}
	n.mu.Lock()
	n.lookups[target] = append(n.lookups[target], l)
	n.mu.Unlock()
	defer func() {
		n.mu.Lock()
		list := n.lookups[target]
		for i, o := range list {
			if o == l {
				list = append(list[:i], list[i+1:]...)
				break
			}
		}
		if len(list) == 0 {
			delete(n.lookups, target)
		} else {
			n.lookups[target] = list
		}
		n.mu.Unlock()
	}()

	acted := 0
	deadline := time.Now().Add(lookupTime)
	for time.Now().Before(deadline) {
		// The ten closest candidates that have not failed are the frontier.
		list := make([]*candidate, 0, len(cands))
		for _, cd := range cands {
			if cd.answered || cd.sent.IsZero() || time.Since(cd.sent) < answerTimeout {
				list = append(list, cd)
			}
		}
		sort.Slice(list, func(i, j int) bool {
			return closer(distance(list[i].c.ID, target), distance(list[j].c.ID, target))
		})
		if len(list) > bucketSize {
			list = list[:bucketSize]
		}
		inFlight := 0
		for _, cd := range list {
			if !cd.answered && !cd.sent.IsZero() {
				inFlight++
			}
		}
		for _, cd := range list {
			if inFlight >= alpha {
				break
			}
			if cd.sent.IsZero() {
				var w ed2k.Writer
				w.U8(kind)
				w.Write(target[:])
				w.Write(cd.c.ID[:])
				n.sendTo(cd.c, opReq, w.Bytes())
				cd.sent = time.Now()
				inFlight++
			}
		}
		if inFlight == 0 {
			break
		}
		select {
		case <-n.stop:
			return acted, cands
		case <-time.After(500 * time.Millisecond):
		case a := <-l.answers:
			cd := cands[a.from.String()]
			if cd == nil || cd.answered {
				continue
			}
			cd.answered = true
			for _, c := range a.contacts {
				if c.ID != n.id && cands[c.IP.String()] == nil {
					cands[c.IP.String()] = &candidate{c: c}
				}
			}
			if act != nil && acted < maxActs && n.mayStore2(cd.c, target) {
				n.mu.Lock()
				if known := n.byIP[cd.c.IP.String()]; known != nil && known.ID == cd.c.ID {
					cd.c = known // the table's copy has the verify key
				}
				n.mu.Unlock()
				act(cd.c)
				acted++
			}
		}
	}
	return acted, cands
}

// mayStore2 says whether a node is responsible for a target.
func (n *Node) mayStore2(c *contact, target ID) bool {
	return inTolerance(distance(c.ID, target)) || n.lan(c.IP)
}

// Source is a client that has a file, as found in Kad.
type Source struct {
	IP       string
	TCP      uint16
	UserHash ed2k.Hash
	Crypt    byte

	// A source behind a firewall cannot be connected to. Its buddy is asked
	// to make it connect to us instead.
	Firewalled bool
	BuddyIP    string
	BuddyPort  uint16
	BuddyID    ID

	// A firewalled source whose UDP port is open needs no buddy: one UDP
	// packet to IP and UDP, the direct callback, makes it connect to us.
	Direct bool
	UDP    uint16
}

// onResults registers a handler for search results about target while fn
// runs, and for a short time after, since answers trickle in.
func (n *Node) onResults(target ID, cb func(ID, []Tag), fn func() int) int {
	// Several searches may wait on one target: two keyword searches that
	// share their longest word. Each gets every answer and keeps its own.
	mine := &cb
	n.mu.Lock()
	n.searches[target] = append(n.searches[target], mine)
	n.mu.Unlock()
	asked := fn()
	if asked > 0 {
		select {
		case <-n.stop:
		case <-time.After(resultsWait):
		}
	}
	n.mu.Lock()
	left := n.searches[target][:0:0]
	for _, one := range n.searches[target] {
		if one != mine {
			left = append(left, one)
		}
	}
	if len(left) == 0 {
		delete(n.searches, target)
	} else {
		n.searches[target] = left
	}
	n.mu.Unlock()
	return asked
}

// FindSources looks for clients that have the file and calls found for
// each one that can be reached directly. It returns when the search is
// over, with the number of nodes that were asked.
func (n *Node) FindSources(file ed2k.Hash, size int64, found func(Source)) int {
	target := FromHash(file)
	handle := func(id ID, tags []Tag) {
		typ := tagInt(tags, tagSourceType)
		ip, port := ipFromNumber(uint32(tagInt(tags, tagSourceIP))), tagInt(tags, tagSourcePort)
		src := Source{IP: ip.String(), TCP: uint16(port), UserHash: id.Hash(), Crypt: byte(tagInt(tags, tagEncryption)) & 0x07}
		switch typ {
		case 1, 4: // clients with an open port
			if port == 0 || port > 65535 || !n.goodIP(ip) {
				return
			}
		case 3, 5: // behind a firewall, reachable through a buddy
			if !readBuddy(tags, &src) || !n.goodIP(net.ParseIP(src.BuddyIP).To4()) || src.BuddyID == n.BuddyID() {
				n.debugf("firewalled source without a usable buddy: %+v", tags)
				return
			}
		case 6: // behind a firewall, with an open UDP port: direct callback
			udp := tagInt(tags, tagSourceUDP)
			if tagInt(tags, tagEncryption)&0x08 == 0 || udp == 0 || udp > 65535 || port == 0 || port > 65535 || !n.goodIP(ip) {
				return
			}
			src.Firewalled, src.Direct, src.UDP = true, true, uint16(udp)
		default:
			return
		}
		found(src)
	}
	// What other nodes stored here counts too: we may be one of the nodes
	// responsible for this file.
	for _, e := range n.index.sources(target, uint64(size)) {
		handle(e.id, e.tags)
	}
	return n.onResults(target, handle, func() int {
		return n.lookup(target, findValue, func(c *contact) {
			var w ed2k.Writer
			w.Write(target[:])
			w.U16(0)
			w.U64(uint64(size))
			n.sendTo(c, opSearchSrcReq, w.Bytes())
		})
	})
}

// PublishSource tells the nodes responsible for the file that we have it.
// It returns how many nodes confirmed.
func (n *Node) PublishSource(file ed2k.Hash, size int64) int {
	target := FromHash(file)
	typ := uint64(1)
	if size > 0xFFFFFFFF {
		typ = 4
	}
	tags := []Tag{intTag(tagSourceType, typ), intTag(tagSourcePort, uint64(n.cfg.TCPPort)), intTag(tagFileSize, uint64(size)), intTag(tagEncryption, uint64(n.cfg.Crypt()))}
	if n.DirectCallback() {
		// Type 6 says: send me a UDP packet and I connect to you. The
		// crypt options carry the flag that we take such packets.
		tags[0], tags[3] = intTag(tagSourceType, 6), intTag(tagEncryption, uint64(n.cfg.Crypt()|0x08))
	} else if n.Firewalled() {
		// Types 3 and 5 say: ask my buddy. Without a buddy nobody could reach us.
		buddy := n.buddyTags()
		if buddy == nil {
			return 0
		}
		tags[0] = intTag(tagSourceType, typ+2-typ/4) // 1 becomes 3, 4 becomes 5
		tags = append(tags, buddy...)
	}
	me := FromHash(n.cfg.UserHash)
	return n.publish(target, func(c *contact) {
		var w ed2k.Writer
		w.Write(target[:])
		w.Write(me[:])
		writeTags(&w, tags)
		n.sendTo(c, opPublishSrcReq, w.Bytes())
	})
}

func (n *Node) publish(target ID, act func(c *contact)) int {
	n.mu.Lock()
	delete(n.stores, target)
	n.mu.Unlock()
	if n.lookup(target, findStore, act) > 0 {
		select {
		case <-n.stop:
		case <-time.After(3 * time.Second):
		}
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	stored := n.stores[target]
	delete(n.stores, target)
	return stored
}

// KeyFile is a file as keyword searches see it.
type KeyFile struct {
	Hash    ed2k.Hash
	Name    string
	Size    int64
	Sources int
}

// KeywordID is the Kad ID of a keyword.
func KeywordID(word string) ID {
	return FromHash(ed2k.MD4Sum([]byte(strings.ToLower(word))))
}

// Keywords splits a file name or a query into the words that Kad indexes:
// lower case, at least three bytes long.
func Keywords(text string) []string {
	seen := map[string]bool{}
	var out []string
	for _, w := range strings.FieldsFunc(strings.ToLower(text), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	}) {
		if len(w) >= 3 && !seen[w] {
			seen[w] = true
			out = append(out, w)
		}
	}
	return out
}

// SearchKeyword finds files published under a keyword. terms, when not
// empty, is a search expression the names must also satisfy: the nodes
// apply it, so that a common keyword does not fill the answer with
// other files.
func (n *Node) SearchKeyword(word string, terms []byte, found func(KeyFile)) int {
	target := KeywordID(word)
	return n.onResults(target, func(id ID, tags []Tag) {
		name, size := tagStr(tags, tagFileName), tagInt(tags, tagFileSize)
		if name != "" && size > 0 {
			found(KeyFile{Hash: id.Hash(), Name: name, Size: int64(size), Sources: int(tagInt(tags, tagSources))})
		}
	}, func() int {
		return n.lookup(target, findValue, func(c *contact) {
			var w ed2k.Writer
			w.Write(target[:])
			if len(terms) > 0 {
				w.U16(0x8000) // an expression follows
				w.Write(terms)
			} else {
				w.U16(0)
			}
			n.sendTo(c, opSearchKeyReq, w.Bytes())
		})
	})
}

// PublishKeyword stores files under a keyword, at most 150 of them.
func (n *Node) PublishKeyword(word string, files []KeyFile) int {
	target := KeywordID(word)
	if len(files) > 150 {
		files = files[:150]
	}
	return n.publish(target, func(c *contact) {
		for rest := files; len(rest) > 0; {
			batch := rest[:min(50, len(rest))]
			rest = rest[len(batch):]
			var w ed2k.Writer
			w.Write(target[:])
			w.U16(uint16(len(batch)))
			for _, f := range batch {
				id := FromHash(f.Hash)
				w.Write(id[:])
				writeTags(&w, []Tag{strTag(tagFileName, f.Name), intTag(tagFileSize, uint64(f.Size)), intTag(tagSources, uint64(max(f.Sources, 1)))})
			}
			n.sendTo(c, opPublishKeyReq, w.Bytes())
		}
	})
}
