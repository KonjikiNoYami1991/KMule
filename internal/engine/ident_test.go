package engine

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha1"
	"crypto/x509"
	"path/filepath"
	"time"

	"kmule/internal/ed2k"
	"testing"
)

func TestIdentity(t *testing.T) {
	path := filepath.Join(t.TempDir(), "identity.json")
	id, err := loadIdentity(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(id.pub) > maxPubKey {
		t.Fatalf("public key of %d bytes", len(id.pub))
	}
	again, err := loadIdentity(path)
	if err != nil || again.n.Cmp(id.n) != 0 || again.d.Cmp(id.d) != 0 {
		t.Fatal("the key does not survive a restart", err)
	}
	msg := []byte("their public key and their challenge")
	sig := id.sign(msg)
	if len(sig) != identKeyBits/8 || !verifySignature(id.pub, msg, sig) {
		t.Fatal("own signature not accepted")
	}
	if verifySignature(id.pub, append(msg, 1), sig) {
		t.Fatal("signature accepted for another message")
	}
	sig[7] ^= 1
	if verifySignature(id.pub, msg, sig) {
		t.Fatal("changed signature accepted")
	}
	other, _ := newIdentity()
	if verifySignature(other.pub, msg, id.sign(msg)) {
		t.Fatal("signature accepted for another key")
	}
	// The encoded key is the standard form other software reads.
	k, err := x509.ParsePKIXPublicKey(id.pub)
	if err != nil {
		t.Fatal(err)
	}
	if pk, ok := k.(*rsa.PublicKey); !ok || pk.N.Cmp(id.n) != 0 || pk.E != identExp {
		t.Fatal("the public key does not decode to the same key")
	}
}

// The signature has the standard form: checked against the standard
// library with a key large enough for it to accept.
func TestSignedForm(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 1024)
	if err != nil {
		t.Skip(err)
	}
	msg := []byte("message")
	id := &identity{n: key.N, d: key.D}
	sum := sha1.Sum(msg)
	if rsa.VerifyPKCS1v15(&key.PublicKey, crypto.SHA1, sum[:], id.sign(msg)) != nil {
		t.Fatal("the standard library does not accept the signature")
	}
}

func TestCreditRatio(t *testing.T) {
	const mb = 1 << 20
	for _, c := range []struct {
		up, down int64
		want     float64
	}{
		{0, 0, 1}, {0, 999999, 1}, // under 1 MB given: nothing yet
		{0, 2 * mb, 2},         // capped by the square root of MB given plus two
		{0, 200 * mb, 10},      // never more than ten
		{10 * mb, 10 * mb, 2},  // gave as much as it took
		{100 * mb, 10 * mb, 1}, // took far more than it gave
		{10 * mb, 30 * mb, 5.6568542},
	} {
		if got := creditRatio(c.up, c.down); got < c.want-0.001 || got > c.want+0.001 {
			t.Errorf("up %d down %d: ratio %v, want %v", c.up, c.down, got, c.want)
		}
	}
}

// A client that gave us data passes one that waited longer, but only when
// its credits count.
func TestQueueOrder(t *testing.T) {
	e := &Engine{}
	e.credits.m = map[ed2k.Hash]*creditRec{}
	giver, taker, fake := ed2k.Hash{1}, ed2k.Hash{2}, ed2k.Hash{3}
	e.credits.add(giver, 0, 30<<20) // ratio 5.66
	e.credits.add(fake, 0, 30<<20)
	now := time.Now()
	a := &upEntry{userHash: taker, since: now.Add(-100 * time.Second), credits: true}
	b := &upEntry{userHash: giver, since: now.Add(-30 * time.Second), credits: true}
	c := &upEntry{userHash: fake, since: now.Add(-30 * time.Second)} // same record, identity not proved
	e.upQueue = []*upEntry{a, c, b}
	got := e.sortedQueueLocked()
	if got[0] != b || got[1] != a || got[2] != c {
		t.Fatalf("wrong order: %v %v %v", got[0].userHash[0], got[1].userHash[0], got[2].userHash[0])
	}
}
