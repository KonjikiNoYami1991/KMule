package engine

import (
	"bytes"
	"io"
	"net"
	"testing"

	"kmule/internal/ed2k"
)

func TestObfuscationHandshake(t *testing.T) {
	a, b := net.Pipe()
	hash := ed2k.Hash{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16}
	type res struct {
		c   net.Conn
		obf bool
		err error
	}
	done := make(chan res, 1)
	go func() {
		c, obf, err := acceptObfuscated(b, hash, obfOn)
		done <- res{c, obf, err}
	}()
	ca, err := obfuscateOutgoing(a, hash)
	if err != nil {
		t.Fatal(err)
	}
	r := <-done
	if r.err != nil || !r.obf {
		t.Fatalf("accept: obfuscated=%v err=%v", r.obf, r.err)
	}
	msg := bytes.Repeat([]byte("kmule"), 1000)
	go func() { ca.Write(msg); r.c.Write(msg) }()
	got := make([]byte, len(msg))
	if _, err := io.ReadFull(r.c, got); err != nil || !bytes.Equal(got, msg) {
		t.Fatalf("caller to called: %v", err)
	}
	if _, err := io.ReadFull(ca, got); err != nil || !bytes.Equal(got, msg) {
		t.Fatalf("called to caller: %v", err)
	}
}

func TestObfuscationWrongHash(t *testing.T) {
	a, b := net.Pipe()
	go func() {
		_, _, err := acceptObfuscated(b, ed2k.Hash{9}, obfOn)
		if err == nil {
			t.Error("a handshake keyed with another hash was accepted")
		}
		b.Close()
	}()
	if _, err := obfuscateOutgoing(a, ed2k.Hash{1}); err == nil {
		t.Fatal("expected a failure")
	}
}

func TestPlainConnectionPassesThrough(t *testing.T) {
	a, b := net.Pipe()
	go a.Write([]byte{ed2k.ProtoEdonkey, 1, 2, 3})
	c, obf, err := acceptObfuscated(b, ed2k.Hash{1}, obfOn)
	if err != nil || obf {
		t.Fatalf("obfuscated=%v err=%v", obf, err)
	}
	got := make([]byte, 4)
	if _, err := io.ReadFull(c, got); err != nil || got[0] != ed2k.ProtoEdonkey || got[3] != 3 {
		t.Fatalf("got %v err %v", got, err)
	}
}
