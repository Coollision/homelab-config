package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	retryMS     = 10 * 60 * 1000 // one request per ten minutes
	cooldownMS  = 30 * 1000
	helloMS     = 10 * 1000
	cacheMS     = 2000
	maxN8NCalls = 8
	maxEntries  = 4096 // far above any guest subnet; only bounds memory
	maxNameLen  = 40
	maxBody     = 1000
	n8nTimeout  = 10 * time.Second
	maxAnswer   = 16 << 10
)

var states = map[string]bool{"pending": true, "approving": true, "approved": true, "denied": true, "expired": true,
	"revoked": true, "unknown": true, "busy": true}

// info is all a guest ever gets to see.
type info struct {
	State string `json:"state"`
	Left  int    `json:"left"`  // seconds until a pending request expires
	Retry int    `json:"retry"` // seconds until a new request is accepted
	By    string `json:"by"`
	Until string `json:"until"`
	Name  string `json:"name"` // remembered for a device that was let in before
	Auto  bool   `json:"auto"`
}

func (i info) json() []byte {
	b, _ := json.Marshal(i)
	return b
}

// plain keeps short, harmless text: no control or format characters, no markup, no Slack mrkdwn. max counts
// UTF-16 units, as the page and n8n do.
func plain(v any, max int) string {
	s, _ := v.(string)
	var b strings.Builder
	for _, r := range s {
		if r == utf8.RuneError || !unicode.IsGraphic(r) || strings.ContainsRune("<>&|*_~`", r) {
			continue
		}
		b.WriteRune(r)
	}
	out, n := strings.TrimSpace(b.String()), 0
	for i, r := range out {
		if n++; r > 0xFFFF {
			n++
		}
		if n > max {
			return out[:i]
		}
	}
	return out
}

func seconds(v any) int {
	var f float64
	switch t := v.(type) {
	case float64:
		f = t
	case string:
		f, _ = strconv.ParseFloat(strings.TrimSpace(t), 64)
	}
	if math.IsNaN(f) || math.IsInf(f, 0) || f <= 0 {
		return 0
	}
	return int(math.Min(math.Floor(f+0.5), 86400))
}

// filter: n8n's answer is never passed on as is, only known states and short plain fields reach the guest.
func filter(v any) info {
	m, _ := v.(map[string]any)
	out := info{State: "unknown", Left: seconds(m["left"]), Retry: seconds(m["retry"]), By: plain(m["by"], 40),
		Until: plain(m["until"], 20), Name: plain(m["name"], maxNameLen)}
	if s, _ := m["state"].(string); states[s] {
		out.State = s
	}
	out.Auto, _ = m["auto"].(bool)
	return out
}

// backend is n8n: path is guest-status or guest-request.
type backend func(path string, body map[string]any) (info, error)

func newN8N(base, secret string) backend {
	client := &http.Client{
		Transport: &http.Transport{ // no proxy from the environment, a few kept-alive connections at most
			MaxIdleConns: 4, MaxIdleConnsPerHost: 4, IdleConnTimeout: 60 * time.Second,
			ResponseHeaderTimeout: n8nTimeout,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	return func(path string, body map[string]any) (info, error) {
		ctx, cancel := context.WithTimeout(context.Background(), n8nTimeout)
		defer cancel()
		payload, _ := json.Marshal(body)
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/"+path, bytes.NewReader(payload))
		if err != nil {
			return info{}, fmt.Errorf("n8n %s: bad url", path)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Guest-Secret", secret)
		res, err := client.Do(req)
		if err != nil {
			// not err itself: it would put the full URL in the log
			return info{}, fmt.Errorf("n8n %s: no answer", path)
		}
		defer res.Body.Close()
		if res.StatusCode < 200 || res.StatusCode > 299 {
			return info{}, fmt.Errorf("n8n %s: HTTP %d", path, res.StatusCode)
		}
		var v any
		if err := json.NewDecoder(io.LimitReader(res.Body, maxAnswer)).Decode(&v); err != nil {
			return info{}, fmt.Errorf("n8n %s: answer is not JSON", path)
		}
		return filter(v), nil
	}
}

type entry struct {
	info       info
	checked    int64 // ms
	blockUntil int64 // ms: until then a POST is answered from here
	posting    bool
	hello      int64 // ms: last time n8n was asked whether the device is known
}

type poll struct {
	block int64 // the block seen when the poll started: if it differs afterwards, a POST is newer than the answer
	hello int64
	done  chan struct{}
	got   info
	err   error
}

type state struct {
	mu       sync.Mutex
	call     backend
	now      func() int64
	requests map[string]*entry // by guest address
	polls    map[string]*poll  // status lookup in flight
	active   int
}

func newState(call backend) *state {
	return &state{call: call, now: func() int64 { return time.Now().UnixMilli() },
		requests: map[string]*entry{}, polls: map[string]*poll{}}
}

func (s *state) store(ip string, e *entry) {
	if _, ok := s.requests[ip]; ok || len(s.requests) < maxEntries {
		s.requests[ip] = e
	}
}

// status: one lookup per address at a time, and the entry is re-read afterwards because a POST may have changed
// it meanwhile. hello (first page load) also asks n8n whether the device is known; that costs a UniFi lookup,
// so it is spaced out.
func (s *state) status(ip string, hello bool) (info, error) {
	s.mu.Lock()
	now := s.now()
	before := s.requests[ip]
	if before != nil && (before.posting || now-before.checked < cacheMS) {
		defer s.mu.Unlock()
		return before.info, nil
	}
	p := s.polls[ip]
	if p == nil {
		if s.active >= maxN8NCalls {
			defer s.mu.Unlock()
			if before != nil {
				return before.info, nil
			}
			return filter(nil), nil
		}
		p = &poll{done: make(chan struct{})}
		if before != nil {
			p.block, p.hello = before.blockUntil, before.hello
		}
		body := map[string]any{"ip": ip}
		if hello && now-p.hello > helloMS {
			p.hello = now
			body["hello"] = true
		}
		s.polls[ip] = p
		s.active++
		go s.poll(ip, p, body)
	}
	s.mu.Unlock()
	<-p.done
	return p.got, p.err
}

func (s *state) poll(ip string, p *poll, body map[string]any) {
	got, err := s.call("guest-status", body)
	s.mu.Lock()
	defer s.mu.Unlock()
	defer close(p.done)
	s.active--
	delete(s.polls, ip)
	if p.got, p.err = got, err; err != nil {
		return
	}
	cur := s.requests[ip]
	if cur != nil && (cur.posting || cur.blockUntil != p.block) {
		p.got = cur.info
		return
	}
	var block int64
	if cur != nil {
		block = cur.blockUntil
	}
	// access that is gone (revoked, removed in UniFi) lifts the ten-minute lock
	if now := s.now(); (got.State == "unknown" || got.State == "revoked") && block > now+cooldownMS {
		block = now + cooldownMS
	}
	s.store(ip, &entry{info: got, checked: s.now(), blockUntil: block, hello: p.hello})
}

// request: looking the entry up and claiming it happen under one lock, so two POSTs cannot both reach n8n.
func (s *state) request(ip, name string) (info, error) {
	s.mu.Lock()
	now := s.now()
	known := s.requests[ip]
	if known != nil && now < known.blockUntil {
		defer s.mu.Unlock()
		return known.info, nil
	}
	if s.active >= maxN8NCalls || (known == nil && len(s.requests) >= maxEntries) {
		s.mu.Unlock()
		return info{State: "busy"}, nil
	}
	var hello int64
	if known != nil {
		hello = known.hello
	}
	s.requests[ip] = &entry{info: info{State: "pending"}, checked: now, blockUntil: now + retryMS, posting: true, hello: hello}
	s.active++
	s.mu.Unlock()

	got, err := s.call("guest-request", map[string]any{"ip": ip, "name": name})

	s.mu.Lock()
	defer s.mu.Unlock()
	s.active--
	now = s.now()
	if err != nil {
		s.requests[ip] = &entry{info: filter(nil), checked: now, blockUntil: now + 5000, hello: hello}
		return info{}, err
	}
	// a request that never reached Slack must not lock the guest out for ten minutes
	wait := int64(cooldownMS)
	if got.State == "pending" || got.State == "denied" {
		wait = retryMS
	}
	s.requests[ip] = &entry{info: got, checked: now, blockUntil: now + wait, hello: hello}
	return got, nil
}

func (s *state) sweep() {
	for range time.Tick(time.Minute) {
		s.mu.Lock()
		now := s.now()
		for ip, e := range s.requests {
			if !e.posting && now > e.blockUntil && now-e.checked > retryMS {
				delete(s.requests, ip)
			}
		}
		s.mu.Unlock()
	}
}

// readName returns the cleaned name, or the HTTP status to refuse with.
func readName(w http.ResponseWriter, r *http.Request) (string, int) {
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBody))
	if err != nil {
		return "", http.StatusRequestEntityTooLarge
	}
	var body struct {
		Name any `json:"name"`
	}
	if json.Unmarshal(raw, &body) != nil {
		return "", http.StatusBadRequest
	}
	name := plain(body.Name, maxNameLen)
	if name == "" {
		return "", http.StatusBadRequest
	}
	return name, 0
}
