package main

import (
	"context"
	"net"
	"net/http"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"github.com/Pedynho/donation-live-solana/internal/adapters/overlayws"
)

type nopListener struct{}

func (nopListener) OverlayConnected(string)   {}
func (nopListener) OverlayDisconnected()      {}
func (nopListener) AlertStarted(string)       {}
func (nopListener) AlertEnded(string)         {}
func (nopListener) AlertError(string, string) {}

func serve(t *testing.T, h http.Handler, to httpTimeouts) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := newHTTPServer(ln.Addr().String(), h, to)
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })
	return ln.Addr().String()
}

// Finding 3: the server only had ReadHeaderTimeout, so slow clients could hold connections open.
func TestHTTPServerHasAllTimeouts(t *testing.T) {
	srv := newHTTPServer(":0", http.NotFoundHandler(), defaultHTTPTimeouts)
	if srv.ReadHeaderTimeout == 0 || srv.ReadTimeout == 0 || srv.WriteTimeout == 0 || srv.IdleTimeout == 0 {
		t.Fatalf("missing timeouts: %+v", srv)
	}
}

func TestSlowBodyIsCut(t *testing.T) {
	addr := serve(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		buf := make([]byte, 1)
		for {
			if _, err := r.Body.Read(buf); err != nil {
				return
			}
		}
	}), httpTimeouts{ReadHeader: time.Second, Read: 300 * time.Millisecond, Write: time.Second, Idle: time.Second})
	c, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	_, _ = c.Write([]byte("POST / HTTP/1.1\r\nHost: x\r\nContent-Length: 1000\r\n\r\n"))
	start := time.Now()
	for time.Since(start) < 3*time.Second {
		if _, err := c.Write([]byte("a")); err != nil {
			break
		}
		_ = c.SetReadDeadline(time.Now().Add(100 * time.Millisecond))
		if _, err := c.Read(make([]byte, 1)); err != nil && !isTimeout(err) {
			break // server closed the connection
		}
	}
	if time.Since(start) >= 3*time.Second {
		t.Fatal("slow body was not cut by ReadTimeout")
	}
}

func isTimeout(err error) bool {
	ne, ok := err.(net.Error)
	return ok && ne.Timeout()
}

// The overlay WebSocket must keep working long after WriteTimeout and ReadTimeout.
func TestWebSocketOutlivesServerTimeouts(t *testing.T) {
	hub := overlayws.NewHub("tok", nopListener{}, nil)
	hub.PingInterval = 50 * time.Millisecond
	mux := http.NewServeMux()
	mux.Handle("GET /overlay/ws", hub)
	addr := serve(t, mux, httpTimeouts{ReadHeader: time.Second, Read: 200 * time.Millisecond,
		Write: 200 * time.Millisecond, Idle: time.Second})

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, "ws://"+addr+"/overlay/ws?token=tok", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.CloseNow()
	_ = wsjson.Write(ctx, conn, map[string]any{"type": "hello", "version": 1})
	deadline := time.Now().Add(800 * time.Millisecond)
	pings := 0
	for time.Now().Before(deadline) {
		var m map[string]any
		if err := wsjson.Read(ctx, conn, &m); err != nil {
			t.Fatalf("connection dropped after %d pings: %v", pings, err)
		}
		if m["type"] == "ping" {
			pings++
			_ = wsjson.Write(ctx, conn, map[string]any{"type": "pong", "version": 1})
		}
	}
	if pings < 8 {
		t.Fatalf("only %d pings", pings)
	}
}
