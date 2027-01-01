package web

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"math/big"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Listener serves the web interface. HTTP and HTTPS answer on the same
// port: the first byte of a connection tells them apart. That way the
// desktop client can send its password encrypted to any KMule, with nothing
// to configure and no second port to open.
type Listener struct {
	srv  *http.Server
	ln   net.Listener
	errc chan error
}

// Listen opens addr and starts serving.
func (s *Server) Listen(addr string, h http.Handler) (*Listener, error) {
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, err
	}
	sl := &splitListener{Listener: ln, conns: make(chan net.Conn), done: make(chan struct{})}
	if s.cert != nil {
		sl.conf = &tls.Config{Certificates: []tls.Certificate{*s.cert}, MinVersion: tls.VersionTLS12}
	}
	go sl.accept()
	l := &Listener{srv: &http.Server{Handler: h, ReadHeaderTimeout: 10 * time.Second}, ln: ln, errc: make(chan error, 1)}
	go func() { l.errc <- l.srv.Serve(sl) }()
	return l, nil
}

// Err gives the error that ended the serving.
func (l *Listener) Err() <-chan error { return l.errc }

// Addr is the address listened on.
func (l *Listener) Addr() net.Addr { return l.ln.Addr() }

// Close stops serving, leaving requests in progress up to five seconds.
func (l *Listener) Close() {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	l.srv.Shutdown(ctx)
	l.srv.Close()
}

type splitListener struct {
	net.Listener
	conf  *tls.Config
	conns chan net.Conn
	done  chan struct{}
	once  sync.Once
	err   error
}

func (l *splitListener) accept() {
	for {
		c, err := l.Listener.Accept()
		if err != nil {
			var ne net.Error
			if errors.As(err, &ne) && ne.Timeout() || !errors.Is(err, net.ErrClosed) {
				time.Sleep(50 * time.Millisecond) // out of file descriptors, for example: it passes
				select {
				case <-l.done:
					return
				default:
					continue
				}
			}
			l.err = err
			l.once.Do(func() { close(l.done) })
			return
		}
		go l.sort(c)
	}
}

// sort looks at the first byte: 0x16 opens a TLS handshake, which no HTTP
// request does.
func (l *splitListener) sort(c net.Conn) {
	first := make([]byte, 1)
	c.SetReadDeadline(time.Now().Add(10 * time.Second))
	if _, err := c.Read(first); err != nil {
		c.Close()
		return
	}
	c.SetReadDeadline(time.Time{})
	var out net.Conn = &peekedConn{Conn: c, first: first}
	if first[0] == 0x16 {
		if l.conf == nil {
			c.Close()
			return
		}
		out = tls.Server(out, l.conf)
	}
	select {
	case l.conns <- out:
	case <-l.done:
		c.Close()
	}
}

func (l *splitListener) Accept() (net.Conn, error) {
	select {
	case c := <-l.conns:
		return c, nil
	case <-l.done:
		if l.err != nil {
			return nil, l.err
		}
		return nil, net.ErrClosed
	}
}

func (l *splitListener) Close() error {
	l.once.Do(func() { close(l.done) })
	return l.Listener.Close()
}

// peekedConn gives back the byte that was looked at.
type peekedConn struct {
	net.Conn
	first []byte
}

func (c *peekedConn) Read(b []byte) (int, error) {
	if len(c.first) > 0 && len(b) > 0 {
		n := copy(b, c.first)
		c.first = c.first[n:]
		return n, nil
	}
	return c.Conn.Read(b)
}

// loadCert reads the certificate of this KMule, or makes one that signs
// itself. Clients recognise it by its fingerprint, which the settings page
// and the log show. To use another certificate, replace the two files.
func loadCert(dataDir string) (*tls.Certificate, error) {
	certPath, keyPath := filepath.Join(dataDir, "https-cert.pem"), filepath.Join(dataDir, "https-key.pem")
	if c, err := tls.LoadX509KeyPair(certPath, keyPath); err == nil {
		return &c, nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err // a broken or half replaced pair is for the owner to see, not to overwrite
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 120))
	if err != nil {
		return nil, err
	}
	now := time.Now()
	tpl := &x509.Certificate{SerialNumber: serial, Subject: pkix.Name{CommonName: "KMule"}, DNSNames: []string{"kmule"},
		NotBefore: now.AddDate(0, 0, -2), NotAfter: now.AddDate(30, 0, 0),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, BasicConstraintsValid: true}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
	if err != nil {
		return nil, err
	}
	kb, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		return nil, err
	}
	var certPEM, keyPEM bytes.Buffer
	pem.Encode(&certPEM, &pem.Block{Type: "CERTIFICATE", Bytes: der})
	pem.Encode(&keyPEM, &pem.Block{Type: "EC PRIVATE KEY", Bytes: kb})
	if err := os.WriteFile(keyPath, keyPEM.Bytes(), 0o600); err != nil {
		return nil, err
	}
	if err := os.WriteFile(certPath, certPEM.Bytes(), 0o644); err != nil {
		return nil, err
	}
	c, err := tls.X509KeyPair(certPEM.Bytes(), keyPEM.Bytes())
	return &c, err
}

// Fingerprint writes the SHA-256 of a certificate in groups of four
// characters, which are easier to compare by eye.
func Fingerprint(der []byte) string {
	sum := sha256.Sum256(der)
	s := strings.ToUpper(hex.EncodeToString(sum[:]))
	var parts []string
	for i := 0; i < len(s); i += 4 {
		parts = append(parts, s[i:i+4])
	}
	return strings.Join(parts, " ")
}

// Fingerprint is that of this KMule's HTTPS certificate, "" without one.
func (s *Server) Fingerprint() string {
	if s.cert == nil {
		return ""
	}
	return Fingerprint(s.cert.Certificate[0])
}
