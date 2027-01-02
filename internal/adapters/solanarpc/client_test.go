package solanarpc

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/Pedynho/donation-live-solana/internal/app"
)

func server(t *testing.T, handle func(method string, params []json.RawMessage) string) *Client {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		var req struct {
			Method string            `json:"method"`
			Params []json.RawMessage `json:"params"`
		}
		_ = json.Unmarshal(b, &req)
		_, _ = io.WriteString(w, handle(req.Method, req.Params))
	}))
	t.Cleanup(srv.Close)
	return New(srv.URL)
}

func TestParsesUSDCTransfer(t *testing.T) {
	fixture, err := os.ReadFile("testdata/usdc_transfer.json")
	if err != nil {
		t.Fatal(err)
	}
	var gotOpts map[string]any
	c := server(t, func(m string, p []json.RawMessage) string {
		_ = json.Unmarshal(p[1], &gotOpts)
		return string(fixture)
	})
	tx, err := c.FinalizedTransaction(context.Background(), "SigUSDC")
	if err != nil {
		t.Fatal(err)
	}
	if gotOpts["commitment"] != "finalized" || gotOpts["encoding"] != "jsonParsed" {
		t.Fatalf("wrong options %v", gotOpts)
	}
	if tx.Failed || tx.Slot != 301234567 || tx.BlockTime == nil || len(tx.AccountKeys) != 5 {
		t.Fatalf("bad tx %+v", tx)
	}
	if len(tx.Signers) != 1 || tx.Signers[0] != "Payer11111111111111111111111111111111111111" {
		t.Fatalf("signers %v", tx.Signers)
	}
	if tx.AccountKeys[3] != "Ref1111111111111111111111111111111111111111" {
		t.Fatal("reference key missing")
	}
	if tx.SOLDeltas["Payer11111111111111111111111111111111111111"] != -5000 {
		t.Fatalf("sol deltas %v", tx.SOLDeltas)
	}
	var wallet *app.TokenDelta
	for i := range tx.TokenDeltas {
		if tx.TokenDeltas[i].Owner == "WaLLet1111111111111111111111111111111111111" {
			wallet = &tx.TokenDeltas[i]
		}
	}
	if wallet == nil || wallet.Delta != 10_000_000 || wallet.Account != "WaLLetUSDC111111111111111111111111111111111" {
		t.Fatalf("token deltas %+v", tx.TokenDeltas)
	}
}

func TestNullResultMeansNotFinalized(t *testing.T) {
	c := server(t, func(string, []json.RawMessage) string { return `{"jsonrpc":"2.0","id":1,"result":null}` })
	if _, err := c.FinalizedTransaction(context.Background(), "x"); !errors.Is(err, app.ErrNotFinalized) {
		t.Fatalf("want ErrNotFinalized, got %v", err)
	}
}

func TestFailedTransactionAndRPCError(t *testing.T) {
	c := server(t, func(string, []json.RawMessage) string {
		return `{"jsonrpc":"2.0","id":1,"result":{"slot":1,"blockTime":null,"meta":{"err":{"InstructionError":[0,"Custom"]},"preBalances":[1],"postBalances":[1]},"transaction":{"message":{"accountKeys":["A"]}}}}`
	})
	tx, err := c.FinalizedTransaction(context.Background(), "x")
	if err != nil || !tx.Failed {
		t.Fatalf("want failed tx, got %+v %v", tx, err)
	}
	bad := server(t, func(string, []json.RawMessage) string {
		return `{"jsonrpc":"2.0","id":1,"error":{"code":-32602,"message":"invalid"}}`
	})
	if _, err := bad.FinalizedTransaction(context.Background(), "x"); err == nil {
		t.Fatal("want rpc error")
	}
}

func TestRecentSignatures(t *testing.T) {
	var opts map[string]any
	c := server(t, func(m string, p []json.RawMessage) string {
		_ = json.Unmarshal(p[1], &opts)
		return `{"jsonrpc":"2.0","id":1,"result":[{"signature":"s2","slot":2,"err":null},{"signature":"s1","slot":1,"err":{"x":1}}]}`
	})
	got, err := c.RecentSignatures(context.Background(), "addr", "s9", "s0", 100)
	if err != nil {
		t.Fatal(err)
	}
	if opts["until"] != "s0" || opts["before"] != "s9" || opts["commitment"] != "finalized" {
		t.Fatalf("opts %v", opts)
	}
	if len(got) != 2 || got[0].Failed || !got[1].Failed {
		t.Fatalf("got %+v", got)
	}
}

func TestConfirmedSignaturesUsesConfirmedCommitment(t *testing.T) {
	var opts map[string]any
	var addr string
	c := server(t, func(m string, p []json.RawMessage) string {
		_ = json.Unmarshal(p[0], &addr)
		_ = json.Unmarshal(p[1], &opts)
		return `{"jsonrpc":"2.0","id":1,"result":[{"signature":"s2","slot":2,"err":null,"confirmationStatus":"confirmed"},{"signature":"s1","slot":1,"err":{"x":1}}]}`
	})
	got, err := c.ConfirmedSignatures(context.Background(), "Ref1", 5)
	if err != nil {
		t.Fatal(err)
	}
	if addr != "Ref1" || opts["commitment"] != "confirmed" || opts["limit"] != float64(5) {
		t.Fatalf("addr %q opts %v", addr, opts)
	}
	if len(got) != 2 || got[0].Signature != "s2" || got[0].Failed || !got[1].Failed {
		t.Fatalf("got %+v", got)
	}
}

// Finding 1 of docs/security-review-2027-01.md: the Helius key lives in the URL query and must
// never reach an error message or a log line.
func TestNetworkErrorDoesNotLeakAPIKey(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	url := srv.URL + "/?api-key=SECRET-KEY-123"
	srv.Close() // connection refused from now on
	c := New(url)
	_, err := c.FinalizedTransaction(context.Background(), "sig")
	if err == nil {
		t.Fatal("expected a network error")
	}
	if strings.Contains(err.Error(), "SECRET-KEY-123") || strings.Contains(err.Error(), "api-key") {
		t.Fatalf("error leaks the key: %v", err)
	}
	if !strings.Contains(err.Error(), "getTransaction") {
		t.Fatalf("error should name the method: %v", err)
	}
}

func TestEndpointHidesQuery(t *testing.T) {
	for in, want := range map[string]string{
		"https://mainnet.helius-rpc.com/?api-key=SECRET": "https://mainnet.helius-rpc.com",
		"http://mocksolana:8899":                         "http://mocksolana:8899",
		"https://user:pass@rpc.example.com/path?k=v":     "https://rpc.example.com",
		"::not a url": "(invalid url)",
	} {
		if got := New(in).Endpoint(); got != want {
			t.Errorf("Endpoint(%q) = %q, want %q", in, got, want)
		}
	}
}
