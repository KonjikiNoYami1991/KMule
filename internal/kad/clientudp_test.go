package kad

import (
	"bytes"
	"net"
	"testing"

	"kmule/internal/ed2k"
)

func TestClientUDPObfuscation(t *testing.T) {
	receiver := ed2k.Hash{9, 8, 7, 6, 5}
	senderIP := net.IPv4(198, 18, 3, 4).To4()
	packet := append([]byte{protoClient, 0x90}, bytes.Repeat([]byte{0xAB}, 40)...)
	for i := 0; i < 200; i++ {
		enc := encryptClient(packet, receiver, senderIP)
		if isPlainMarker(enc[0]) || enc[0]&0x01 == 0 {
			t.Fatalf("marker byte %02x", enc[0])
		}
		got, ok := decryptClient(enc, receiver, senderIP)
		if !ok || !bytes.Equal(got, packet) {
			t.Fatal("round trip failed")
		}
		// The Kad decoder must not mistake it for one of its own.
		if _, _, _, ok := decrypt(enc, ID{1}, 77); ok {
			t.Fatal("taken for a Kad packet")
		}
	}
	enc := encryptClient(packet, receiver, senderIP)
	if _, ok := decryptClient(enc, receiver, net.IPv4(198, 18, 3, 5)); ok {
		t.Fatal("decoded with the wrong sender address")
	}
	if _, ok := decryptClient(enc[:6], receiver, senderIP); ok {
		t.Fatal("a short packet was accepted")
	}
}
