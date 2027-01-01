package main

import (
	"net/http"
	"time"
)

// httpTimeouts bound how long a client may take (finding 3 of docs/security-review-2027-01.md).
// They do not cut the overlay WebSocket: the deadlines are cleared when the connection is upgraded.
type httpTimeouts struct {
	ReadHeader, Read, Write, Idle time.Duration
}

var defaultHTTPTimeouts = httpTimeouts{
	ReadHeader: 10 * time.Second, Read: 15 * time.Second, Write: 30 * time.Second, Idle: 60 * time.Second,
}

func newHTTPServer(addr string, h http.Handler, t httpTimeouts) *http.Server {
	return &http.Server{Addr: addr, Handler: h, ReadHeaderTimeout: t.ReadHeader, ReadTimeout: t.Read,
		WriteTimeout: t.Write, IdleTimeout: t.Idle, MaxHeaderBytes: 64 << 10}
}
