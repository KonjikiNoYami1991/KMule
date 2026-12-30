package engine

import (
	"crypto/rand"
	"crypto/sha1"
	"crypto/subtle"
	"encoding/asn1"
	"encoding/json"
	"errors"
	"math/big"
	"os"
)

// Secure identification, as eMule does it: every client has an RSA key of
// 384 bits and proves, by signing a number the other side picked, that it
// is the one who used a user hash before. Without it anyone could present
// someone else's user hash and collect the credits that hash earned.
//
// The key size is the protocol's, not a choice: it is small by today's
// measure, and good only for what it protects here. The standard library
// refuses RSA keys this small, so the few operations needed are written
// out with big integers.

const (
	identKeyBits = 384
	maxPubKey    = 80 // bytes of an encoded public key, eMule's limit

	// What the address inside a version 2 signature is.
	identIPRemote = 10 // the address of the one who checks the signature
	identIPLocal  = 20 // the signer's own address
	identIPNone   = 30
)

var oidRSA = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 1, 1}

type pkixKey struct {
	Algo struct {
		OID    asn1.ObjectIdentifier
		Params asn1.RawValue
	}
	Key asn1.BitString
}

type rsaPub struct {
	N *big.Int
	E int
}

// identity is our own key pair.
type identity struct {
	n, d *big.Int
	pub  []byte // the public key as it goes on the wire
}

type identityFile struct {
	N string `json:"n"`
	D string `json:"d"`
	E int    `json:"e"`
}

const identExp = 17 // the public exponent eMule's library picks

func encodePub(n *big.Int, e int) ([]byte, error) {
	inner, err := asn1.Marshal(rsaPub{n, e})
	if err != nil {
		return nil, err
	}
	var k pkixKey
	k.Algo.OID = oidRSA
	k.Algo.Params = asn1.NullRawValue
	k.Key = asn1.BitString{Bytes: inner, BitLength: 8 * len(inner)}
	return asn1.Marshal(k)
}

func parsePub(b []byte) (*rsaPub, error) {
	if len(b) == 0 || len(b) > maxPubKey {
		return nil, errors.New("public key of the wrong size")
	}
	var k pkixKey
	if rest, err := asn1.Unmarshal(b, &k); err != nil || len(rest) != 0 || !k.Algo.OID.Equal(oidRSA) {
		return nil, errors.New("not an RSA public key")
	}
	var pub rsaPub
	if rest, err := asn1.Unmarshal(k.Key.RightAlign(), &pub); err != nil || len(rest) != 0 {
		return nil, errors.New("not an RSA public key")
	}
	if pub.N == nil || pub.N.Sign() <= 0 || pub.N.BitLen() < 300 || pub.E < 3 || pub.E%2 == 0 {
		return nil, errors.New("unusable RSA public key")
	}
	return &pub, nil
}

func newIdentity() (*identity, error) {
	e := big.NewInt(identExp)
	one := big.NewInt(1)
	for {
		p, err := rand.Prime(rand.Reader, identKeyBits/2)
		if err != nil {
			return nil, err
		}
		q, err := rand.Prime(rand.Reader, identKeyBits/2)
		if err != nil {
			return nil, err
		}
		n := new(big.Int).Mul(p, q)
		phi := new(big.Int).Mul(new(big.Int).Sub(p, one), new(big.Int).Sub(q, one))
		d := new(big.Int).ModInverse(e, phi)
		if p.Cmp(q) == 0 || n.BitLen() != identKeyBits || d == nil {
			continue
		}
		pub, err := encodePub(n, identExp)
		if err != nil {
			return nil, err
		}
		return &identity{n: n, d: d, pub: pub}, nil
	}
}

// loadIdentity reads the key pair, or makes one the first time.
func loadIdentity(path string) (*identity, error) {
	if b, err := os.ReadFile(path); err == nil {
		var f identityFile
		n, d := new(big.Int), new(big.Int)
		if json.Unmarshal(b, &f) == nil && f.E == identExp {
			if _, ok := n.SetString(f.N, 16); ok {
				if _, ok := d.SetString(f.D, 16); ok && n.BitLen() == identKeyBits {
					if pub, err := encodePub(n, identExp); err == nil {
						return &identity{n: n, d: d, pub: pub}, nil
					}
				}
			}
		}
		return nil, errors.New("the identity key file is damaged: " + path)
	}
	id, err := newIdentity()
	if err != nil {
		return nil, err
	}
	b, _ := json.Marshal(identityFile{N: id.n.Text(16), D: id.d.Text(16), E: identExp})
	return id, writeFileAtomic(path, b, 0o600)
}

// sha1Info is what precedes a SHA-1 hash in a PKCS#1 v1.5 signature.
var sha1Info = []byte{0x30, 0x21, 0x30, 0x09, 0x06, 0x05, 0x2b, 0x0e, 0x03, 0x02, 0x1a, 0x05, 0x00, 0x04, 0x14}

// signedForm is the number an RSA signature of msg stands for, as bytes of
// the key's length: 00 01 FF.. 00, the hash's label, the hash.
func signedForm(msg []byte, size int) []byte {
	sum := sha1.Sum(msg)
	tail := append(append([]byte{}, sha1Info...), sum[:]...)
	if size < len(tail)+11 {
		return nil
	}
	em := make([]byte, size)
	em[1] = 1
	for i := 2; i < size-len(tail)-1; i++ {
		em[i] = 0xFF
	}
	copy(em[size-len(tail):], tail)
	return em
}

func (id *identity) sign(msg []byte) []byte {
	size := (id.n.BitLen() + 7) / 8
	m := new(big.Int).SetBytes(signedForm(msg, size))
	return new(big.Int).Exp(m, id.d, id.n).FillBytes(make([]byte, size))
}

// verifySignature checks sig over msg with an encoded public key.
func verifySignature(pubKey, msg, sig []byte) bool {
	pub, err := parsePub(pubKey)
	if err != nil {
		return false
	}
	size := (pub.N.BitLen() + 7) / 8
	s := new(big.Int).SetBytes(sig)
	if len(sig) != size || s.Cmp(pub.N) >= 0 {
		return false
	}
	want := signedForm(msg, size)
	if want == nil {
		return false
	}
	got := new(big.Int).Exp(s, big.NewInt(int64(pub.E)), pub.N).FillBytes(make([]byte, size))
	return subtle.ConstantTimeCompare(got, want) == 1
}
