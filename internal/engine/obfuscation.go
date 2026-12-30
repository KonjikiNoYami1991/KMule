package engine

import (
	"crypto/md5"
	"crypto/rand"
	"crypto/rc4"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"time"

	"kmule/internal/ed2k"
)

// Protocol obfuscation between clients, as eMule does it: both directions
// are RC4 streams whose keys come from the user hash of the client that is
// being called and from four random bytes sent in the clear. It hides the
// protocol from simple traffic filters; it is not a defence against anyone
// who knows the user hash.

const (
	magicRequester = 34         // key of the stream sent by the caller
	magicServer    = 203        // key of the stream sent by the called client
	magicSync      = 0x835E6FC4 // first value on each stream, proves the keys match
	rc4Discard     = 1024
	handshakeTime  = 20 * time.Second
)

// Obfuscation settings: Settings.Obfuscation holds one of these.
const (
	obfOff      = "off"      // plain connections only
	obfOn       = "on"       // obfuscate whenever the other side can (default)
	obfRequired = "required" // refuse plain connections
)

// Crypt options of a source, as servers and other clients report them.
const (
	cryptSupported = 0x01
	cryptRequested = 0x02
	cryptRequired  = 0x04
)

var errPlainRefused = errors.New("plain connection refused: obfuscation is required")

func (e *Engine) obfMode() string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.obfModeLocked()
}

func (e *Engine) obfModeLocked() string {
	switch e.set.Obfuscation {
	case obfOff, obfRequired:
		return e.set.Obfuscation
	}
	return obfOn
}

// ownCryptOptions is what we tell servers and clients about ourselves.
func ownCryptOptions(mode string) byte {
	switch mode {
	case obfOff:
		return 0
	case obfRequired:
		return cryptSupported | cryptRequested | cryptRequired
	}
	return cryptSupported | cryptRequested
}

// wantObfuscation says whether to obfuscate a connection that we open to a
// client with the given crypt options and (possibly unknown) user hash.
func wantObfuscation(mode string, opts byte, hash ed2k.Hash) bool {
	return mode != obfOff && opts&cryptSupported != 0 && hash != (ed2k.Hash{})
}

func obfKey(hash ed2k.Hash, magic byte, random []byte) *rc4.Cipher {
	var data [21]byte
	copy(data[:16], hash[:])
	data[16] = magic
	copy(data[17:], random)
	sum := md5.Sum(data[:])
	c, _ := rc4.NewCipher(sum[:])
	var skip [rc4Discard]byte
	c.XORKeyStream(skip[:], skip[:])
	return c
}

// obfConn is a connection whose two directions are RC4 streams.
type obfConn struct {
	net.Conn
	in, out *rc4.Cipher
}

func (c *obfConn) Read(b []byte) (int, error) {
	n, err := c.Conn.Read(b)
	c.in.XORKeyStream(b[:n], b[:n])
	return n, err
}

// Write encrypts a copy, so the caller's buffer is left as it was. The
// peer serialises its writes, which keeps the stream in order.
func (c *obfConn) Write(b []byte) (int, error) {
	buf := make([]byte, len(b))
	c.out.XORKeyStream(buf, b)
	return c.Conn.Write(buf)
}

// prefixConn gives back bytes that were read ahead to look at them.
type prefixConn struct {
	net.Conn
	pre []byte
}

func (c *prefixConn) Read(b []byte) (int, error) {
	if len(c.pre) > 0 {
		n := copy(b, c.pre)
		c.pre = c.pre[n:]
		return n, nil
	}
	return c.Conn.Read(b)
}

func isProtocolMarker(b byte) bool {
	return b == ed2k.ProtoEdonkey || b == ed2k.ProtoEmule || b == ed2k.ProtoPacked
}

func randomPadding() []byte {
	var n [1]byte
	rand.Read(n[:])
	pad := make([]byte, 1+int(n[0]%16))
	rand.Read(pad)
	pad[0] = byte(len(pad) - 1)
	return pad // length byte followed by that many random bytes
}

// obfuscateOutgoing runs the caller's side of the handshake on a fresh
// connection to the client that owns target.
func obfuscateOutgoing(c net.Conn, target ed2k.Hash) (net.Conn, error) {
	c.SetDeadline(time.Now().Add(handshakeTime))
	defer c.SetDeadline(time.Time{})
	var head [5]byte
	rand.Read(head[:])
	for isProtocolMarker(head[0]) {
		rand.Read(head[:1])
	}
	oc := &obfConn{Conn: c, out: obfKey(target, magicRequester, head[1:]), in: obfKey(target, magicServer, head[1:])}
	body := binary.LittleEndian.AppendUint32(nil, magicSync)
	body = append(body, 0, 0) // methods supported, method preferred: obfuscation
	body = append(body, randomPadding()...)
	oc.out.XORKeyStream(body, body)
	if _, err := c.Write(append(head[:], body...)); err != nil {
		return nil, err
	}
	var ans [6]byte
	if _, err := io.ReadFull(oc, ans[:]); err != nil {
		return nil, err
	}
	if binary.LittleEndian.Uint32(ans[:4]) != magicSync || ans[4] != 0 {
		return nil, errors.New("obfuscation handshake: wrong answer")
	}
	if _, err := io.CopyN(io.Discard, oc, int64(ans[5])); err != nil {
		return nil, err
	}
	return oc, nil
}

// acceptObfuscated looks at the first byte of an incoming connection. A
// protocol marker means a plain connection; anything else starts the
// obfuscation handshake, keyed with our own user hash.
func acceptObfuscated(c net.Conn, own ed2k.Hash, mode string) (net.Conn, bool, error) {
	c.SetDeadline(time.Now().Add(handshakeTime))
	defer c.SetDeadline(time.Time{})
	var first [1]byte
	if _, err := io.ReadFull(c, first[:]); err != nil {
		return nil, false, err
	}
	if isProtocolMarker(first[0]) {
		if mode == obfRequired {
			return nil, false, errPlainRefused
		}
		return &prefixConn{Conn: c, pre: first[:]}, false, nil
	}
	if mode == obfOff {
		return nil, false, errors.New("obfuscated connection refused: obfuscation is off")
	}
	var random [4]byte
	if _, err := io.ReadFull(c, random[:]); err != nil {
		return nil, false, err
	}
	oc := &obfConn{Conn: c, in: obfKey(own, magicRequester, random[:]), out: obfKey(own, magicServer, random[:])}
	var req [7]byte // magic, methods supported, method preferred, padding length
	if _, err := io.ReadFull(oc, req[:]); err != nil {
		return nil, false, err
	}
	if binary.LittleEndian.Uint32(req[:4]) != magicSync {
		return nil, false, errors.New("obfuscation handshake: wrong magic value")
	}
	if _, err := io.CopyN(io.Discard, oc, int64(req[6])); err != nil {
		return nil, false, err
	}
	ans := binary.LittleEndian.AppendUint32(nil, magicSync)
	ans = append(ans, 0) // method selected: obfuscation
	ans = append(ans, randomPadding()...)
	if _, err := oc.Write(ans); err != nil {
		return nil, false, err
	}
	return oc, true, nil
}
