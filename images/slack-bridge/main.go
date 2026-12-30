// Slack Socket Mode -> n8n: opens an outbound WebSocket to Slack and hands button clicks to n8n, so nothing has
// to be reachable from the internet. It listens on nothing.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/signal"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/coder/websocket"
)

var version = "dev"

const (
	slackOpenURL = "https://slack.com/api/apps.connections.open"
	callTimeout  = 15 * time.Second
	helloTimeout = 20 * time.Second
	// connections are replaced on a timer: a half-open socket gives no event, this bounds how long clicks get lost
	rotateEvery = 10 * time.Minute
	// a ping that gets no answer finds a dead socket sooner than the rotation does
	pingEvery = time.Minute
	// no hello for this long means connecting is stuck: exit and let Kubernetes restart the pod
	stuckAfter = 25 * time.Minute
	maxMessage = 1 << 20
	maxSeen    = 500
	maxDelay   = time.Minute
)

var choices = map[string]string{"guest_12h": "12h", "guest_tomorrow": "tomorrow", "guest_7d": "7d",
	"guest_deny": "deny", "guest_revoke": "revoke"}

var dotsAndUnderscores = regexp.MustCompile(`[._]+`)

// Slack error codes look like invalid_auth; anything else in that field is not worth a log line
var errorCode = regexp.MustCompile(`[^a-z0-9_]`)

// plain makes a name safe to show: no control or format characters, no markup, no Slack mrkdwn, at most 40
// UTF-16 units.
func plain(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r == utf8.RuneError || !unicode.IsGraphic(r) || strings.ContainsRune("<>&|*~`", r) {
			continue
		}
		b.WriteRune(r)
	}
	out, n := strings.TrimSpace(dotsAndUnderscores.ReplaceAllString(b.String(), " ")), 0
	for i, r := range out {
		if n++; r > 0xFFFF {
			n++
		}
		if n > 40 {
			return strings.TrimSpace(out[:i])
		}
	}
	return out
}

// parseAllowed reads "ID" or "ID:Name" entries; the name is what the guest sees as approver. Without one the
// Slack handle from the click is used, which needs no extra scope (a display name would need users:read).
func parseAllowed(list string) map[string]string {
	allowed := map[string]string{}
	for _, item := range strings.Split(list, ",") {
		id, name, _ := strings.Cut(strings.TrimSpace(item), ":")
		if id = strings.TrimSpace(id); id != "" {
			allowed[id] = name
		}
	}
	return allowed
}

type config struct {
	appToken, teamID, channelID, n8nURL, secret, openURL string
	allowed                                              map[string]string
}

type ident struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Username string `json:"username"`
}

type payload struct {
	Type    string `json:"type"`
	Team    ident  `json:"team"`
	Channel ident  `json:"channel"`
	User    ident  `json:"user"`
	Message struct {
		TS any `json:"ts"`
	} `json:"message"`
	Actions []struct {
		ActionID string `json:"action_id"`
		Value    any    `json:"value"`
	} `json:"actions"`
}

type envelope struct {
	Type       string  `json:"type"`
	EnvelopeID string  `json:"envelope_id"`
	Payload    payload `json:"payload"`
}

type action struct {
	Choice    string `json:"choice"`
	RequestID any    `json:"requestId,omitempty"`
	UserID    string `json:"userId"`
	UserName  string `json:"userName"`
	MessageTS any    `json:"messageTs,omitempty"`
}

// decide turns a click into what n8n gets, or refuses it. A click only counts from the right workspace, the
// right channel and a listed member; everything else Slack may deliver is dropped here.
func (c *config) decide(p payload) (act *action, refused bool) {
	if p.Type != "block_actions" || len(p.Actions) == 0 {
		return nil, false
	}
	choice, ok := choices[p.Actions[0].ActionID]
	if !ok {
		return nil, false
	}
	mapped, listed := c.allowed[p.User.ID]
	if p.Team.ID != c.teamID || p.Channel.ID != c.channelID || !listed || p.User.ID == "" {
		return nil, true
	}
	name := plain(mapped)
	if name == "" {
		if name = plain(p.User.Name); name == "" {
			name = plain(p.User.Username)
		}
	}
	return &action{Choice: choice, RequestID: p.Actions[0].Value, UserID: p.User.ID, UserName: name,
		MessageTS: p.Message.TS}, false
}

type bridge struct {
	cfg    *config
	client *http.Client

	mu         sync.Mutex
	current    *websocket.Conn
	connecting bool
	delay      time.Duration
	lastHello  time.Time
	seen       map[string]bool
	seenOrder  []string
}

func newBridge(cfg *config) *bridge {
	return &bridge{cfg: cfg, delay: time.Second, lastHello: time.Now(), seen: map[string]bool{},
		client: &http.Client{
			Timeout:   callTimeout,
			Transport: &http.Transport{MaxIdleConns: 2, IdleConnTimeout: 30 * time.Second, TLSHandshakeTimeout: 10 * time.Second},
			// neither Slack nor n8n redirects; following one could carry a token or the secret elsewhere
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		}}
}

func (b *bridge) forward(p payload) {
	act, refused := b.cfg.decide(p)
	if refused {
		log.Printf("refused click from user %s in channel %s", plain(p.User.ID), plain(p.Channel.ID))
		return
	}
	if act == nil {
		return
	}
	body, _ := json.Marshal(act)
	req, err := http.NewRequest(http.MethodPost, b.cfg.n8nURL, bytes.NewReader(body))
	if err != nil {
		log.Print("n8n: bad url")
		return
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Guest-Secret", b.cfg.secret)
	res, err := b.client.Do(req)
	if err != nil {
		log.Printf("%s by %s: n8n gave no answer", act.Choice, act.UserID)
		return
	}
	io.Copy(io.Discard, io.LimitReader(res.Body, 64<<10))
	res.Body.Close()
	log.Printf("%s by %s: n8n HTTP %d", act.Choice, act.UserID, res.StatusCode)
}

// open asks Slack for a one-time WebSocket address.
func (b *bridge) open() (string, error) {
	req, err := http.NewRequest(http.MethodPost, b.cfg.openURL, nil)
	if err != nil {
		return "", errors.New("apps.connections.open: bad url")
	}
	req.Header.Set("Authorization", "Bearer "+b.cfg.appToken)
	res, err := b.client.Do(req)
	if err != nil {
		return "", errors.New("apps.connections.open: no answer")
	}
	defer res.Body.Close()
	var body struct {
		OK    bool   `json:"ok"`
		URL   string `json:"url"`
		Error string `json:"error"`
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 64<<10)).Decode(&body); err != nil {
		return "", fmt.Errorf("apps.connections.open: HTTP %d, not JSON", res.StatusCode)
	}
	if !body.OK {
		return "", fmt.Errorf("apps.connections.open: %s", errorCode.ReplaceAllString(body.Error, ""))
	}
	// plain ws only when the API address itself is plain http, which is the local test and nothing else
	if !strings.HasPrefix(body.URL, "wss://") && !(strings.HasPrefix(b.cfg.openURL, "http://") && strings.HasPrefix(body.URL, "ws://")) {
		return "", errors.New("apps.connections.open: address is not wss")
	}
	return body.URL, nil
}

func (b *bridge) connect() {
	b.mu.Lock()
	if b.connecting {
		b.mu.Unlock()
		return
	}
	b.connecting = true
	b.mu.Unlock()

	url, err := b.open()
	var ws *websocket.Conn
	if err == nil {
		ctx, cancel := context.WithTimeout(context.Background(), helloTimeout)
		ws, _, err = websocket.Dial(ctx, url, &websocket.DialOptions{HTTPClient: &http.Client{Transport: b.client.Transport}})
		cancel()
		if err != nil {
			err = errors.New("websocket: could not connect") // the address holds a ticket: keep it out of the log
		}
	}
	if err != nil {
		log.Print(err)
		b.mu.Lock()
		b.connecting = false
		b.mu.Unlock()
		b.retry()
		return
	}
	ws.SetReadLimit(maxMessage)
	go b.read(ws)
}

func (b *bridge) retry() { time.AfterFunc(b.backoff(), b.connect) }

// backoff gives the wait before the next attempt and doubles it, up to a minute; a hello resets it.
func (b *bridge) backoff() time.Duration {
	b.mu.Lock()
	defer b.mu.Unlock()
	delay := b.delay
	b.delay = min(b.delay*2, maxDelay)
	return delay
}

func (b *bridge) read(ws *websocket.Conn) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	giveUp := time.AfterFunc(helloTimeout, func() { ws.CloseNow() })
	defer giveUp.Stop()
	go b.keepAlive(ctx, ws)
	for {
		_, data, err := ws.Read(ctx)
		if err != nil {
			break
		}
		var msg envelope
		if json.Unmarshal(data, &msg) != nil {
			continue
		}
		switch {
		case msg.Type == "hello":
			giveUp.Stop()
			b.hello(ws)
		case msg.Type == "disconnect":
			go b.connect()
		case msg.EnvelopeID != "":
			// ack first, Slack wants it within 3 s
			ack, _ := json.Marshal(map[string]string{"envelope_id": msg.EnvelopeID})
			wctx, wcancel := context.WithTimeout(ctx, 5*time.Second)
			ws.Write(wctx, websocket.MessageText, ack)
			wcancel()
			if b.first(msg.EnvelopeID) && msg.Type == "interactive" {
				go b.forward(msg.Payload)
			}
		}
	}
	ws.CloseNow()
	b.mu.Lock()
	again := false
	if ws == b.current {
		b.current, again = nil, true
	} else if b.connecting {
		// this was the connection being set up (no hello yet)
		b.connecting, again = false, true
	}
	b.mu.Unlock()
	if again {
		b.retry()
	}
}

func (b *bridge) hello(ws *websocket.Conn) {
	b.mu.Lock()
	old := b.current
	b.current, b.connecting, b.delay, b.lastHello = ws, false, time.Second, time.Now()
	b.mu.Unlock()
	if old != nil && old != ws {
		// the old connection stays a moment for clicks already on their way
		time.AfterFunc(5*time.Second, func() { old.Close(websocket.StatusNormalClosure, "") })
	}
	log.Print("connected")
}

func (b *bridge) keepAlive(ctx context.Context, ws *websocket.Conn) {
	tick := time.NewTicker(pingEvery)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			pctx, cancel := context.WithTimeout(ctx, 10*time.Second)
			err := ws.Ping(pctx)
			cancel()
			if err != nil {
				ws.CloseNow()
				return
			}
		}
	}
}

// first reports whether an envelope is new: Slack redelivers when an ack was late.
func (b *bridge) first(id string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.seen[id] {
		return false
	}
	b.seen[id] = true
	b.seenOrder = append(b.seenOrder, id)
	if len(b.seenOrder) > maxSeen {
		delete(b.seen, b.seenOrder[0])
		b.seenOrder = b.seenOrder[1:]
	}
	return true
}

func (b *bridge) stuck() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return time.Since(b.lastHello) > stuckAfter
}

func main() {
	log.SetFlags(0)
	if len(os.Args) > 1 && os.Args[1] == "-version" {
		os.Stdout.WriteString(version + "\n")
		return
	}
	cfg := &config{appToken: os.Getenv("SLACK_APP_TOKEN"), teamID: os.Getenv("SLACK_TEAM_ID"),
		channelID: os.Getenv("SLACK_CHANNEL_ID"), n8nURL: os.Getenv("N8N_URL"), secret: os.Getenv("SHARED_SECRET"),
		openURL: os.Getenv("SLACK_OPEN_URL"), allowed: parseAllowed(os.Getenv("SLACK_ALLOWED_USERS"))}
	if cfg.openURL == "" {
		cfg.openURL = slackOpenURL
	}
	if cfg.appToken == "" || cfg.teamID == "" || cfg.channelID == "" || cfg.n8nURL == "" || cfg.secret == "" || len(cfg.allowed) == 0 {
		log.Fatal("SLACK_APP_TOKEN, SLACK_TEAM_ID, SLACK_CHANNEL_ID, SLACK_ALLOWED_USERS, N8N_URL and SHARED_SECRET are required")
	}
	b := newBridge(cfg)
	go b.connect()
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGTERM, syscall.SIGINT)
	rotate, watch := time.NewTicker(rotateEvery), time.NewTicker(time.Minute)
	for {
		select {
		case <-rotate.C:
			go b.connect()
		case <-watch.C:
			if b.stuck() {
				log.Fatal("no Slack hello for too long, exiting")
			}
		case <-stop:
			return
		}
	}
}
