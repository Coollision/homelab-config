package main

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"errors"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestPlain(t *testing.T) {
	for _, c := range []struct {
		in   any
		max  int
		want string
	}{
		{" An*na ", 40, "Anna"},
		{"Piet<b>*", 40, "Pietb"},
		{"<>", 40, ""},
		{"a\u0000b\u200bc\u202ed\ne", 40, "abcde"}, // control, zero width, bidi override, newline
		{"_x_ `y` ~z~ a|b &amp;", 40, "x y z ab amp;"},
		{strings.Repeat("x", 99), 20, strings.Repeat("x", 20)},
		{"ab\U0001F600cd", 3, "ab"}, // an emoji is two UTF-16 units and is never cut in half
		{"ab\U0001F600cd", 4, "ab\U0001F600"},
		{"é ü", 40, "é ü"},
		{42, 40, ""},
		{nil, 40, ""},
		{map[string]any{"a": 1}, 40, ""},
		{"a\xffb", 40, "ab"},
	} {
		if got := plain(c.in, c.max); got != c.want {
			t.Errorf("plain(%q, %d) = %q, want %q", c.in, c.max, got, c.want)
		}
	}
}

func TestSeconds(t *testing.T) {
	for _, c := range []struct {
		in   any
		want int
	}{{880.0, 880}, {"880", 880}, {" 12.5 ", 13}, {0.4, 0}, {-5.0, 0}, {1e12, 86400}, {"NaN", 0}, {"Infinity", 0},
		{"x", 0}, {nil, 0}, {true, 0}, {[]any{5.0}, 0}} {
		if got := seconds(c.in); got != c.want {
			t.Errorf("seconds(%v) = %d, want %d", c.in, got, c.want)
		}
	}
}

func TestFilter(t *testing.T) {
	var v any
	json.Unmarshal([]byte(`{"state":"hacked","left":1e12,"until":"`+strings.Repeat("x", 99)+`","by":{"a":1},
		"name":"Piet<b>*","auto":"yes","extra":"x"}`), &v)
	got := filter(v)
	want := info{State: "unknown", Left: 86400, Until: strings.Repeat("x", 20), Name: "Pietb"}
	if got != want {
		t.Errorf("got %+v, want %+v", got, want)
	}
	for _, v := range []any{nil, "text", []any{1.0}, 3.0} {
		if got := filter(v); got != (info{State: "unknown"}) {
			t.Errorf("filter(%v) = %+v", v, got)
		}
	}
	if string(info{State: "pending"}.json()) != `{"state":"pending","left":0,"retry":0,"by":"","until":"","name":"","auto":false}` {
		t.Errorf("wire format changed: %s", info{State: "pending"}.json())
	}
}

// fake is n8n with a clock that only moves when a test says so.
type fake struct {
	mu     sync.Mutex
	calls  []string
	answer func(path string, body map[string]any) (info, error)
	now    atomic.Int64
}

func (f *fake) state() *state {
	f.now.Store(1_000_000)
	st := newState(func(path string, body map[string]any) (info, error) {
		raw, _ := json.Marshal(body)
		f.mu.Lock()
		f.calls = append(f.calls, path+" "+string(raw))
		answer := f.answer
		f.mu.Unlock()
		return answer(path, body)
	})
	st.now = f.now.Load
	return st
}

func (f *fake) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.calls)
}

func (f *fake) last() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls[len(f.calls)-1]
}

func TestStatusCacheAndHello(t *testing.T) {
	f := &fake{answer: func(string, map[string]any) (info, error) { return info{State: "unknown"}, nil }}
	st := f.state()
	st.status("192.0.2.1", true)
	if f.last() != `guest-status {"hello":true,"ip":"192.0.2.1"}` {
		t.Fatalf("first hello not passed on: %s", f.last())
	}
	st.status("192.0.2.1", true)
	st.status("192.0.2.1", false)
	if f.count() != 1 {
		t.Fatalf("answers within 2 s must come from the cache, n8n saw %d calls", f.count())
	}
	f.now.Add(2100)
	st.status("192.0.2.1", true)
	if f.last() != `guest-status {"ip":"192.0.2.1"}` {
		t.Fatalf("hello within 10 s must be dropped: %s", f.last())
	}
	f.now.Add(10_000)
	st.status("192.0.2.1", true)
	if f.last() != `guest-status {"hello":true,"ip":"192.0.2.1"}` {
		t.Fatalf("hello after 10 s must pass: %s", f.last())
	}
	st.status("192.0.2.2", false)
	if f.count() != 4 {
		t.Fatalf("another address has its own cache, calls: %d", f.count())
	}
}

func TestStatusOneLookupInFlightPerAddress(t *testing.T) {
	release := make(chan struct{})
	f := &fake{answer: func(string, map[string]any) (info, error) {
		<-release
		return info{State: "pending", Left: 5}, nil
	}}
	st := f.state()
	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() {
			if got, _ := st.status("192.0.2.1", false); got.Left != 5 {
				t.Errorf("waiter got %+v", got)
			}
		})
	}
	for f.count() == 0 {
		time.Sleep(time.Millisecond)
	}
	time.Sleep(20 * time.Millisecond)
	close(release)
	wg.Wait()
	if f.count() != 1 {
		t.Fatalf("20 concurrent polls must be one n8n call, got %d", f.count())
	}
}

func TestBusyWhenN8NIsSaturated(t *testing.T) {
	release := make(chan struct{})
	f := &fake{answer: func(string, map[string]any) (info, error) {
		<-release
		return info{State: "pending"}, nil
	}}
	st := f.state()
	var wg sync.WaitGroup
	for i := range maxN8NCalls {
		wg.Go(func() { st.status("10.0.1."+string(rune('0'+i)), false) })
	}
	for f.count() < maxN8NCalls {
		time.Sleep(time.Millisecond)
	}
	if got, _ := st.request("192.0.2.9", "Anna"); got.State != "busy" {
		t.Errorf("request while saturated: %+v", got)
	}
	if got, _ := st.status("192.0.2.9", false); got.State != "unknown" {
		t.Errorf("status while saturated: %+v", got)
	}
	if f.count() != maxN8NCalls {
		t.Errorf("more than %d calls in flight: %d", maxN8NCalls, f.count())
	}
	close(release)
	wg.Wait()
}

func TestRequestLockAndRelease(t *testing.T) {
	f := &fake{}
	f.answer = func(path string, _ map[string]any) (info, error) {
		if path == "guest-request" {
			return info{State: "pending"}, nil
		}
		return info{State: "pending", Left: 880}, nil
	}
	st := f.state()
	if got, _ := st.request("192.0.2.1", "Anna"); got.State != "pending" {
		t.Fatalf("got %+v", got)
	}
	if f.last() != `guest-request {"ip":"192.0.2.1","name":"Anna"}` {
		t.Fatalf("body: %s", f.last())
	}
	st.request("192.0.2.1", "Anna")
	f.now.Add(9 * 60 * 1000)
	st.request("192.0.2.1", "Mallory")
	if f.count() != 1 {
		t.Fatalf("a second request within ten minutes must not reach n8n, calls: %d", f.count())
	}

	// access that is gone lifts the lock down to the short cooldown
	f.mu.Lock()
	f.answer = func(string, map[string]any) (info, error) { return info{State: "revoked"}, nil }
	f.mu.Unlock()
	f.now.Store(1_000_000 + 3000)
	st.status("192.0.2.1", false)
	st.request("192.0.2.1", "Anna") // still inside the 30 s cooldown
	if f.count() != 2 {
		t.Fatalf("cooldown not kept, calls: %d", f.count())
	}
	f.now.Add(cooldownMS + 1)
	st.request("192.0.2.1", "Anna")
	if f.last() != `guest-request {"ip":"192.0.2.1","name":"Anna"}` || f.count() != 3 {
		t.Fatalf("request after revoke + cooldown must pass: %d %s", f.count(), f.last())
	}
}

func TestRequestThatFailsDoesNotLockOut(t *testing.T) {
	f := &fake{answer: func(string, map[string]any) (info, error) { return info{}, errors.New("n8n guest-request: HTTP 500") }}
	st := f.state()
	if _, err := st.request("192.0.2.1", "Anna"); err == nil {
		t.Fatal("want the error")
	}
	f.now.Add(4000)
	if got, err := st.request("192.0.2.1", "Anna"); err != nil || got.State != "unknown" || f.count() != 1 {
		t.Fatalf("inside 5 s the stored answer is served: %+v %v %d", got, err, f.count())
	}
	f.now.Add(1500)
	st.request("192.0.2.1", "Anna")
	if f.count() != 2 {
		t.Fatalf("after 5 s a new try must reach n8n, calls: %d", f.count())
	}
	// an answer other than pending or denied (device unknown to UniFi, too many open) is a 30 s cooldown
	f.mu.Lock()
	f.answer = func(string, map[string]any) (info, error) { return info{State: "busy"}, nil }
	f.mu.Unlock()
	f.now.Add(6000)
	st.request("192.0.2.1", "Anna")
	f.now.Add(cooldownMS + 1)
	st.request("192.0.2.1", "Anna")
	if f.count() != 4 {
		t.Fatalf("calls: %d", f.count())
	}
}

func TestStatusDoesNotOverwriteANewerRequest(t *testing.T) {
	inStatus, release := make(chan struct{}), make(chan struct{})
	f := &fake{}
	f.answer = func(path string, _ map[string]any) (info, error) {
		if path == "guest-status" {
			close(inStatus)
			<-release
			return info{State: "unknown"}, nil
		}
		return info{State: "pending"}, nil
	}
	st := f.state()
	done := make(chan info)
	go func() { got, _ := st.status("192.0.2.1", false); done <- got }()
	<-inStatus
	st.request("192.0.2.1", "Anna")
	close(release)
	if got := <-done; got.State != "pending" {
		t.Fatalf("the stale 'unknown' must lose from the request made meanwhile: %+v", got)
	}
	if got, _ := st.request("192.0.2.1", "Anna"); got.State != "pending" || f.count() != 2 {
		t.Fatalf("lock gone: %+v, calls %d", got, f.count())
	}
}

func TestEntryCap(t *testing.T) {
	f := &fake{answer: func(string, map[string]any) (info, error) { return info{State: "unknown"}, nil }}
	st := f.state()
	for i := range maxEntries {
		st.requests[net.IPv4(10, 1, byte(i>>8), byte(i)).String()] = &entry{}
	}
	if got, _ := st.request("203.0.113.9", "Anna"); got.State != "busy" {
		t.Errorf("request with a full table: %+v", got)
	}
	st.status("203.0.113.9", false)
	if len(st.requests) != maxEntries {
		t.Errorf("table grew to %d", len(st.requests))
	}
}

// ---- HTTP

func testServer(f *fake) *server { return newServer("Portal.Example.test", "443", f.state()) }

func do(s *server, method, target string, body string, hdr map[string]string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, "https://portal.example.test"+target, strings.NewReader(body))
	r.RemoteAddr = "192.0.2.7:5555"
	for k, v := range hdr {
		if k == "Host" {
			r.Host = v
		} else {
			r.Header.Set(k, v)
		}
	}
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	return w
}

func TestPageAndHeaders(t *testing.T) {
	s := testServer(&fake{})
	a, b := do(s, "GET", "/guest/s/default/?id=aa:bb&url=http://x", "", nil), do(s, "GET", "/", "", nil)
	if a.Code != 200 || !strings.HasPrefix(a.Header().Get("Content-Type"), "text/html") {
		t.Fatalf("page: %d %s", a.Code, a.Header().Get("Content-Type"))
	}
	csp := a.Header().Get("Content-Security-Policy")
	nonce := strings.Split(strings.SplitN(csp, "script-src 'nonce-", 2)[1], "'")[0]
	if len(nonce) != 24 || strings.Count(a.Body.String(), `nonce="`+nonce+`"`) != 2 || strings.Contains(a.Body.String(), "{{") {
		t.Errorf("nonce not in the page twice: %q", nonce)
	}
	if csp == b.Header().Get("Content-Security-Policy") {
		t.Error("nonce reused")
	}
	if !strings.HasPrefix(csp, "default-src 'none'") || !strings.Contains(csp, "frame-ancestors 'none'") || strings.Contains(csp, "unsafe") {
		t.Errorf("csp: %s", csp)
	}
	for k, want := range map[string]string{"Cache-Control": "no-store", "X-Content-Type-Options": "nosniff",
		"Strict-Transport-Security": "max-age=2592000", "Referrer-Policy": "no-referrer", "X-Frame-Options": "DENY"} {
		if got := a.Header().Get(k); got != want {
			t.Errorf("%s = %q, want %q", k, got, want)
		}
	}
}

func TestHostAndOrigin(t *testing.T) {
	f := &fake{answer: func(string, map[string]any) (info, error) { return info{State: "pending"}, nil }}
	s := testServer(f)
	json := map[string]string{"Content-Type": "application/json"}
	with := func(extra ...string) map[string]string {
		m := map[string]string{"Content-Type": "application/json"}
		for i := 0; i < len(extra); i += 2 {
			m[extra[i]] = extra[i+1]
		}
		return m
	}
	for _, host := range []string{"192.0.2.10", "evil.example", "portal.example.test.evil.example", "portal.example.test:8443", ""} {
		for _, target := range []string{"/", "/status", "/request"} {
			method := "GET"
			if target == "/request" {
				method = "POST"
			}
			if w := do(s, method, target, `{"name":"x"}`, with("Host", host)); w.Code != 421 {
				t.Errorf("Host %q %s: %d, want 421", host, target, w.Code)
			}
		}
	}
	for _, host := range []string{"portal.example.test", "PORTAL.example.TEST", "portal.example.test:443", "portal.example.test."} {
		if w := do(s, "GET", "/", "", map[string]string{"Host": host}); w.Code != 200 {
			t.Errorf("Host %q: %d, want 200", host, w.Code)
		}
	}
	for _, h := range []map[string]string{
		with("Origin", "https://evil.example"), with("Origin", "http://portal.example.test"), with("Origin", "null"),
		with("Origin", "https://portal.example.test.evil.example"), with("Sec-Fetch-Site", "cross-site"),
		with("Sec-Fetch-Site", "same-site", "Origin", "https://portal.example.test"),
	} {
		if w := do(s, "POST", "/request", `{"name":"Anna"}`, h); w.Code != 403 {
			t.Errorf("%v: %d, want 403", h, w.Code)
		}
	}
	if f.count() != 0 {
		t.Fatalf("a refused request reached n8n")
	}
	for _, h := range []map[string]string{json, with("Origin", "https://portal.example.test", "Sec-Fetch-Site", "same-origin")} {
		if w := do(s, "POST", "/request", `{"name":"Anna"}`, h); w.Code != 200 {
			t.Errorf("%v: %d, want 200", h, w.Code)
		}
	}
}

func TestRequestValidation(t *testing.T) {
	f := &fake{answer: func(string, map[string]any) (info, error) { return info{State: "pending"}, nil }}
	s := testServer(f)
	json := map[string]string{"Content-Type": "application/json; charset=utf-8"}
	for _, c := range []struct {
		body string
		hdr  map[string]string
		want int
	}{
		{`{"name":"x"}`, nil, 415},
		{`{"name":"x"}`, map[string]string{"Content-Type": "text/plain"}, 415},
		{`{"name":"<>"}`, json, 400},
		{`{"name":42}`, json, 400},
		{`{}`, json, 400},
		{`null`, json, 400},
		{`not json`, json, 400},
		{`{"name":"` + strings.Repeat("x", 1000) + `"}`, json, 413},
	} {
		if w := do(s, "POST", "/request", c.body, c.hdr); w.Code != c.want || !strings.Contains(w.Body.String(), `"state":"error"`) {
			t.Errorf("%.30s: %d %s, want %d", c.body, w.Code, w.Body, c.want)
		}
	}
	if f.count() != 0 {
		t.Fatal("an invalid request reached n8n")
	}
	if w := do(s, "POST", "/request", `{"name":" An*na "}`, json); w.Code != 200 || f.last() != `guest-request {"ip":"192.0.2.7","name":"Anna"}` {
		t.Errorf("valid request: %d %s", w.Code, f.last())
	}
	for _, c := range [][2]string{{"DELETE", "/nope"}, {"POST", "/"}, {"POST", "/status"}, {"PUT", "/request"}, {"HEAD", "/"}} {
		if w := do(s, c[0], c[1], "", json); w.Code != 404 {
			t.Errorf("%s %s: %d, want 404", c[0], c[1], w.Code)
		}
	}
}

func TestTheAddressComesFromTheConnectionOnly(t *testing.T) {
	f := &fake{answer: func(string, map[string]any) (info, error) { return info{State: "unknown"}, nil }}
	s := testServer(f)
	do(s, "GET", "/status?ip=192.0.2.99", "", map[string]string{"X-Forwarded-For": "192.0.2.99", "X-Real-Ip": "192.0.2.99",
		"Forwarded": "for=192.0.2.99"})
	if f.last() != `guest-status {"ip":"192.0.2.7"}` {
		t.Errorf("a header or parameter chose the device: %s", f.last())
	}
	if cleanIP("::ffff:192.0.2.7") != "192.0.2.7" || cleanIP("fd00::1") != "fd00::1" {
		t.Error("cleanIP")
	}
}

func TestN8NFailureIs502(t *testing.T) {
	f := &fake{answer: func(string, map[string]any) (info, error) { return info{}, errors.New("n8n guest-status: HTTP 500") }}
	if w := do(testServer(f), "GET", "/status", "", nil); w.Code != 502 || strings.TrimSpace(w.Body.String()) !=
		`{"state":"error"}` {
		t.Errorf("%d %s", w.Code, w.Body)
	}
}

func TestN8NClient(t *testing.T) {
	var gotSecret, gotPath, answer string
	code := 200
	n8n := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotSecret, gotPath = r.Header.Get("X-Guest-Secret"), r.URL.Path
		w.WriteHeader(code)
		w.Write([]byte(answer))
	}))
	defer n8n.Close()
	call := newN8N(n8n.URL+"/webhook", "s3")
	answer = `{"state":"pending","left":"12"}`
	if got, err := call("guest-status", map[string]any{"ip": "192.0.2.1"}); err != nil || got.State != "pending" || got.Left != 12 ||
		gotSecret != "s3" || gotPath != "/webhook/guest-status" {
		t.Errorf("%+v %v %s %s", got, err, gotSecret, gotPath)
	}
	answer = "<html>"
	if _, err := call("guest-status", nil); err == nil {
		t.Error("an answer that is not JSON must be an error")
	}
	code, answer = 302, ""
	if _, err := call("guest-status", nil); err == nil || strings.Contains(err.Error(), "127.0.0.1") {
		t.Errorf("a redirect must be an error without the address in it: %v", err)
	}
	n8n.Close()
	if _, err := call("guest-status", nil); err == nil || strings.Contains(err.Error(), "127.0.0.1") || strings.Contains(err.Error(), "s3") {
		t.Errorf("unreachable: %v", err)
	}
}

func TestRedirect(t *testing.T) {
	s := testServer(&fake{})
	for _, c := range [][2]string{{"GET", "/guest/s/default/?id=aa:bb&url=http://x"}, {"GET", "/generate_204"},
		{"POST", "/hotspot-detect.html"}, {"GET", "//evil.example/%0d%0aSet-Cookie:x"}} {
		r := httptest.NewRequest(c[0], "http://192.0.2.10"+c[1], nil)
		r.Host = "evil.example"
		w := httptest.NewRecorder()
		s.redirect(w, r)
		if w.Code != 302 || w.Header().Get("Location") != "https://portal.example.test/" || len(w.Header()) != 3 {
			t.Errorf("%v: %d %v", c, w.Code, w.Header())
		}
	}
}

// ---- TLS and connection limits

func writeCert(t *testing.T, dir, cn string) {
	t.Helper()
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(time.Now().UnixNano()), Subject: pkix.Name{CommonName: cn},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), DNSNames: []string{cn}}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, _ := x509.MarshalECPrivateKey(key)
	os.WriteFile(filepath.Join(dir, "tls.crt"), pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o600)
	os.WriteFile(filepath.Join(dir, "tls.key"), pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER}), 0o600)
	stamp := time.Now().Add(time.Duration(len(cn)) * time.Second) // a distinct mtime per certificate
	os.Chtimes(filepath.Join(dir, "tls.crt"), stamp, stamp)
}

func servedCN(t *testing.T, c *certLoader) string {
	t.Helper()
	cert, err := c.get(nil)
	if err != nil {
		t.Fatal(err)
	}
	leaf, _ := x509.ParseCertificate(cert.Certificate[0])
	return leaf.Subject.CommonName
}

func TestCertificateReload(t *testing.T) {
	dir := t.TempDir()
	if _, err := newCertLoader(dir); err == nil {
		t.Fatal("no certificate must fail at start")
	}
	writeCert(t, dir, "one")
	c, err := newCertLoader(dir)
	if err != nil {
		t.Fatal(err)
	}
	writeCert(t, dir, "second")
	c.checked = time.Now()
	if cn := servedCN(t, c); cn != "one" {
		t.Errorf("checked again within the minute: %s", cn)
	}
	c.checked = time.Time{}
	if cn := servedCN(t, c); cn != "second" {
		t.Errorf("renewal not picked up: %s", cn)
	}
	// a broken renewal keeps the certificate that works
	os.WriteFile(filepath.Join(dir, "tls.key"), []byte("garbage"), 0o600)
	c.checked = time.Time{}
	if cn := servedCN(t, c); cn != "second" {
		t.Errorf("broken renewal dropped the certificate: %s", cn)
	}
	writeCert(t, dir, "the third")
	c.checked = time.Time{}
	if cn := servedCN(t, c); cn != "the third" {
		t.Errorf("recovery after a broken renewal: %s", cn)
	}
}

func TestTLSVersionsAndLimits(t *testing.T) {
	dir := t.TempDir()
	writeCert(t, dir, "portal.example.test")
	certs, _ := newCertLoader(dir)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	f := &fake{answer: func(string, map[string]any) (info, error) { return info{State: "unknown"}, nil }}
	srv := httpServer(testServer(f))
	go srv.Serve(tls.NewListener(newLimiter().wrap(ln), certs.config()))
	defer srv.Close()
	addr := ln.Addr().String()

	dial := func(min, max uint16, protos ...string) (*tls.Conn, error) {
		return tls.DialWithDialer(&net.Dialer{Timeout: 2 * time.Second}, "tcp", addr,
			&tls.Config{InsecureSkipVerify: true, MinVersion: min, MaxVersion: max, NextProtos: protos})
	}
	for _, v := range []uint16{tls.VersionTLS10, tls.VersionTLS11} {
		if conn, err := dial(v, v); err == nil {
			conn.Close()
			t.Errorf("TLS %x accepted", v)
		}
	}
	for _, v := range []uint16{tls.VersionTLS12, tls.VersionTLS13} {
		conn, err := dial(v, v, "h2", "http/1.1")
		if err != nil {
			t.Fatalf("TLS %x refused: %v", v, err)
		}
		if p := conn.ConnectionState().NegotiatedProtocol; p == "h2" {
			t.Error("HTTP/2 negotiated: the connection limit would not hold")
		}
		conn.Close()
	}
	// a TLS 1.2 client that only knows a CBC suite is refused
	if conn, err := tls.Dial("tcp", addr, &tls.Config{InsecureSkipVerify: true, MaxVersion: tls.VersionTLS12,
		CipherSuites: []uint16{tls.TLS_ECDHE_ECDSA_WITH_AES_128_CBC_SHA, tls.TLS_RSA_WITH_AES_128_GCM_SHA256}}); err == nil {
		conn.Close()
		t.Error("weak cipher suite accepted")
	}

	// connection 9 from one address is closed at once; the others keep working
	time.Sleep(100 * time.Millisecond) // let the closed test connections be counted out
	var open []*tls.Conn
	for range maxConnsPerIP {
		conn, err := dial(tls.VersionTLS12, tls.VersionTLS13)
		if err != nil {
			t.Fatalf("connection within the limit refused: %v", err)
		}
		open = append(open, conn)
	}
	if conn, err := dial(tls.VersionTLS12, tls.VersionTLS13); err == nil {
		conn.Close()
		t.Error("connection over the per-address limit accepted")
	}
	open[0].Write([]byte("GET /status HTTP/1.1\r\nHost: portal.example.test\r\n\r\n"))
	buf := make([]byte, 15)
	open[0].SetReadDeadline(time.Now().Add(2 * time.Second))
	if _, err := open[0].Read(buf); err != nil || string(buf) != "HTTP/1.1 200 OK" {
		t.Errorf("an open connection stopped working: %q %v", buf, err)
	}
	for _, conn := range open {
		conn.Close()
	}
	time.Sleep(100 * time.Millisecond)
	conn, err := dial(tls.VersionTLS12, tls.VersionTLS13)
	if err != nil {
		t.Fatalf("slots not given back after close: %v", err)
	}
	conn.Close()
}

func TestSlowClientIsCutOff(t *testing.T) {
	if testing.Short() {
		t.Skip("waits for the header timeout")
	}
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	srv := httpServer(http.HandlerFunc(testServer(&fake{}).redirect))
	go srv.Serve(newLimiter().wrap(ln))
	defer srv.Close()
	conn, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	conn.Write([]byte("GET / HTTP/1.1\r\nHost: x\r\n")) // never finishes the header
	start := time.Now()
	conn.SetReadDeadline(time.Now().Add(headerTimeout + 5*time.Second))
	buf := make([]byte, 1)
	for {
		if _, err := conn.Read(buf); err != nil {
			break
		}
	}
	if took := time.Since(start); took < headerTimeout-time.Second || took > headerTimeout+3*time.Second {
		t.Errorf("slow header cut off after %v, want about %v", took, headerTimeout)
	}
}
