package kad

import (
	"net"
	"testing"

	"kmule/internal/ed2k"
)

func TestBuddyTagsRoundTrip(t *testing.T) {
	n := &Node{cfg: Config{AllowLAN: true}}
	for i := range n.id {
		n.id[i] = byte(i * 7)
	}
	n.buddyIP, n.buddyUDP = net.IPv4(198, 18, 5, 9).To4(), 4672
	tags := n.buddyTags()
	var s Source
	if !readBuddy(tags, &s) {
		t.Fatal("own buddy tags not understood")
	}
	if s.BuddyIP != "198.18.5.9" || s.BuddyPort != 4672 || s.BuddyID != n.BuddyID() || !s.Firewalled {
		t.Fatalf("got %+v", s)
	}
	if flip(s.BuddyID) != n.id {
		t.Fatal("the buddy ID is not our ID with all bits flipped")
	}
	if readBuddy([]Tag{intTag(tagServerIP, 1), strTag(tagBuddyHash, "zz")}, &Source{}) {
		t.Fatal("a broken buddy entry was accepted")
	}
}

func TestParseCallback(t *testing.T) {
	n := &Node{cfg: Config{AllowLAN: true}}
	n.id[3], n.id[9] = 0x44, 0x12
	file := ed2k.Hash{1, 2, 3, 4, 5}
	build := func(check ID) []byte {
		f := FromHash(file)
		var w ed2k.Writer
		w.Write(check[:])
		w.Write(f[:])
		putIP(&w, net.IPv4(198, 18, 0, 7).To4())
		w.U16(4662)
		return w.Bytes()
	}
	got, addr, ok := n.ParseCallback(build(n.BuddyID()))
	if !ok || got != file || addr != "198.18.0.7:4662" {
		t.Fatalf("got %x %s %v", got, addr, ok)
	}
	// aMule 3.2.0 sends the ID with each word's bytes reversed.
	if _, _, ok := n.ParseCallback(build(ID(swap4(n.BuddyID())))); !ok {
		t.Fatal("the reversed form was refused")
	}
	if _, _, ok := n.ParseCallback(build(n.id)); ok {
		t.Fatal("a callback for another client was accepted")
	}
	if _, _, ok := n.ParseCallback(build(n.BuddyID())[:30]); ok {
		t.Fatal("a short packet was accepted")
	}
}
