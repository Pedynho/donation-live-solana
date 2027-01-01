package overlayws

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"github.com/Pedynho/donation-live-solana/internal/app"
	"github.com/Pedynho/donation-live-solana/internal/domain"
)

// Listener receives what the overlay reports. *app.Dispatcher implements it.
type Listener interface {
	OverlayConnected(lastEndedAlertID string)
	OverlayDisconnected()
	AlertStarted(id string)
	AlertEnded(id string)
	AlertError(id, reason string)
}

// Hub accepts overlay connections on /overlay/ws and broadcasts to them. The overlay proves it has
// the token either in the URL (?token=…) or, preferably, in its first message ({"type":"hello",
// "token":…}), which keeps the token out of URLs, OBS settings and proxy logs.
type Hub struct {
	Token        string
	Listener     Listener
	PingInterval time.Duration
	HelloTimeout time.Duration
	Log          *slog.Logger

	mu      sync.Mutex
	clients map[*client]struct{}
}

type client struct{ send chan any }

// NewHub builds a hub.
func NewHub(token string, l Listener, log *slog.Logger) *Hub {
	if log == nil {
		log = slog.Default()
	}
	return &Hub{Token: token, Listener: l, PingInterval: 20 * time.Second, HelloTimeout: 3 * time.Second,
		Log: log, clients: map[*client]struct{}{}}
}

var _ app.OverlaySender = (*Hub)(nil)

// Connected reports whether at least one overlay said hello.
func (h *Hub) Connected() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.clients) > 0
}

func (h *Hub) broadcast(v any) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for c := range h.clients {
		select {
		case c.send <- v:
		default:
			h.Log.Warn("overlay send buffer full, dropping message")
		}
	}
}

// SendPlay sends alert.play to every connected overlay.
func (h *Hub) SendPlay(_ context.Context, a domain.Alert) error {
	h.broadcast(NewPlayMsg(a))
	return nil
}

// SendSkip sends alert.skip.
func (h *Hub) SendSkip(_ context.Context, id string) error {
	h.broadcast(SimpleMsg{Type: "alert.skip", Version: ProtocolVersion, AlertID: id})
	return nil
}

func (h *Hub) validToken(tok string) bool {
	return h.Token != "" && subtle.ConstantTimeCompare([]byte(tok), []byte(h.Token)) == 1
}

// ServeHTTP upgrades the connection after checking the token.
func (h *Hub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	tok := r.URL.Query().Get("token")
	tokenInURL := tok != ""
	if h.Token == "" || (tokenInURL && !h.validToken(tok)) {
		http.Error(w, "invalid overlay token", http.StatusUnauthorized)
		return
	}
	// The token authenticates the page; OBS browser sources send varied Origin headers.
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
	if err != nil {
		return
	}
	defer conn.CloseNow()
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()

	lastEnded := ""
	helloCtx, helloCancel := context.WithTimeout(ctx, h.HelloTimeout)
	var first InMsg
	helloErr := wsjson.Read(helloCtx, conn, &first)
	helloCancel()
	if !tokenInURL && (helloErr != nil || first.Type != "hello" || !h.validToken(first.Token)) {
		h.Log.Warn("overlay rejected: no valid token in the URL or in hello")
		conn.Close(websocket.StatusPolicyViolation, "invalid overlay token")
		return
	}
	if helloErr == nil && first.Type == "hello" {
		lastEnded = first.LastEndedAlertID
	} else if helloErr == nil {
		h.Log.Warn("overlay did not start with hello", "type", first.Type)
	}
	if ctx.Err() != nil {
		return
	}

	c := &client{send: make(chan any, 32)}
	h.mu.Lock()
	h.clients[c] = struct{}{}
	h.mu.Unlock()
	h.Log.Info("overlay connected", "lastEndedAlertId", lastEnded)
	h.Listener.OverlayConnected(lastEnded)
	defer func() {
		h.mu.Lock()
		delete(h.clients, c)
		h.mu.Unlock()
		h.Log.Info("overlay disconnected")
		h.Listener.OverlayDisconnected()
	}()
	if first.Type != "" && first.Type != "hello" {
		h.handle(first)
	}

	go func() { // writer
		defer cancel()
		ping := time.NewTicker(h.PingInterval)
		defer ping.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case v := <-c.send:
				if err := writeJSON(ctx, conn, v); err != nil {
					return
				}
			case <-ping.C:
				if err := writeJSON(ctx, conn, SimpleMsg{Type: "ping", Version: ProtocolVersion}); err != nil {
					return
				}
			}
		}
	}()

	for {
		var m InMsg
		if err := wsjson.Read(ctx, conn, &m); err != nil {
			return
		}
		h.handle(m)
	}
}

func writeJSON(ctx context.Context, c *websocket.Conn, v any) error {
	wctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return c.Write(wctx, websocket.MessageText, b)
}

// handle routes one overlay message. A missing version is read as 1.
func (h *Hub) handle(m InMsg) {
	if m.Version != 0 && m.Version != ProtocolVersion {
		h.Log.Warn("overlay message with unknown version", "type", m.Type, "version", m.Version)
	}
	switch m.Type {
	case "alert.started":
		h.Listener.AlertStarted(m.AlertID)
	case "alert.ended":
		h.Listener.AlertEnded(m.AlertID)
	case "alert.error":
		h.Listener.AlertError(m.AlertID, m.Reason)
	case "pong", "hello":
	default:
		h.Log.Warn("unknown overlay message", "type", m.Type)
	}
}
