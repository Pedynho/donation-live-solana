package main

import (
	"strings"
	"testing"
)

const (
	testWallet = "58fVG8zge3mzniKVgs6KZosPiAJ9UvdxDFsAxGZebJqQ"
	testUSDC   = "FAurh7ALvzqAtAQqQZkFGtYUvB668MdFQvxSHK9CUzTA"
	strongA    = "4f1c9a7e2b6d8f0a3c5e7b9d1f2a4c6e8b0d2f4a6c8e0b1d3f5a7c9e1b3d5f7a"
	strongB    = "9e8d7c6b5a4f3e2d1c0b9a8f7e6d5c4b3a2f1e0d9c8b7a6f5e4d3c2b1a0f9e8d"
)

// liveEnv sets a valid live-mode configuration; each test changes one thing.
func liveEnv(t *testing.T) {
	t.Helper()
	for k, v := range map[string]string{
		"SANDBOX":            "false",
		"PUBLIC_BASE_URL":    "https://doacoes.example.com",
		"STORE":              "postgres",
		"DATABASE_URL":       "postgres://donations:" + strongA[:24] + "@db:5432/donations?sslmode=disable",
		"SOLANA_RPC_URL":     "https://mainnet.helius-rpc.com/?api-key=x",
		"WALLET_ADDRESS":     testWallet,
		"USDC_TOKEN_ACCOUNT": testUSDC,
		"TTS_VOICES":         "fake",
		"OVERLAY_TOKEN":      strongA,
		"ADMIN_TOKEN":        strongB,
	} {
		t.Setenv(k, v)
	}
}

func TestLiveConfigIsValid(t *testing.T) {
	liveEnv(t)
	if _, err := LoadConfig(); err != nil {
		t.Fatalf("valid live config rejected: %v", err)
	}
}

// Finding 2: outside the sandbox the public address must be HTTPS, so the overlay uses wss:// and
// the admin and overlay tokens never travel in clear text.
func TestLiveConfigRequiresHTTPS(t *testing.T) {
	liveEnv(t)
	t.Setenv("PUBLIC_BASE_URL", "http://doacoes.example.com")
	_, err := LoadConfig()
	if err == nil || !strings.Contains(err.Error(), "PUBLIC_BASE_URL") {
		t.Fatalf("want PUBLIC_BASE_URL error, got %v", err)
	}
}

func TestSandboxAllowsHTTP(t *testing.T) {
	liveEnv(t)
	t.Setenv("SANDBOX", "true")
	t.Setenv("PUBLIC_BASE_URL", "http://localhost:8080")
	if _, err := LoadConfig(); err != nil {
		t.Fatalf("sandbox must accept http: %v", err)
	}
}
