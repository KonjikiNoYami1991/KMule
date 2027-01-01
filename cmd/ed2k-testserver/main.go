// ed2k-testserver is a minimal eD2K server for testing clients without the
// public network: it logs clients in, remembers the files they offer, and
// answers source requests and keyword searches from that list. It gives
// every client a High ID and does no checks, so it is not for real use.
package main

import (
	"bufio"
	"crypto/md5"
	"crypto/rand"
	"crypto/rc4"
	"encoding/binary"
	"flag"
	"io"
	"log"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"

	"kmule/internal/ed2k"
	"kmule/internal/engine"
)

type client struct {
	id    uint32
	port  uint16
	crypt byte      // crypt options the client announced at login
	hash  ed2k.Hash // its user hash, given to others for obfuscation
}

type file struct {
	name    string
	size    uint64
	sources map[client]bool
}

var (
	mu    sync.Mutex
	files = map[ed2k.Hash]*file{}
	// Clients whose port the server could not reach get a Low ID, a small
	// number in place of their address; others reach them only by asking
	// the server to make them call back.
	lowIDs  = map[uint32]net.Conn{}
	nextLow = uint32(1000)
	writeMu sync.Mutex
	tcpPort int
)

// fakes makes the server behave like the spam servers of the real network:
// whatever is searched, it answers with a file of that name that nobody has.
var fakes = flag.Bool("fakes", false, "answer every search with a made-up file as well")

func main() {
	listen := flag.String("listen", ":4661", "address to listen on")
	flag.Parse()
	ln, err := net.Listen("tcp", *listen)
	if err != nil {
		log.Fatal(err)
	}
	log.Printf("test server listening on %s", *listen)
	_, portStr, _ := net.SplitHostPort(*listen)
	tcpPort, _ = strconv.Atoi(portStr)
	go serveUDP(*listen)
	go serveObfuscated()
	for {
		c, err := ln.Accept()
		if err != nil {
			log.Fatal(err)
		}
		go serve(c)
	}
}

func send(c net.Conn, opcode byte, data []byte) {
	writeMu.Lock()
	defer writeMu.Unlock()
	c.Write(ed2k.Packet{Proto: ed2k.ProtoEdonkey, Opcode: opcode, Data: data}.Bytes())
}

func serve(c net.Conn) {
	defer c.Close()
	host, _, _ := net.SplitHostPort(c.RemoteAddr().String())
	ip := net.ParseIP(host).To4()
	if ip == nil {
		return
	}
	me := client{id: uint32(ip[0]) | uint32(ip[1])<<8 | uint32(ip[2])<<16 | uint32(ip[3])<<24}
	defer func() {
		mu.Lock()
		if lowIDs[me.id] == c {
			delete(lowIDs, me.id)
		}
		for _, f := range files {
			delete(f.sources, me)
		}
		mu.Unlock()
	}()
	rd := bufio.NewReader(c)
	for {
		pkt, err := ed2k.ReadPacket(rd)
		if err != nil {
			return
		}
		r := ed2k.NewReader(pkt.Data)
		switch pkt.Opcode {
		case ed2k.OpLoginRequest:
			me.hash = r.Hash()
			r.U32()
			me.port = r.U16()
			for _, t := range r.Tags() {
				if t.ID == ed2k.TagServerFlags {
					me.crypt = byte(t.Int>>9) & 0x07
				}
			}
			if probe, err := net.DialTimeout("tcp", net.JoinHostPort(host, strconv.Itoa(int(me.port))), 2*time.Second); err == nil {
				probe.Close()
			} else {
				mu.Lock()
				nextLow++
				me.id = nextLow
				lowIDs[me.id] = c
				mu.Unlock()
				log.Printf("%s: port %d is not reachable, Low ID %d", host, me.port, me.id)
			}
			log.Printf("login from %s, client port %d, crypt options %d", host, me.port, me.crypt)
			var w ed2k.Writer
			w.Str("KMule test server")
			send(c, ed2k.OpServerMessage, w.Bytes())
			w.Reset()
			w.U32(me.id)
			w.U32(0x0001 | 0x0008 | 0x0010 | 0x0100 | 0x0400)
			w.U32(uint32(tcpPort))
			w.U32(me.id) // the client's address as the server sees it
			w.U32(uint32(tcpPort + 2))
			send(c, ed2k.OpIDChange, w.Bytes())
			w.Reset()
			mu.Lock()
			n := len(files)
			mu.Unlock()
			w.U32(2)
			w.U32(uint32(n))
			send(c, ed2k.OpServerStatus, w.Bytes())
		case ed2k.OpOfferFiles:
			n := r.U32()
			for i := uint32(0); i < n && r.Err == nil; i++ {
				h := r.Hash()
				r.U32()
				r.U16()
				f := &file{sources: map[client]bool{}}
				for _, t := range r.Tags() {
					switch t.ID {
					case ed2k.TagName:
						f.name = t.Str
					case ed2k.TagSize:
						f.size |= t.Int
					case ed2k.TagSizeHi:
						f.size |= t.Int << 32
					}
				}
				if r.Err != nil {
					break
				}
				mu.Lock()
				if old := files[h]; old != nil {
					f = old
				} else {
					files[h] = f
				}
				f.sources[me] = true
				mu.Unlock()
			}
			log.Printf("%s offers %d files", host, n)
		case ed2k.OpGetSources, ed2k.OpGetSrcObfu:
			obfu := pkt.Opcode == ed2k.OpGetSrcObfu
			h := r.Hash()
			var w ed2k.Writer
			w.Hash(h)
			mu.Lock()
			var list []client
			if f := files[h]; f != nil {
				for s := range f.sources {
					if s != me {
						list = append(list, s)
					}
				}
			}
			mu.Unlock()
			w.U8(uint8(min(len(list), 255)))
			for _, s := range list[:min(len(list), 255)] {
				w.U32(s.id)
				w.U16(s.port)
				if obfu {
					if s.crypt&0x01 != 0 {
						w.U8(s.crypt | 0x80)
						w.Hash(s.hash)
					} else {
						w.U8(0)
					}
				}
			}
			log.Printf("%s asks sources for %s (obfuscation aware: %v): %d", host, h, obfu, len(list))
			if obfu {
				send(c, ed2k.OpFoundSrcObfu, w.Bytes())
			} else {
				send(c, ed2k.OpFoundSources, w.Bytes())
			}
		case 0x1C: // OP_CALLBACKREQUEST: make a Low ID client connect to the asker
			id := r.U32()
			mu.Lock()
			target := lowIDs[id]
			mu.Unlock()
			if target == nil {
				log.Printf("%s asks a callback from %d: not connected", host, id)
				send(c, 0x36, nil) // OP_CALLBACK_FAIL
				break
			}
			var w ed2k.Writer
			w.U32(uint32(ip[0]) | uint32(ip[1])<<8 | uint32(ip[2])<<16 | uint32(ip[3])<<24)
			w.U16(me.port)
			if me.crypt&0x01 != 0 {
				w.U8(me.crypt)
				w.Hash(me.hash)
			}
			log.Printf("%s asks a callback from %d: relayed", host, id)
			send(target, ed2k.OpCallbackReqd, w.Bytes())
		case ed2k.OpSearchRequest:
			words, match := searchWords(pkt.Data)
			var w ed2k.Writer
			var body ed2k.Writer
			count := uint32(0)
			mu.Lock()
			for h, f := range files {
				if !match(f.name) || count >= 200 { // real servers cut their answers short too
					continue
				}
				count++
				body.Hash(h)
				body.U32(0)
				body.U16(0)
				body.U32(3)
				body.TagStr(ed2k.TagName, f.name)
				body.TagU32(ed2k.TagSize, uint32(f.size))
				body.TagU32(ed2k.TagSources, uint32(len(f.sources)))
			}
			mu.Unlock()
			if *fakes && len(words) > 0 {
				count++
				body.Hash(ed2k.Hash(md5.Sum([]byte(strings.Join(words, " ")))))
				body.U32(0)
				body.U16(0)
				body.U32(3)
				body.TagStr(ed2k.TagName, strings.Join(words, " ")+" [torrent fake-site.example].avi")
				body.TagU32(ed2k.TagSize, 734003200)
				body.TagU32(ed2k.TagSources, 99)
			}
			w.U32(count)
			w.Write(body.Bytes())
			log.Printf("%s searches %v: %d results", host, words, count)
			send(c, ed2k.OpSearchResult, w.Bytes())
		}
	}
}

// searchWords reads a search tree: the words to show in the log, and a
// test for names. Like real servers it matches whole words and understands
// AND, OR and NOT.
func searchWords(b []byte) ([]string, func(name string) bool) {
	expr := ed2k.ParseExpr(ed2k.NewReader(b))
	if expr == nil {
		return nil, func(string) bool { return false }
	}
	var words []string
	var walk func(e *ed2k.Expr)
	walk = func(e *ed2k.Expr) {
		if e.Op == 'w' && len(words) < 6 {
			words = append(words, e.Words...)
		}
		if e.L != nil {
			walk(e.L)
			walk(e.R)
		}
	}
	walk(expr)
	return words, func(name string) bool { return expr.Match(ed2k.WordSet(name)) }
}

// serveUDP answers the requests that clients send to servers they are not
// logged in to: status, sources and searches, on the TCP port plus four.
func serveUDP(listen string) {
	_, portStr, _ := net.SplitHostPort(listen)
	port, _ := strconv.Atoi(portStr)
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{Port: port + 4})
	if err != nil {
		log.Printf("no UDP: %v", err)
		return
	}
	buf := make([]byte, 4096)
	for {
		n, addr, err := conn.ReadFromUDP(buf)
		if err != nil || n < 2 || buf[0] != ed2k.ProtoEdonkey {
			continue
		}
		op := buf[1]
		r := ed2k.NewReader(append([]byte{}, buf[2:n]...))
		var out []byte
		add := func(opcode byte, data []byte) { // several answers share a datagram
			out = append(out, ed2k.ProtoEdonkey, opcode)
			out = append(out, data...)
		}
		switch op {
		case 0x96: // status
			var w ed2k.Writer
			w.U32(r.U32())
			mu.Lock()
			w.U32(uint32(len(lowIDs) + 1))
			w.U32(uint32(len(files)))
			mu.Unlock()
			w.U32(1000)
			w.U32(5000)
			w.U32(10000)
			w.U32(0x01 | 0x02 | 0x08 | 0x10 | 0x20 | 0x100 | 0x400) // several files per request, new search, new tags, unicode, sizes, large files, obfuscated TCP
			w.U32(0)                                                // Low ID users
			w.U16(0)                                                // no obfuscated UDP
			w.U16(uint16(tcpPort + 2))                              // the obfuscated TCP port
			w.U32(0)                                                // UDP key
			add(0x97, w.Bytes())
		case 0x9A, 0x94: // sources for one or more files
			for r.Len() >= 16 {
				h := r.Hash()
				if op == 0x94 && r.U32() == 0 {
					r.U64()
				}
				mu.Lock()
				var list []client
				if f := files[h]; f != nil {
					for s := range f.sources {
						list = append(list, s)
					}
				}
				mu.Unlock()
				if len(list) == 0 {
					continue
				}
				var w ed2k.Writer
				w.Hash(h)
				w.U8(uint8(min(len(list), 255)))
				for _, s := range list[:min(len(list), 255)] {
					w.U32(s.id)
					w.U16(s.port)
				}
				add(0x9B, w.Bytes())
				log.Printf("UDP: %s asks sources for %s: %d", addr.IP, h, len(list))
			}
		case 0x98, 0x92, 0x90: // search
			if op == 0x90 {
				r.Tags()
			}
			words, match := searchWords(r.Rest())
			count := 0
			mu.Lock()
			for h, f := range files {
				if !match(f.name) || count >= 20 {
					continue
				}
				count++
				var w ed2k.Writer
				w.Hash(h)
				w.U32(0)
				w.U16(0)
				w.U32(3)
				w.TagStr(ed2k.TagName, f.name)
				w.TagU32(ed2k.TagSize, uint32(f.size))
				w.TagU32(ed2k.TagSources, uint32(len(f.sources)))
				add(0x99, w.Bytes())
			}
			mu.Unlock()
			log.Printf("UDP: %s searches %v: %d results", addr.IP, words, count)
		}
		if len(out) > 0 {
			conn.WriteToUDP(out, addr)
		}
	}
}

// rc4Conn is a connection whose two directions are RC4 streams.
type rc4Conn struct {
	net.Conn
	in, out *rc4.Cipher
}

func (c *rc4Conn) Read(b []byte) (int, error) {
	n, err := c.Conn.Read(b)
	c.in.XORKeyStream(b[:n], b[:n])
	return n, err
}

func (c *rc4Conn) Write(b []byte) (int, error) {
	buf := make([]byte, len(b))
	c.out.XORKeyStream(buf, b)
	return c.Conn.Write(buf)
}

// serveObfuscated takes obfuscated connections on the TCP port plus two:
// the server's side of the key exchange, then the usual protocol.
func serveObfuscated() {
	ln, err := net.Listen("tcp", ":"+strconv.Itoa(tcpPort+2))
	if err != nil {
		log.Printf("no obfuscated port: %v", err)
		return
	}
	for {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		go func() {
			c.SetDeadline(time.Now().Add(20 * time.Second))
			head := make([]byte, 1+96+1) // marker, the client's key exchange value, padding length
			if _, err := io.ReadFull(c, head); err != nil {
				c.Close()
				return
			}
			if _, err := io.CopyN(io.Discard, c, int64(head[97])); err != nil {
				c.Close()
				return
			}
			dh := engine.NewDHExchange()
			secret := dh.Secret(head[1:97])
			if secret == nil {
				c.Close()
				return
			}
			oc := &rc4Conn{Conn: c, in: engine.ServerStreamKey(secret, 34), out: engine.ServerStreamKey(secret, 203)}
			c.Write(dh.Public)
			msg := binary.LittleEndian.AppendUint32(nil, 0x835E6FC4)
			pad := make([]byte, 5)
			rand.Read(pad)
			msg = append(msg, 0, 0, byte(len(pad))) // methods supported, preferred, padding length
			oc.Write(append(msg, pad...))
			var ans [6]byte // magic, method selected, padding length
			if _, err := io.ReadFull(oc, ans[:]); err != nil || binary.LittleEndian.Uint32(ans[:4]) != 0x835E6FC4 {
				log.Printf("obfuscated connection from %s: handshake failed", c.RemoteAddr())
				c.Close()
				return
			}
			io.CopyN(io.Discard, oc, int64(ans[5]))
			c.SetDeadline(time.Time{})
			log.Printf("obfuscated connection from %s", c.RemoteAddr())
			serve(oc)
		}()
	}
}
