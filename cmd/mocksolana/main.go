// Command mocksolana is the sandbox's fake Solana RPC node. See internal/sandbox/mockchain.
package main

import (
	"log/slog"
	"net/http"
	"os"
	"time"

	"github.com/Pedynho/donation-live-solana/internal/sandbox/mockchain"
)

func main() {
	delay, err := time.ParseDuration(getenv("FINALITY_DELAY", "3s"))
	if err != nil {
		slog.Error("FINALITY_DELAY", "err", err)
		os.Exit(1)
	}
	cfg := mockchain.Config{
		Wallet:           os.Getenv("WALLET_ADDRESS"),
		USDCMint:         getenv("USDC_MINT", "EPjFWdd5AufqSSqeM2qN1xzybapC8G4wEGGkZwyTDt1v"),
		USDCTokenAccount: os.Getenv("USDC_TOKEN_ACCOUNT"),
		FinalityDelay:    delay,
	}
	if cfg.Wallet == "" || cfg.USDCTokenAccount == "" {
		slog.Error("WALLET_ADDRESS and USDC_TOKEN_ACCOUNT are required")
		os.Exit(1)
	}
	addr := getenv("HTTP_ADDR", ":8899")
	slog.Info("mock solana rpc listening", "addr", addr, "wallet", cfg.Wallet, "finality_delay", delay.String())
	srv := &http.Server{Addr: addr, Handler: mockchain.New(cfg), ReadHeaderTimeout: 10 * time.Second}
	if err := srv.ListenAndServe(); err != nil {
		slog.Error("server", "err", err)
		os.Exit(1)
	}
}

func getenv(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}
