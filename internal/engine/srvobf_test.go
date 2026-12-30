package engine

import (
	"bytes"
	"testing"
)

func TestServerKeyExchange(t *testing.T) {
	a, b := NewDHExchange(), NewDHExchange()
	if len(a.Public) != dhSize || len(b.Public) != dhSize {
		t.Fatal("public values are not 96 bytes")
	}
	sa, sb := a.Secret(b.Public), b.Secret(a.Public)
	if sa == nil || !bytes.Equal(sa, sb) {
		t.Fatal("the two sides do not get the same secret")
	}
	// What one side sends with its key, the other reads with the same key.
	msg := []byte("hello server, this is a login")
	enc := make([]byte, len(msg))
	ServerStreamKey(sa, magicRequester).XORKeyStream(enc, msg)
	dec := make([]byte, len(msg))
	ServerStreamKey(sb, magicRequester).XORKeyStream(dec, enc)
	if !bytes.Equal(dec, msg) || bytes.Equal(enc, msg) {
		t.Fatal("stream keys do not match")
	}
	// Values that would make the secret predictable are refused.
	for _, bad := range [][]byte{make([]byte, dhSize), append(make([]byte, dhSize-1), 1), dhPrime.Bytes()} {
		if a.Secret(bad) != nil {
			t.Fatalf("a weak value was accepted: %x", bad[len(bad)-2:])
		}
	}
}
