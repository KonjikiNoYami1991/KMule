package kad

import (
	"bytes"
	"net"
	"testing"
	"time"

	"kmule/internal/ed2k"
)

func TestCryptRoundTrip(t *testing.T) {
	var id ID
	id[3], id[9] = 7, 200
	msg := []byte{protoKad, opPing, 1, 2, 3}
	// Keyed by the receiver's ID.
	p, rk, sk, ok := decrypt(encrypt(msg, id, 111, 222), id, 999)
	if !ok || !bytes.Equal(p, msg) || rk != 111 || sk != 222 {
		t.Fatalf("by ID: ok=%v rk=%d sk=%d %v", ok, rk, sk, p)
	}
	// Keyed by the verify key the receiver handed out.
	p, rk, sk, ok = decrypt(encrypt(msg, ID{}, 999, 5), id, 999)
	if !ok || !bytes.Equal(p, msg) || rk != 999 || sk != 5 {
		t.Fatalf("by key: ok=%v rk=%d sk=%d", ok, rk, sk)
	}
	if _, _, _, ok = decrypt(encrypt(msg, ID{1}, 0, 0), id, 999); ok {
		t.Fatal("a packet for another node was accepted")
	}
	if p, _, _, ok = decrypt(msg, id, 999); !ok || !bytes.Equal(p, msg) {
		t.Fatal("plain packet not passed through")
	}
}

func TestIDOrder(t *testing.T) {
	h := ed2k.Hash{0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15}
	id := FromHash(h)
	if id[0] != 3 || id[3] != 0 || id[15] != 12 || id.Hash() != h {
		t.Fatalf("wire order wrong: %v", id)
	}
	a, b := FromHash(ed2k.Hash{0x80}), FromHash(ed2k.Hash{0x40})
	if bucketOf(distance(a, ID{})) != 0 || bucketOf(distance(b, ID{})) != 1 || !closer(distance(b, ID{}), distance(a, ID{})) {
		t.Fatal("distance order wrong")
	}
}

func TestTags(t *testing.T) {
	var w ed2k.Writer
	in := []Tag{strTag(tagFileName, "a file.bin"), intTag(tagFileSize, 5_000_000_000), intTag(tagSourcePort, 4662), intTag(tagSourceType, 1)}
	writeTags(&w, in)
	out := readTags(ed2k.NewReader(w.Bytes()))
	if len(out) != 4 || tagStr(out, tagFileName) != "a file.bin" || tagInt(out, tagFileSize) != 5_000_000_000 || tagInt(out, tagSourcePort) != 4662 {
		t.Fatalf("%+v", out)
	}
}

// Three nodes on loopback: one publishes a source and a keyword, another
// finds both through the third.
func TestThreeNodes(t *testing.T) {
	var nodes []*Node
	for i := 0; i < 3; i++ {
		n, err := New(Config{UserHash: ed2k.Hash{byte(i + 1)}, TCPPort: 5000 + i, UDPPort: 0, BindIP: "127.0.0." + itoa(i+1), AllowLAN: true,
			Crypt: func() byte { return 3 }, StateDir: t.TempDir(), Probe: func(string) bool { return true }})
		if err != nil {
			t.Fatal(err)
		}
		defer n.Stop()
		nodes = append(nodes, n)
	}
	port := func(n *Node) string { return n.conn.LocalAddr().String() }
	nodes[1].Bootstrap([]string{port(nodes[0])})
	nodes[2].Bootstrap([]string{port(nodes[0])})
	deadline := time.Now().Add(10 * time.Second)
	for !(nodes[0].Status().Verified == 2 && nodes[1].Connected() && nodes[2].Connected()) {
		if time.Now().After(deadline) {
			t.Fatalf("nodes did not meet: %+v %+v %+v", nodes[0].Status(), nodes[1].Status(), nodes[2].Status())
		}
		time.Sleep(100 * time.Millisecond)
	}
	file := ed2k.Hash{0xAA, 0xBB}
	if got := nodes[1].PublishSource(file, 1234); got == 0 {
		t.Fatal("nobody stored the source")
	}
	var found []Source
	nodes[2].FindSources(file, 1234, func(s Source) { found = append(found, s) })
	if len(found) == 0 || found[0].TCP != 5001 || found[0].UserHash != (ed2k.Hash{2}) || found[0].Crypt != 3 {
		t.Fatalf("sources: %+v", found)
	}
	word := "kmuletest"
	if got := nodes[1].PublishKeyword(word, []KeyFile{{Hash: file, Name: "KMuleTest file.bin", Size: 1234}}); got == 0 {
		t.Fatal("nobody stored the keyword")
	}
	var files []KeyFile
	nodes[2].SearchKeyword(word, nil, func(f KeyFile) { files = append(files, f) })
	if len(files) == 0 || files[0].Hash != file || files[0].Size != 1234 {
		t.Fatalf("keyword results: %+v", files)
	}
	// With an expression the nodes send only the names that satisfy it, and
	// two searches on the same keyword at once each get their answers.
	other := ed2k.Hash{9, 9}
	nodes[1].PublishKeyword(word, []KeyFile{{Hash: other, Name: "KMuleTest show 1x02.avi", Size: 99}})
	var episode, none, all []KeyFile
	done := make(chan bool)
	go func() {
		nodes[2].SearchKeyword(word, ed2k.AnyOf([]string{"s01e02", "1x02"}), func(f KeyFile) { episode = append(episode, f) })
		done <- true
	}()
	go func() {
		nodes[2].SearchKeyword(word, ed2k.WordTerm("absent"), func(f KeyFile) { none = append(none, f) })
		done <- true
	}()
	nodes[0].SearchKeyword(word, nil, func(f KeyFile) { all = append(all, f) })
	<-done
	<-done
	hashes := map[ed2k.Hash]bool{}
	for _, f := range all {
		hashes[f.Hash] = true
	}
	if !hashes[file] || !hashes[other] {
		t.Fatalf("plain search after an expression: %+v", all)
	}
	for _, f := range episode {
		if f.Hash != other && f.Hash != file { // the other search's unfiltered answers may arrive too
			t.Fatalf("episode search: %+v", episode)
		}
	}
	found2 := false
	for _, f := range episode {
		found2 = found2 || f.Hash == other
	}
	if !found2 {
		t.Fatalf("episode search found nothing: %+v", episode)
	}
	_ = none
}

// A source of type 6 is a firewalled client that takes direct UDP
// callbacks: it needs the flag in its crypt options and a UDP port.
func TestDirectCallbackSource(t *testing.T) {
	n := &Node{cfg: Config{AllowLAN: true}, udpAsked: map[string]time.Time{}}
	n.cfg.UDPPort = 4672
	// The test packet counts only from a node we asked, with no error and
	// for our port.
	ip := net.IPv4(11, 0, 0, 9)
	packet := func(code byte, port uint16) *ed2k.Reader {
		var w ed2k.Writer
		w.U8(code)
		w.U16(port)
		return ed2k.NewReader(w.Bytes())
	}
	n.onFirewallUDP(&net.UDPAddr{IP: ip, Port: 4672}, packet(0, 4672))
	if n.udpOpen {
		t.Fatal("a test packet nobody asked for was believed")
	}
	n.udpAsked[ip.String()] = time.Now()
	n.onFirewallUDP(&net.UDPAddr{IP: ip, Port: 4672}, packet(1, 4672))
	if n.udpOpen {
		t.Fatal("a packet from a node that knew us was believed")
	}
	n.udpAsked[ip.String()] = time.Now()
	n.onFirewallUDP(&net.UDPAddr{IP: ip, Port: 4672}, packet(0, 4672))
	if !n.udpOpen || !n.DirectCallback() {
		t.Fatal("a good test packet was not believed")
	}
	n.fwOpen = true
	if n.DirectCallback() {
		t.Fatal("a node with an open TCP port needs no callback")
	}
}
