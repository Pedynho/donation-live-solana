package overlayws

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"github.com/Pedynho/donation-live-solana/internal/domain"
)

type rec struct {
	mu     sync.Mutex
	events []string
}

func (r *rec) add(s string)                 { r.mu.Lock(); r.events = append(r.events, s); r.mu.Unlock() }
func (r *rec) OverlayConnected(l string)    { r.add("connected:" + l) }
func (r *rec) OverlayDisconnected()         { r.add("disconnected") }
func (r *rec) AlertStarted(id string)       { r.add("started:" + id) }
func (r *rec) AlertEnded(id string)         { r.add("ended:" + id) }
func (r *rec) AlertError(id, reason string) { r.add("error:" + id + ":" + reason) }
func (r *rec) has(s string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, e := range r.events {
		if e == s {
			return true
		}
	}
	return false
}

func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	for i := 0; i < 200; i++ {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("condition not met")
}

func TestProtocol(t *testing.T) {
	r := &rec{}
	hub := NewHub("secret", r, nil)
	hub.PingInterval = 50 * time.Millisecond
	srv := httptest.NewServer(hub)
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http")

	if _, _, err := websocket.Dial(ctx, wsURL+"?token=wrong", nil); err == nil {
		t.Fatal("wrong token accepted")
	}
	conn, _, err := websocket.Dial(ctx, wsURL+"?token=secret", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.CloseNow()
	_ = wsjson.Write(ctx, conn, map[string]any{"type": "hello", "version": 1, "lastEndedAlertId": "A0"})
	waitFor(t, func() bool { return hub.Connected() && r.has("connected:A0") })

	_ = hub.SendPlay(ctx, domain.Alert{ID: "A1", Anonymous: true, Amount: domain.Amount{Asset: domain.SOL, Units: 500_000_000},
		CreatedAt: time.Date(2027, 1, 1, 20, 15, 3, 0, time.UTC)})
	var raw map[string]any
	for {
		if err := wsjson.Read(ctx, conn, &raw); err != nil {
			t.Fatal(err)
		}
		if raw["type"] != "ping" {
			break
		}
	}
	b, _ := json.Marshal(raw)
	want := `{"alertId":"A1","amount":{"asset":"SOL","display":"0,5 SOL","value":"0.5"},"audio":null,"createdAt":"2027-01-01T20:15:03Z","donorName":null,"message":null,"tier":"default","type":"alert.play","version":1}`
	if string(b) != want {
		t.Fatalf("alert.play\n got %s\nwant %s", b, want)
	}
	_ = wsjson.Write(ctx, conn, map[string]any{"type": "alert.started", "version": 1, "alertId": "A1"})
	_ = wsjson.Write(ctx, conn, map[string]any{"type": "alert.error", "version": 1, "alertId": "A1", "reason": "audio_blocked"})
	_ = wsjson.Write(ctx, conn, map[string]any{"type": "alert.ended", "alertId": "A1"}) // no version: read as 1
	_ = wsjson.Write(ctx, conn, map[string]any{"type": "pong", "version": 1})
	waitFor(t, func() bool { return r.has("started:A1") && r.has("error:A1:audio_blocked") && r.has("ended:A1") })

	_ = hub.SendSkip(ctx, "A1")
	for {
		if err := wsjson.Read(ctx, conn, &raw); err != nil {
			t.Fatal(err)
		}
		if raw["type"] == "alert.skip" {
			break
		}
	}
	conn.Close(websocket.StatusNormalClosure, "")
	waitFor(t, func() bool { return !hub.Connected() && r.has("disconnected") })
}

func TestPlayMsgWithDonorAndAudio(t *testing.T) {
	m := NewPlayMsg(domain.Alert{ID: "x", DonorName: "Fulano", Message: "",
		Amount: domain.Amount{Asset: domain.USDC, Units: 5_000_000},
		Audio:  &domain.Audio{URL: "http://a/x.wav", Mime: "audio/wav", DurationMs: 8400}})
	if m.DonorName == nil || *m.DonorName != "Fulano" || m.Message == nil || m.Audio.DurationMs != 8400 || m.Amount.Display != "5 USDC" {
		t.Fatalf("%+v", m)
	}
}

// Finding 9 of docs/security-review-2027-01.md: the token in the URL shows up in OBS settings,
// history and proxy logs. The overlay may now send it in hello instead (the URL still works).
func TestTokenInHello(t *testing.T) {
	r := &rec{}
	hub := NewHub("secret", r, nil)
	hub.HelloTimeout = 300 * time.Millisecond
	srv := httptest.NewServer(hub)
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http")

	good, _, err := websocket.Dial(ctx, wsURL, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer good.CloseNow()
	_ = wsjson.Write(ctx, good, map[string]any{"type": "hello", "version": 1, "token": "secret", "lastEndedAlertId": "B0"})
	waitFor(t, func() bool { return hub.Connected() && r.has("connected:B0") })

	for name, first := range map[string]map[string]any{
		"wrong token": {"type": "hello", "version": 1, "token": "nope"},
		"no token":    {"type": "hello", "version": 1},
		"not hello":   {"type": "alert.ended", "alertId": "x", "token": "secret"},
	} {
		bad, _, err := websocket.Dial(ctx, wsURL, nil)
		if err != nil {
			t.Fatal(err)
		}
		_ = wsjson.Write(ctx, bad, first)
		var m map[string]any
		err = wsjson.Read(ctx, bad, &m)
		if websocket.CloseStatus(err) != websocket.StatusPolicyViolation {
			t.Errorf("%s: want close 1008, got %v (%v)", name, err, m)
		}
		bad.CloseNow()
	}

	silent, _, err := websocket.Dial(ctx, wsURL, nil) // says nothing: dropped after HelloTimeout
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := wsjson.Read(ctx, silent, &m); err == nil {
		t.Errorf("silent client kept the connection: %v", m)
	}
	silent.CloseNow()
	if r.has("ended:x") {
		t.Fatal("a message from an unauthenticated client reached the dispatcher")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	n := 0
	for _, e := range r.events {
		if strings.HasPrefix(e, "connected:") {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("only the client with the right token may connect, got %d connections: %v", n, r.events)
	}
}
