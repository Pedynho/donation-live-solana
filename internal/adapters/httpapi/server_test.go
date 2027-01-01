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
	srv := httptest.NewServer(s.Handler())
	t.Cleanup(srv.Close)
	return srv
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
	resp, _ := http.Get(srv.URL + "/overlay/test/")
	if resp.StatusCode != 200 {
		t.Fatalf("test page %d", resp.StatusCode)
	}
}
