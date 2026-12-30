package main

import (
	"crypto/tls"
	"net"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// certLoader serves the certificate from a mounted Secret and picks up a renewal without a restart: the files
// are re-read when their modification time changes, checked at most once a minute. A renewal that cannot be
// read (half-written, key and certificate not matching) keeps the previous certificate.
type certLoader struct {
	mu      sync.Mutex
	crt     string
	key     string
	cert    *tls.Certificate
	stamp   time.Time
	checked time.Time
}

const certCheckEvery = time.Minute

func newCertLoader(dir string) (*certLoader, error) {
	c := &certLoader{crt: filepath.Join(dir, "tls.crt"), key: filepath.Join(dir, "tls.key")}
	return c, c.load()
}

func (c *certLoader) mtime() time.Time {
	var latest time.Time
	for _, f := range []string{c.crt, c.key} {
		if st, err := os.Stat(f); err == nil && st.ModTime().After(latest) {
			latest = st.ModTime()
		}
	}
	return latest
}

func (c *certLoader) load() error {
	stamp := c.mtime()
	cert, err := tls.LoadX509KeyPair(c.crt, c.key)
	if err != nil {
		return err
	}
	c.cert, c.stamp = &cert, stamp
	return nil
}

func (c *certLoader) get(*tls.ClientHelloInfo) (*tls.Certificate, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if time.Since(c.checked) >= certCheckEvery {
		c.checked = time.Now()
		if !c.mtime().Equal(c.stamp) {
			c.load() // on failure the old certificate stays, and the next check tries again
		}
	}
	return c.cert, nil
}

func (c *certLoader) config() *tls.Config {
	return &tls.Config{
		MinVersion:     tls.VersionTLS12,
		GetCertificate: c.get,
		NextProtos:     []string{"http/1.1"},
		// TLS 1.2 with forward secrecy and AEAD only; TLS 1.3 suites are fixed by Go and always on
		CipherSuites: []uint16{
			tls.TLS_ECDHE_ECDSA_WITH_AES_128_GCM_SHA256, tls.TLS_ECDHE_RSA_WITH_AES_128_GCM_SHA256,
			tls.TLS_ECDHE_ECDSA_WITH_AES_256_GCM_SHA384, tls.TLS_ECDHE_RSA_WITH_AES_256_GCM_SHA384,
			tls.TLS_ECDHE_ECDSA_WITH_CHACHA20_POLY1305, tls.TLS_ECDHE_RSA_WITH_CHACHA20_POLY1305,
		},
	}
}

// limiter caps open connections per listener and per client address (over all listeners). A connection over
// the limit is closed at once, before any byte is read.
type limiter struct {
	mu   sync.Mutex
	byIP map[string]int
}

func newLimiter() *limiter { return &limiter{byIP: map[string]int{}} }

func (l *limiter) wrap(ln net.Listener) net.Listener { return &limitListener{Listener: ln, l: l} }

type limitListener struct {
	net.Listener
	l    *limiter
	open int // guarded by l.mu
}

func (ln *limitListener) Accept() (net.Conn, error) {
	for {
		conn, err := ln.Listener.Accept()
		if err != nil {
			return nil, err
		}
		ip := cleanIP(hostOf(conn.RemoteAddr()))
		ln.l.mu.Lock()
		ok := ln.open < maxConns && ln.l.byIP[ip] < maxConnsPerIP
		if ok {
			ln.open++
			ln.l.byIP[ip]++
		}
		ln.l.mu.Unlock()
		if !ok {
			conn.Close()
			continue
		}
		return &limitConn{Conn: conn, ln: ln, ip: ip}, nil
	}
}

func hostOf(a net.Addr) string {
	host, _, err := net.SplitHostPort(a.String())
	if err != nil {
		return a.String()
	}
	return host
}

type limitConn struct {
	net.Conn
	ln   *limitListener
	ip   string
	once sync.Once
}

func (c *limitConn) Close() error {
	c.once.Do(func() {
		l := c.ln.l
		l.mu.Lock()
		c.ln.open--
		if l.byIP[c.ip]--; l.byIP[c.ip] <= 0 {
			delete(l.byIP, c.ip)
		}
		l.mu.Unlock()
	})
	return c.Conn.Close()
}
