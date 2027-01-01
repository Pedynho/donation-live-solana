package mockchain

import (
	"context"
	"errors"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Pedynho/donation-live-solana/internal/adapters/solanarpc"
	"github.com/Pedynho/donation-live-solana/internal/app"
	"github.com/Pedynho/donation-live-solana/internal/platform/base58"
)

// The mock must speak the same JSON the real adapter parses.
func TestMockSpeaksWhatTheAdapterReads(t *testing.T) {
	wallet, usdcAcct, ref := randomKey(), randomKey(), randomKey()
	const mint = "EPjFWdd5AufqSSqeM2qN1xzybapC8G4wEGGkZwyTDt1v"
	chain := New(Config{Wallet: wallet, USDCMint: mint, USDCTokenAccount: usdcAcct, FinalityDelay: time.Hour})
	now := time.Now()
	chain.now = func() time.Time { return now }
	srv := httptest.NewServer(chain)
	defer srv.Close()
	rpc := solanarpc.New(srv.URL)
	ctx := context.Background()

	sol, err := chain.Transfer(TransferRequest{Asset: "SOL", Amount: "0.5", Reference: ref})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rpc.FinalizedTransaction(ctx, sol.Signature); !errors.Is(err, app.ErrNotFinalized) {
		t.Fatalf("before finality: %v", err)
	}
	if sigs, _ := rpc.RecentSignatures(ctx, wallet, "", "", 10); len(sigs) != 0 {
		t.Fatal("unfinalized signature listed")
	}
	now = now.Add(2 * time.Hour)
	tx, err := rpc.FinalizedTransaction(ctx, sol.Signature)
	if err != nil {
		t.Fatal(err)
	}
	if tx.SOLDeltas[wallet] != 500_000_000 || !contains(tx.AccountKeys, ref) {
		t.Fatalf("sol tx %+v", tx)
	}

	usdc, _ := chain.Transfer(TransferRequest{Asset: "USDC", Amount: "7.5"})
	now = now.Add(2 * time.Hour)
	tx, err = rpc.FinalizedTransaction(ctx, usdc.Signature)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, d := range tx.TokenDeltas {
		if d.Owner == wallet && d.Account == usdcAcct && d.Delta == 7_500_000 && d.Mint == mint {
			found = true
		}
	}
	if !found {
		t.Fatalf("usdc deltas %+v", tx.TokenDeltas)
	}

	// Like on mainnet, a USDC transfer cites the token account, not the wallet.
	if s, _ := rpc.RecentSignatures(ctx, wallet, "", "", 10); len(s) != 1 || s[0].Signature != sol.Signature {
		t.Fatalf("wallet listing: %+v", s)
	}
	if s, _ := rpc.RecentSignatures(ctx, usdcAcct, "", "", 10); len(s) != 1 || s[0].Signature != usdc.Signature {
		t.Fatalf("token account listing: %+v", s)
	}
	sol2, _ := chain.Transfer(TransferRequest{Asset: "SOL", Amount: "1"})
	now = now.Add(2 * time.Hour)
	all, _ := rpc.RecentSignatures(ctx, wallet, "", "", 10)
	if len(all) != 2 || all[0].Signature != sol2.Signature {
		t.Fatalf("newest first expected: %+v", all)
	}
	newer, _ := rpc.RecentSignatures(ctx, wallet, "", sol.Signature, 10)
	if len(newer) != 1 || newer[0].Signature != sol2.Signature {
		t.Fatalf("until not honored: %+v", newer)
	}
	if b, _ := base58.Decode(sol.Signature); len(b) != 64 {
		t.Fatal("signature should be 64 bytes")
	}
}

func contains(s []string, v string) bool {
	for _, x := range s {
		if x == v {
			return true
		}
	}
	return false
}
