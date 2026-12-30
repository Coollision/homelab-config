// Guest portal: :80 only redirects, :443 serves the page, POST /request and GET /status. Standard library only.
//
// It is the one thing guests can reach, so it holds no credentials beyond the webhook secret, trusts nothing a
// guest sends (the device is identified by its source address, never by a header or a parameter) and passes
// nothing from n8n on unfiltered.
package main

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	_ "embed"
	"encoding/base64"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"
)

//go:embed page.html
var pageHTML string

var version = "dev"

const (
	headerTimeout  = 10 * time.Second
	requestTimeout = 20 * time.Second
	idleTimeout    = 10 * time.Second
	maxHeaderBytes = 8 << 10
	maxConns       = 200 // per listener
	maxConnsPerIP  = 8   // over both listeners: one guest must not be able to take every connection slot
	hstsMaxAge     = "max-age=2592000"
	pageCSP        = "default-src 'none'; img-src 'self'; script-src 'nonce-%N'; style-src 'nonce-%N'; connect-src 'self'; " +
		"base-uri 'none'; form-action 'none'; frame-ancestors 'none'"
	apiCSP = "default-src 'none'; frame-ancestors 'none'"
)

type server struct {
	host     string // the only name the https side answers to
	hostPort string // the same with the https port, which a client adds when that is not 443 (tests)
	state    *state
	pageHead string
	pageMid  string
	pageTail string
}

func newServer(host, httpsPort string, st *state) *server {
	parts := strings.Split(pageHTML, "{{NONCE}}")
	if len(parts) != 3 {
		panic("page.html must contain the nonce placeholder exactly twice")
	}
	s := &server{host: strings.ToLower(host), state: st, pageHead: parts[0], pageMid: parts[1], pageTail: parts[2]}
	s.hostPort = s.host + ":" + httpsPort
	return s
}

func (s *server) headers(w http.ResponseWriter, contentType string) {
	h := w.Header()
	h.Set("Content-Type", contentType)
	h.Set("Cache-Control", "no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Strict-Transport-Security", hstsMaxAge)
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("X-Frame-Options", "DENY")
	h.Set("Cross-Origin-Opener-Policy", "same-origin")
	h.Set("Cross-Origin-Resource-Policy", "same-origin")
	h.Set("Permissions-Policy", "camera=(), geolocation=(), microphone=(), payment=()")
}

func (s *server) reply(w http.ResponseWriter, code int, body []byte) {
	s.headers(w, "application/json")
	w.Header().Set("Content-Security-Policy", apiCSP)
	w.WriteHeader(code)
	w.Write(body)
}

func (s *server) fail(w http.ResponseWriter, code int) { s.reply(w, code, []byte(`{"state":"error"}`)) }

// sameHost reports whether a Host header names this portal. Anything else is a request that was aimed at
// another name (DNS rebinding, a scanner on the bare address) and gets no answer worth having.
func (s *server) sameHost(host string) bool {
	host = strings.TrimSuffix(strings.ToLower(host), ".")
	return host == s.host || host == s.hostPort
}

// sameOrigin: a browser always sends Origin on a POST from a page. No Origin at all is not a browser (curl,
// a script on the guest's own device) and gains nothing: the request is tied to the caller's own address.
func (s *server) sameOrigin(r *http.Request) bool {
	if site := r.Header.Get("Sec-Fetch-Site"); site != "" && site != "same-origin" {
		return false
	}
	origin := r.Header.Get("Origin")
	if origin == "" {
		return true
	}
	rest, ok := strings.CutPrefix(strings.ToLower(origin), "https://")
	return ok && s.sameHost(rest)
}

func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return cleanIP(host)
}

func cleanIP(host string) string {
	if ip := net.ParseIP(host); ip != nil {
		if v4 := ip.To4(); v4 != nil {
			return v4.String()
		}
		return ip.String()
	}
	return host
}

func (s *server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !s.sameHost(r.Host) {
		s.fail(w, http.StatusMisdirectedRequest)
		return
	}
	ip := clientIP(r)
	path := r.URL.Path
	switch {
	case r.Method == http.MethodGet && path == "/status":
		got, err := s.state.status(ip, r.URL.RawQuery == "hello=1")
		s.answer(w, got, err)
	case r.Method == http.MethodPost && path == "/request":
		if !s.sameOrigin(r) {
			s.fail(w, http.StatusForbidden)
			return
		}
		if !strings.HasPrefix(strings.ToLower(r.Header.Get("Content-Type")), "application/json") {
			s.fail(w, http.StatusUnsupportedMediaType)
			return
		}
		name, code := readName(w, r)
		if code != 0 {
			s.fail(w, code)
			return
		}
		got, err := s.state.request(ip, name)
		s.answer(w, got, err)
	case r.Method == http.MethodGet && catPath.MatchString(path):
		s.cat(w, catPath.FindStringSubmatch(path)[1])
	case r.Method == http.MethodGet:
		s.page(w)
	default:
		s.fail(w, http.StatusNotFound)
	}
}

func (s *server) answer(w http.ResponseWriter, got info, err error) {
	if err != nil {
		log.Print(err)
		s.fail(w, http.StatusBadGateway)
		return
	}
	s.reply(w, http.StatusOK, got.json())
}

func (s *server) page(w http.ResponseWriter) {
	raw := make([]byte, 16)
	if _, err := rand.Read(raw); err != nil {
		s.fail(w, http.StatusInternalServerError)
		return
	}
	nonce := base64.StdEncoding.EncodeToString(raw)
	s.headers(w, "text/html; charset=utf-8")
	w.Header().Set("Content-Security-Policy", strings.ReplaceAll(pageCSP, "%N", nonce))
	w.WriteHeader(http.StatusOK)
	w.Write([]byte(s.pageHead + nonce + s.pageMid + nonce + s.pageTail))
}

// the animations come from ConfigMaps (private artwork, not in git): CATS_DIR/<name>/cat.webp. Only the fixed
// names match, so nothing from the request reaches the file system.
var catPath = regexp.MustCompile(`^/cat/(hello|xmas|newyear|sinterklaas|halloween|easter)\.webp$`)

func (s *server) cat(w http.ResponseWriter, name string) {
	dir := os.Getenv("CATS_DIR")
	if dir == "" {
		dir = "/cats"
	}
	img, err := os.ReadFile(filepath.Join(dir, name, "cat.webp"))
	if err != nil {
		s.fail(w, http.StatusNotFound)
		return
	}
	s.headers(w, "image/webp")
	w.Header().Set("Cache-Control", "max-age=3600")
	w.WriteHeader(http.StatusOK)
	w.Write(img)
}

// redirect is the whole :80 side. Every plain request is a sign-in redirect from UniFi (the OS connectivity
// checks never get here: UniFi answers those itself, and after approval they reach the real internet), so it
// only points at the https page. The target is fixed: nothing from the request ends up in it.
func (s *server) redirect(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Location", "https://"+s.host+"/")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusFound)
}

func httpServer(h http.Handler) *http.Server {
	return &http.Server{
		Handler:           h,
		ReadHeaderTimeout: headerTimeout,
		ReadTimeout:       requestTimeout,
		// a handler waits at most 10 s for n8n; this also bounds a client that never reads its answer
		WriteTimeout:   requestTimeout,
		IdleTimeout:    idleTimeout,
		MaxHeaderBytes: maxHeaderBytes,
		ErrorLog:       log.New(quiet{}, "", 0),
		// HTTP/1.1 only: with HTTP/2 one connection carries many requests at once, which would make the
		// per-address connection limit meaningless
		TLSNextProto: map[string]func(*http.Server, *tls.Conn, http.Handler){},
	}
}

// quiet drops the per-connection noise any scanner can produce at will (failed handshakes, plain HTTP on the
// TLS port) and keeps the rest, such as a panic in a handler.
type quiet struct{}

func (quiet) Write(p []byte) (int, error) {
	if !strings.Contains(string(p), "TLS handshake error") {
		os.Stderr.Write(p)
	}
	return len(p), nil
}

func env(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func main() {
	log.SetFlags(0)
	if len(os.Args) > 1 && os.Args[1] == "-version" {
		os.Stdout.WriteString(version + "\n")
		return
	}
	host, n8nURL, secret := os.Getenv("PORTAL_HOST"), os.Getenv("N8N_URL"), os.Getenv("SHARED_SECRET")
	if host == "" || n8nURL == "" || secret == "" {
		log.Fatal("PORTAL_HOST, N8N_URL and SHARED_SECRET are required")
	}
	addr := os.Getenv("LISTEN_ADDR") // empty = all interfaces
	httpPort, httpsPort := env("HTTP_PORT", "80"), env("HTTPS_PORT", "443")
	certs, err := newCertLoader(env("TLS_DIR", "/tls"))
	if err != nil {
		log.Fatalf("certificate: %v", err)
	}

	st := newState(newN8N(n8nURL, secret))
	go st.sweep()
	s := newServer(host, httpsPort, st)
	limit := newLimiter()

	plainLn, err := net.Listen("tcp", net.JoinHostPort(addr, httpPort))
	if err != nil {
		log.Fatal(err)
	}
	secureLn, err := net.Listen("tcp", net.JoinHostPort(addr, httpsPort))
	if err != nil {
		log.Fatal(err)
	}
	secure, plain := httpServer(s), httpServer(http.HandlerFunc(s.redirect))
	go func() { log.Fatal(plain.Serve(limit.wrap(plainLn))) }()
	go func() { log.Fatal(secure.Serve(tls.NewListener(limit.wrap(secureLn), certs.config()))) }()
	log.Printf("guest-portal %s listening on :%s and :%s", version, httpPort, httpsPort)

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGTERM, syscall.SIGINT)
	<-stop
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	plain.Shutdown(ctx)
	secure.Shutdown(ctx)
}
