package engine

import (
	"crypto/md5"
	"crypto/rand"
	"crypto/rc4"
	"encoding/binary"
	"errors"
	"io"
	"math/big"
	"net"
	"strconv"
	"time"
)

// Obfuscated connections to a server. Unlike between clients, there is no
// shared secret to start from, so the two sides first agree on one with a
// Diffie-Hellman exchange over a fixed 768-bit prime. The server listens
// for these on a port of its own, which it reports in its UDP status
// answer and at login.

var dhPrime = new(big.Int).SetBytes([]byte{
	0xF2, 0xBF, 0x52, 0xC5, 0x5F, 0x58, 0x7A, 0xDD, 0x53, 0x71, 0xA9, 0x36,
	0xE8, 0x86, 0xEB, 0x3C, 0x62, 0x17, 0xA3, 0x3E, 0xC3, 0x4C, 0xB4, 0x0D,
	0xC7, 0x3A, 0x41, 0xA6, 0x43, 0xAF, 0xFC, 0xE7, 0x21, 0xFC, 0x28, 0x63,
	0x66, 0x53, 0x5B, 0xDB, 0xCE, 0x25, 0x9F, 0x22, 0x86, 0xDA, 0x4A, 0x91,
	0xB2, 0x07, 0xCB, 0xAA, 0x52, 0x55, 0xD4, 0xF6, 0x1C, 0xCE, 0xAE, 0xD4,
	0x5A, 0xD5, 0xE0, 0x74, 0x7D, 0xF7, 0x78, 0x18, 0x28, 0x10, 0x5F, 0x34,
	0x0F, 0x76, 0x23, 0x87, 0xF8, 0x8B, 0x28, 0x91, 0x42, 0xFB, 0x42, 0x68,
	0x8F, 0x05, 0x15, 0x0F, 0x54, 0x8B, 0x5F, 0x43, 0x6A, 0xF7, 0x0D, 0xF3,
})

const dhSize = 96 // bytes of the prime and of everything computed with it

// DHExchange is one side of the key agreement: Public goes to the other
// side, Secret turns the other side's public value into the shared one.
type DHExchange struct {
	a      *big.Int
	Public []byte
}

func NewDHExchange() *DHExchange {
	var b [16]byte // a 128-bit exponent, as eMule uses
	rand.Read(b[:])
	a := new(big.Int).SetBytes(b[:])
	return &DHExchange{a: a, Public: new(big.Int).Exp(big.NewInt(2), a, dhPrime).FillBytes(make([]byte, dhSize))}
}

// Secret returns the shared value, or nil when the other side's value is
// one that would give the secret away.
func (d *DHExchange) Secret(other []byte) []byte {
	o := new(big.Int).SetBytes(other)
	if o.Cmp(big.NewInt(1)) <= 0 || o.Cmp(new(big.Int).Sub(dhPrime, big.NewInt(1))) >= 0 {
		return nil
	}
	return new(big.Int).Exp(o, d.a, dhPrime).FillBytes(make([]byte, dhSize))
}

// ServerStreamKey is the RC4 stream for one direction: magic 34 for what
// the client sends, 203 for what the server sends.
func ServerStreamKey(secret []byte, magic byte) *rc4.Cipher {
	sum := md5.Sum(append(append([]byte{}, secret...), magic))
	c, _ := rc4.NewCipher(sum[:])
	var skip [rc4Discard]byte
	c.XORKeyStream(skip[:], skip[:])
	return c
}

// obfuscateServer runs the client's side of the handshake on a fresh
// connection to a server's obfuscation port.
func obfuscateServer(c net.Conn) (net.Conn, error) {
	c.SetDeadline(time.Now().Add(handshakeTime))
	defer c.SetDeadline(time.Time{})
	dh := NewDHExchange()
	var marker [1]byte
	rand.Read(marker[:])
	for isProtocolMarker(marker[0]) {
		rand.Read(marker[:])
	}
	msg := append(marker[:], dh.Public...)
	msg = append(msg, randomPadding()...) // unencrypted: no key exists yet
	if _, err := c.Write(msg); err != nil {
		return nil, err
	}
	other := make([]byte, dhSize)
	if _, err := io.ReadFull(c, other); err != nil {
		return nil, err
	}
	secret := dh.Secret(other)
	if secret == nil {
		return nil, errors.New("server obfuscation: bad key exchange value")
	}
	oc := &obfConn{Conn: c, out: ServerStreamKey(secret, magicRequester), in: ServerStreamKey(secret, magicServer)}
	var head [7]byte // magic, methods supported, method preferred, padding length
	if _, err := io.ReadFull(oc, head[:]); err != nil {
		return nil, err
	}
	if binary.LittleEndian.Uint32(head[:4]) != magicSync {
		return nil, errors.New("server obfuscation: the keys do not match")
	}
	if _, err := io.CopyN(io.Discard, oc, int64(head[6])); err != nil {
		return nil, err
	}
	ans := binary.LittleEndian.AppendUint32(nil, magicSync)
	ans = append(ans, 0) // method selected: obfuscation
	ans = append(ans, randomPadding()...)
	if _, err := oc.Write(ans); err != nil {
		return nil, err
	}
	return oc, nil
}

// serverObfPort returns the obfuscation port of a server, 0 when it has
// none or we do not know. When nothing is known yet it asks the server's
// status and waits a moment for the answer.
func (e *Engine) serverObfPort(addr string) int {
	known := func() (int, bool) {
		e.mu.Lock()
		defer e.mu.Unlock()
		p, ok := e.srvObf[addr]
		return int(p), ok
	}
	if p, ok := known(); ok {
		return p
	}
	for _, s := range e.srvUDPServers() {
		if s.addr == addr {
			e.srvUDPStat(s)
		}
	}
	for i := 0; i < 20; i++ {
		select {
		case <-e.stop:
			return 0
		case <-time.After(100 * time.Millisecond):
		}
		if p, ok := known(); ok {
			return p
		}
	}
	return 0
}

// noteObfPort remembers what a server said about its obfuscation port.
func (e *Engine) noteObfPort(addr string, port uint16) {
	e.mu.Lock()
	if e.srvObf == nil {
		e.srvObf = map[string]uint16{}
	}
	e.srvObf[addr] = port
	e.mu.Unlock()
}

// dialServer connects to a server, obfuscated when it can be.
func (e *Engine) dialServer(addr string) (c net.Conn, obfuscated bool, err error) {
	mode := e.obfMode()
	if mode != obfOff {
		if port := e.serverObfPort(addr); port != 0 {
			host, _, _ := net.SplitHostPort(addr)
			if raw, err := e.dial(net.JoinHostPort(host, strconv.Itoa(port)), connectTimeout); err == nil {
				if oc, err := obfuscateServer(raw); err == nil {
					return oc, true, nil
				}
				raw.Close()
			}
		}
		if mode == obfRequired {
			return nil, false, errors.New("the server does not take obfuscated connections")
		}
	}
	c, err = e.dial(addr, connectTimeout)
	return c, false, err
}
