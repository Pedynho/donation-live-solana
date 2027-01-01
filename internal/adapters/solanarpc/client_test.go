package solanarpc

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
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
	got, err := c.RecentSignatures(context.Background(), "addr", "s0", 100)
	if err != nil {
		t.Fatal(err)
	}
	if opts["until"] != "s0" || opts["commitment"] != "finalized" {
		t.Fatalf("opts %v", opts)
	}
	if len(got) != 2 || got[0].Failed || !got[1].Failed {
		t.Fatalf("got %+v", got)
	}
}
