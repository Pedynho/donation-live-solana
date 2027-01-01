package httpapi

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func hit(h http.Handler, remote, xff string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodPost, "/api/charges", nil)
	r.RemoteAddr = remote
	if xff != "" {
		r.Header.Set("X-Forwarded-For", xff)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

// Finding 3 of docs/security-review-2027-01.md: POST /api/charges had no limit per client, so a
// script could fill the database with charges.
func TestRateLimiterPerClient(t *testing.T) {
	now := time.Date(2027, 1, 1, 20, 0, 0, 0, time.UTC)
	l := &RateLimiter{PerMinute: 2, Now: func() time.Time { return now }}
	h := l.Wrap(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusCreated) }))

	for i := 0; i < 2; i++ {
		if c := hit(h, "1.2.3.4:5000", "").Code; c != http.StatusCreated {
			t.Fatalf("request %d: %d", i, c)
		}
	}
	w := hit(h, "1.2.3.4:5001", "")
	if w.Code != http.StatusTooManyRequests || w.Header().Get("Retry-After") == "" {
		t.Fatalf("third request: %d retry-after=%q", w.Code, w.Header().Get("Retry-After"))
	}
	if c := hit(h, "5.6.7.8:5000", "").Code; c != http.StatusCreated {
		t.Fatalf("other client limited: %d", c)
	}
	now = now.Add(31 * time.Second) // one token back (2 per minute)
	if c := hit(h, "1.2.3.4:5000", "").Code; c != http.StatusCreated {
		t.Fatalf("token not refilled: %d", c)
	}
}

func TestRateLimiterIgnoresForwardedForUnlessTrusted(t *testing.T) {
	now := time.Date(2027, 1, 1, 20, 0, 0, 0, time.UTC)
	ok := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusCreated) })

	direct := (&RateLimiter{PerMinute: 1, Now: func() time.Time { return now }}).Wrap(ok)
	hit(direct, "1.2.3.4:1", "9.9.9.1")
	if c := hit(direct, "1.2.3.4:1", "9.9.9.2").Code; c != http.StatusTooManyRequests {
		t.Fatalf("a forged X-Forwarded-For must not reset the limit: %d", c)
	}

	// Behind Caddy every request comes from the proxy; the client is the last X-Forwarded-For hop.
	proxied := (&RateLimiter{PerMinute: 1, TrustProxy: true, Now: func() time.Time { return now }}).Wrap(ok)
	if c := hit(proxied, "172.18.0.5:1", "6.6.6.6, 9.9.9.1").Code; c != http.StatusCreated {
		t.Fatalf("first client: %d", c)
	}
	if c := hit(proxied, "172.18.0.5:1", "9.9.9.2").Code; c != http.StatusCreated {
		t.Fatalf("second client behind the proxy limited: %d", c)
	}
	if c := hit(proxied, "172.18.0.5:1", "1.1.1.1, 9.9.9.1").Code; c != http.StatusTooManyRequests {
		t.Fatalf("first client again (spoofed first hop): %d", c)
	}
}
