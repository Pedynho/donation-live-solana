package httpapi

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Pedynho/donation-live-solana/internal/adapters/memory"
	"github.com/Pedynho/donation-live-solana/internal/app"
	"github.com/Pedynho/donation-live-solana/internal/app/apptest"
	"github.com/Pedynho/donation-live-solana/internal/domain"
)

func newServer(t *testing.T) *httptest.Server {
	srv := httptest.NewServer(newAPI(t).Handler())
	t.Cleanup(srv.Close)
	return srv
}

// newAPI builds a Server on the memory store with real use cases.
func newAPI(t *testing.T) *Server {
	store := memory.New()
	clock := apptest.NewClock(time.Date(2027, 1, 1, 20, 0, 0, 0, time.UTC))
	st := app.DefaultSettings()
	st.WalletAddress = "Wallet"
	ids := &apptest.Seq{Prefix: "id"}
	filter := domain.NewModerationFilter(domain.DefaultBlockedWords)
	disp := app.NewDispatcher(store, apptest.NewSender(false), clock, st, nil)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go disp.Run(ctx)
	s := &Server{
		Charges: &app.ChargeService{Store: store, IDs: ids, Refs: &apptest.Seq{Prefix: "Ref"}, Clock: clock, Settings: st, Filter: filter},
		Admin:   &app.AdminService{Store: store, IDs: ids, Clock: clock, Settings: st, Filter: filter, Dispatcher: disp},
		Store:   store, Settings: st, AdminToken: "adm", Log: slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
	return s
}

func do(t *testing.T, method, url, token, body string) (int, map[string]any) {
	t.Helper()
	req, _ := http.NewRequest(method, url, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var m map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&m)
	return resp.StatusCode, m
}

func TestChargeRouteIsRateLimited(t *testing.T) {
	store := memory.New()
	clock := apptest.NewClock(time.Date(2027, 1, 1, 20, 0, 0, 0, time.UTC))
	st := app.DefaultSettings()
	st.WalletAddress = "Wallet"
	s := &Server{
		Charges: &app.ChargeService{Store: store, IDs: &apptest.Seq{Prefix: "id"}, Refs: &apptest.Seq{Prefix: "Ref"},
			Clock: clock, Settings: st, Filter: domain.NewModerationFilter(nil)},
		Store: store, Settings: st, Log: slog.New(slog.NewTextHandler(io.Discard, nil)),
		ChargeLimiter: &RateLimiter{PerMinute: 2},
	}
	srv := httptest.NewServer(s.Handler())
	t.Cleanup(srv.Close)
	body := `{"donorName":"Ana","asset":"SOL","amount":"1"}`
	for i := 0; i < 2; i++ {
		if code, m := do(t, "POST", srv.URL+"/api/charges", "", body); code != http.StatusCreated {
			t.Fatalf("request %d: %d %v", i, code, m)
		}
	}
	if code, m := do(t, "POST", srv.URL+"/api/charges", "", body); code != http.StatusTooManyRequests || m["code"] != "rate_limited" {
		t.Fatalf("want 429 rate_limited, got %d %v", code, m)
	}
	if code, _ := do(t, "GET", srv.URL+"/api/config", "", ""); code != http.StatusOK {
		t.Fatalf("other routes must not be limited: %d", code)
	}
}

func TestChargeEndpoints(t *testing.T) {
	srv := newServer(t)
	code, body := do(t, "POST", srv.URL+"/api/charges", "", `{"donorName":"Fulano","message":"Salve","asset":"SOL","amount":"0.5"}`)
	if code != 201 || body["status"] != "pending" || !strings.HasPrefix(body["solanaPayUrl"].(string), "solana:Wallet?amount=0.5&reference=Ref") {
		t.Fatalf("%d %v", code, body)
	}
	code, got := do(t, "GET", srv.URL+"/api/charges/"+body["id"].(string), "", "")
	if code != 200 || got["reference"] != body["reference"] {
		t.Fatalf("%d %v", code, got)
	}
	code, bad := do(t, "POST", srv.URL+"/api/charges", "", `{"donorName":"Fulano","asset":"USDC","amount":"1"}`)
	if code != 422 || bad["field"] != "amount" {
		t.Fatalf("%d %v", code, bad)
	}
	if code, _ := do(t, "GET", srv.URL+"/api/charges/nope", "", ""); code != 404 {
		t.Fatalf("want 404, got %d", code)
	}
}

func TestAdminEndpoints(t *testing.T) {
	srv := newServer(t)
	if code, _ := do(t, "POST", srv.URL+"/api/admin/alerts/test", "", ""); code != 401 {
		t.Fatalf("want 401, got %d", code)
	}
	code, a := do(t, "POST", srv.URL+"/api/admin/alerts/test", "adm", `{"donorName":"Maria","message":"oi","asset":"USDC","amount":"10"}`)
	if code != 202 || a["donorName"] != "Maria" || a["test"] != true {
		t.Fatalf("%d %v", code, a)
	}
	code, _ = do(t, "POST", srv.URL+"/api/admin/alerts/test", "adm", "")
	if code != 202 {
		t.Fatalf("empty body should use defaults, got %d", code)
	}
	if code, _ := do(t, "POST", srv.URL+"/api/admin/alerts/"+a["id"].(string)+"/skip", "adm", ""); code != 204 {
		t.Fatalf("skip: %d", code)
	}
	if code, _ := do(t, "POST", srv.URL+"/api/admin/alerts/"+a["id"].(string)+"/skip", "adm", ""); code != 409 {
		t.Fatalf("second skip: %d", code)
	}
}

// Finding 11: the test page (with the sandbox token filled in) was served in live mode too.
func TestOverlayTestPageOnlyInSandbox(t *testing.T) {
	for _, sandbox := range []bool{false, true} {
		s := &Server{Sandbox: sandbox, Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
		srv := httptest.NewServer(s.Handler())
		resp, err := http.Get(srv.URL + "/overlay/test/")
		srv.Close()
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		want := http.StatusNotFound
		if sandbox {
			want = http.StatusOK
		}
		if resp.StatusCode != want {
			t.Errorf("sandbox=%v: status %d, want %d", sandbox, resp.StatusCode, want)
		}
	}
}
