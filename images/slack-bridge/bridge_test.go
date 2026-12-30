package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
)

func TestPlain(t *testing.T) {
	for in, want := range map[string]string{
		"Sam":                   "Sam",
		"jan.peeters_x":           "jan peeters x",
		"<@U9> *x*":               "@U9 x",
		"a\u0000b\u202ec\nd":      "abcd",
		"..__..":                  "",
		" `x` ~y~ a|b & ":         "x y ab",
		strings.Repeat("x", 99):   strings.Repeat("x", 40),
		strings.Repeat("ab ", 20): strings.TrimSpace(strings.Repeat("ab ", 13) + "a"),
	} {
		if got := plain(in); got != want {
			t.Errorf("plain(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestParseAllowed(t *testing.T) {
	got := parseAllowed("U1:Sam, U2 ,U3:<@U9> *x*,, U4 : a:b ,:nobody")
	want := map[string]string{"U1": "Sam", "U2": "", "U3": "<@U9> *x*", "U4": " a:b"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

func click(over string) payload {
	base := `{"type":"block_actions","team":{"id":"T1"},"channel":{"id":"C1"},"user":{"id":"U1","name":"k.handle"},
		"message":{"ts":"5.5"},"actions":[{"action_id":"guest_12h","value":"req1"}]}`
	var m, o map[string]json.RawMessage
	json.Unmarshal([]byte(base), &m)
	json.Unmarshal([]byte(over), &o)
	for k, v := range o {
		m[k] = v
	}
	raw, _ := json.Marshal(m)
	var p payload
	json.Unmarshal(raw, &p)
	return p
}

func TestDecide(t *testing.T) {
	cfg := &config{teamID: "T1", channelID: "C1", allowed: parseAllowed("U1:Sam,U2")}
	for _, c := range []struct {
		over    string
		want    string // the JSON n8n gets; empty = nothing sent
		refused bool
	}{
		{`{}`, `{"choice":"12h","requestId":"req1","userId":"U1","userName":"Sam","messageTs":"5.5"}`, false},
		{`{"user":{"id":"U2","username":"jan.peeters_x","name":"jan.peeters_x"},"actions":[{"action_id":"guest_revoke","value":"r2"}]}`,
			`{"choice":"revoke","requestId":"r2","userId":"U2","userName":"jan peeters x","messageTs":"5.5"}`, false},
		{`{"user":{"id":"U2","username":"only.username"}}`,
			`{"choice":"12h","requestId":"req1","userId":"U2","userName":"only username","messageTs":"5.5"}`, false},
		{`{"actions":[{"action_id":"guest_tomorrow","value":"r"}]}`, `{"choice":"tomorrow","requestId":"r","userId":"U1","userName":"Sam","messageTs":"5.5"}`, false},
		{`{"actions":[{"action_id":"guest_7d","value":"r"}]}`, `{"choice":"7d","requestId":"r","userId":"U1","userName":"Sam","messageTs":"5.5"}`, false},
		{`{"actions":[{"action_id":"guest_deny"}],"message":null}`, `{"choice":"deny","userId":"U1","userName":"Sam"}`, false},
		{`{"user":{"id":"U4","name":"stranger"}}`, "", true},
		{`{"user":{"id":"","name":"nobody"}}`, "", true},
		{`{"user":null}`, "", true},
		{`{"channel":{"id":"C2"}}`, "", true},
		{`{"team":{"id":"T2"}}`, "", true},
		{`{"team":null}`, "", true},
		{`{"actions":[{"action_id":"something_else","value":"req1"}]}`, "", false},
		{`{"actions":[]}`, "", false},
		{`{"type":"view_submission"}`, "", false},
	} {
		act, refused := cfg.decide(click(c.over))
		got := ""
		if act != nil {
			raw, _ := json.Marshal(act)
			got = string(raw)
		}
		if got != c.want || refused != c.refused {
			t.Errorf("%s:\n got %s refused=%v\nwant %s refused=%v", c.over, got, refused, c.want, c.refused)
		}
	}
}

// slack is a mock of apps.connections.open, Socket Mode and the n8n webhook in one server.
type slack struct {
	t      *testing.T
	srv    *httptest.Server
	mu     sync.Mutex
	conns  []*websocket.Conn
	acks   []string
	hooks  []string
	opens  int
	logs   bytes.Buffer
	wsURL  string
	silent bool // do not send hello
}

func newSlack(t *testing.T) *slack {
	s := &slack{t: t}
	s.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/open":
			s.mu.Lock()
			s.opens++
			url := s.wsURL
			s.mu.Unlock()
			if r.Header.Get("Authorization") != "Bearer xapp-test" {
				t.Error("app token not sent")
			}
			json.NewEncoder(w).Encode(map[string]any{"ok": true, "url": url})
		case "/hook":
			body, _ := io.ReadAll(r.Body)
			s.mu.Lock()
			s.hooks = append(s.hooks, r.Header.Get("X-Guest-Secret")+" "+string(body))
			s.mu.Unlock()
			w.Write([]byte("{}"))
		case "/ws":
			ws, err := websocket.Accept(w, r, nil)
			if err != nil {
				return
			}
			s.mu.Lock()
			s.conns = append(s.conns, ws)
			s.mu.Unlock()
			if !s.silent {
				ws.Write(context.Background(), websocket.MessageText, []byte(`{"type":"hello"}`))
			}
			for {
				_, data, err := ws.Read(context.Background())
				if err != nil {
					return
				}
				var ack struct {
					EnvelopeID string `json:"envelope_id"`
				}
				json.Unmarshal(data, &ack)
				s.mu.Lock()
				s.acks = append(s.acks, ack.EnvelopeID)
				s.mu.Unlock()
			}
		}
	}))
	s.wsURL = "ws" + strings.TrimPrefix(s.srv.URL, "http") + "/ws"
	t.Cleanup(s.srv.Close)
	return s
}

func (s *slack) bridge() *bridge {
	return newBridge(&config{appToken: "xapp-test", teamID: "T1", channelID: "C1", secret: "b1",
		n8nURL: s.srv.URL + "/hook", openURL: s.srv.URL + "/open", allowed: parseAllowed("U1:Sam")})
}

func (s *slack) conn(i int) *websocket.Conn {
	s.t.Helper()
	for range 300 {
		s.mu.Lock()
		if len(s.conns) > i {
			defer s.mu.Unlock()
			return s.conns[i]
		}
		s.mu.Unlock()
		time.Sleep(10 * time.Millisecond)
	}
	s.t.Fatalf("connection %d never came", i)
	return nil
}

func (s *slack) send(ws *websocket.Conn, msg string) {
	if err := ws.Write(context.Background(), websocket.MessageText, []byte(msg)); err != nil {
		s.t.Errorf("send: %v", err)
	}
}

func (s *slack) wait(what string, ok func() bool) {
	s.t.Helper()
	for range 300 {
		s.mu.Lock()
		done := ok()
		s.mu.Unlock()
		if done {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	s.t.Fatalf("timed out waiting for %s", what)
}

func envelope1(id, user string) string {
	return `{"envelope_id":"` + id + `","type":"interactive","payload":{"type":"block_actions","team":{"id":"T1"},
		"channel":{"id":"C1"},"user":{"id":"` + user + `","name":"h"},"message":{"ts":"5.5"},
		"actions":[{"action_id":"guest_12h","value":"req1"}]}}`
}

func TestSocketMode(t *testing.T) {
	s := newSlack(t)
	var logs bytes.Buffer
	var logMu sync.Mutex
	log.SetOutput(writerFunc(func(p []byte) (int, error) { logMu.Lock(); defer logMu.Unlock(); return logs.Write(p) }))
	defer log.SetOutput(io.Discard)
	b := s.bridge()
	go b.connect()
	first := s.conn(0)

	s.send(first, envelope1("e1", "U1"))
	s.send(first, envelope1("e1", "U1")) // redelivery: acked again, forwarded once
	s.send(first, envelope1("e2", "U4")) // stranger: acked, refused
	s.send(first, `not json`)
	s.send(first, `{"envelope_id":"e3","type":"events_api","payload":{}}`)
	s.wait("acks", func() bool { return len(s.acks) == 4 })
	s.wait("hook", func() bool { return len(s.hooks) == 1 })
	time.Sleep(100 * time.Millisecond)
	s.mu.Lock()
	if !reflect.DeepEqual(s.acks, []string{"e1", "e1", "e2", "e3"}) {
		t.Errorf("acks: %v", s.acks)
	}
	if len(s.hooks) != 1 || s.hooks[0] != `b1 {"choice":"12h","requestId":"req1","userId":"U1","userName":"Sam","messageTs":"5.5"}` {
		t.Errorf("hooks: %v", s.hooks)
	}
	s.mu.Unlock()

	// Slack announces a disconnect: a second connection takes over, clicks on it are handled
	s.send(first, `{"type":"disconnect","reason":"refresh_requested"}`)
	second := s.conn(1)
	s.send(second, envelope1("e4", "U1"))
	s.wait("hook over the new connection", func() bool { return len(s.hooks) == 2 })

	// the connection drops without notice: the bridge connects again by itself
	second.CloseNow()
	first.CloseNow()
	third := s.conn(2)
	s.send(third, envelope1("e5", "U1"))
	s.wait("hook after reconnect", func() bool { return len(s.hooks) == 3 })

	logMu.Lock()
	out := logs.String()
	logMu.Unlock()
	if strings.Contains(out, "xapp-test") || strings.Contains(out, "b1") || strings.Contains(out, "127.0.0.1") {
		t.Errorf("secret or address in the log:\n%s", out)
	}
	if strings.Count(out, "refused click from user U4 in channel C1") != 1 || strings.Count(out, "12h by U1: n8n HTTP 200") != 3 {
		t.Errorf("log:\n%s", out)
	}
}

type writerFunc func([]byte) (int, error)

func (f writerFunc) Write(p []byte) (int, error) { return f(p) }

func TestOpenRefusesWhatIsNotSlack(t *testing.T) {
	log.SetOutput(io.Discard)
	answer := ""
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(answer)) }))
	defer srv.Close()
	b := newBridge(&config{appToken: "xapp-test", openURL: srv.URL})
	b.client = srv.Client()
	for a, want := range map[string]string{
		`{"ok":true,"url":"ws://plain.example/"}`:      "not wss",
		`{"ok":true,"url":"https://x.example/"}`:       "not wss",
		`{"ok":true}`:                                  "not wss",
		`{"ok":false,"error":"invalid_auth"}`:          "invalid_auth",
		`{"ok":false,"error":"<b>\u0000x` + "`" + `"}`: "apps.connections.open: bx",
		`<html>`: "not JSON",
	} {
		answer = a
		if _, err := b.open(); err == nil || !strings.Contains(err.Error(), want) || strings.Contains(err.Error(), "xapp") {
			t.Errorf("%s: %v", a, err)
		}
	}
	answer = `{"ok":true,"url":"wss://wss-primary.slack.com/link/?ticket=1"}`
	if url, err := b.open(); err != nil || !strings.HasPrefix(url, "wss://") {
		t.Errorf("%v", err)
	}
}

func TestBackoffAndStuck(t *testing.T) {
	b := newBridge(&config{})
	for _, want := range []time.Duration{time.Second, 2 * time.Second, 4 * time.Second, 8 * time.Second, 16 * time.Second,
		32 * time.Second, time.Minute, time.Minute} {
		if got := b.backoff(); got != want {
			t.Errorf("delay %v, want %v", got, want)
		}
	}
	if b.stuck() {
		t.Error("stuck right after start")
	}
	b.lastHello = time.Now().Add(-stuckAfter - time.Second)
	if !b.stuck() {
		t.Error("not stuck after 25 minutes without hello")
	}
	for i := range maxSeen + 10 {
		if !b.first(string(rune('a'+i%26)) + strings.Repeat("x", i)) {
			t.Fatal("new envelope seen as old")
		}
	}
	if len(b.seen) != maxSeen || len(b.seenOrder) != maxSeen {
		t.Errorf("dedupe table not bounded: %d", len(b.seen))
	}
}
