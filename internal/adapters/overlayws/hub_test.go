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
