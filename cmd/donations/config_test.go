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

// Finding 7: the example values from .env.example and short tokens must not start the service.
func TestLiveConfigRejectsWeakSecrets(t *testing.T) {
	cases := map[string][2]string{
		"example overlay token": {"OVERLAY_TOKEN", "change-me-long-random"},
		"example admin token":   {"ADMIN_TOKEN", "change-me-long-random-change-me-long-random"},
		"short admin token":     {"ADMIN_TOKEN", "abc123"},
		"sandbox token":         {"OVERLAY_TOKEN", "sandbox-overlay-sandbox-overlay-sandbox"},
		"same token twice":      {"ADMIN_TOKEN", strongA},
		"default db password":   {"DATABASE_URL", "postgres://donations:donations@db:5432/donations"},
		"example db password":   {"DATABASE_URL", "postgres://donations:change-me@db:5432/donations"},
		"short db password":     {"DATABASE_URL", "postgres://donations:abc@db:5432/donations"},
	}
	for name, kv := range cases {
		t.Run(name, func(t *testing.T) {
			liveEnv(t)
			t.Setenv(kv[0], kv[1])
			_, err := LoadConfig()
			if err == nil {
				t.Fatalf("%s=%q accepted", kv[0], kv[1])
			}
			if strings.Contains(err.Error(), kv[1]) {
				t.Fatalf("error must not echo the secret: %v", err)
			}
		})
	}
}

func TestSandboxKeepsFixedTokens(t *testing.T) {
	liveEnv(t)
	t.Setenv("SANDBOX", "true")
	t.Setenv("OVERLAY_TOKEN", "sandbox-overlay")
	t.Setenv("ADMIN_TOKEN", "sandbox-admin")
	t.Setenv("DATABASE_URL", "postgres://donations:donations@db:5432/donations")
	if _, err := LoadConfig(); err != nil {
		t.Fatalf("sandbox rejected: %v", err)
	}
}
