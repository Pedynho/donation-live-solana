package main

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/Pedynho/donation-live-solana/internal/app"
	"github.com/Pedynho/donation-live-solana/internal/domain"
	"github.com/Pedynho/donation-live-solana/internal/platform/base58"
)

// Config comes from environment variables (see .env.example).
type Config struct {
	Sandbox           bool
	HTTPAddr          string
	PublicBaseURL     string
	Store             string
	DatabaseURL       string
	RPCURL            string
	ReconcileInterval time.Duration
	Voices            []string
	GoogleAPIKey      string
	GoogleVoice       string
	PiperURL          string
	AudioDir          string
	OverlayToken      string
	AdminToken        string
	BlockedWords      []string
	LogLevel          string
	ChargeRateLimit   int  // POST /api/charges per minute per client; 0 turns the limit off
	TrustProxy        bool // read the client IP from X-Forwarded-For (only behind Caddy)
	Settings          app.Settings
}

func env(key, def string) string {
	if v, ok := os.LookupEnv(key); ok && strings.TrimSpace(v) != "" {
		return strings.TrimSpace(v)
	}
	return def
}

func envDuration(key string, def time.Duration, errs *[]error) time.Duration {
	v := env(key, "")
	if v == "" {
		return def
	}
	d, err := time.ParseDuration(v)
	if err != nil {
		*errs = append(*errs, fmt.Errorf("%s: %w", key, err))
	}
	return d
}

func list(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// LoadConfig reads and validates the configuration.
func LoadConfig() (Config, error) {
	var errs []error
	sandbox, _ := strconv.ParseBool(env("SANDBOX", "false"))
	st := app.DefaultSettings()
	c := Config{
		Sandbox:       sandbox,
		HTTPAddr:      env("HTTP_ADDR", ":8080"),
		PublicBaseURL: strings.TrimRight(env("PUBLIC_BASE_URL", "http://localhost:8080"), "/"),
		Store:         env("STORE", "postgres"),
		DatabaseURL:   env("DATABASE_URL", ""),
		RPCURL:        env("SOLANA_RPC_URL", ""),
		Voices:        list(env("TTS_VOICES", "google,piper")),
		GoogleAPIKey:  env("GOOGLE_TTS_API_KEY", ""),
		GoogleVoice:   env("GOOGLE_TTS_VOICE", ""),
		PiperURL:      env("PIPER_URL", ""),
		AudioDir:      env("AUDIO_DIR", "./data/audio"),
		OverlayToken:  env("OVERLAY_TOKEN", ""),
		AdminToken:    env("ADMIN_TOKEN", ""),
		LogLevel:      env("LOG_LEVEL", "info"),
	}
	c.BlockedWords = domain.DefaultBlockedWords
	if w := env("BLOCKED_WORDS", ""); w != "" {
		c.BlockedWords = list(w)
	}
	if sandbox {
		if c.OverlayToken == "" {
			c.OverlayToken = "sandbox-overlay"
		}
		if c.AdminToken == "" {
			c.AdminToken = "sandbox-admin"
		}
	}
	c.ReconcileInterval = envDuration("RECONCILE_INTERVAL", 30*time.Second, &errs)
	c.TrustProxy, _ = strconv.ParseBool(env("TRUST_PROXY", "false"))
	c.ChargeRateLimit = 10
	if v := env("CHARGE_RATE_LIMIT", ""); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 {
			errs = append(errs, errors.New("CHARGE_RATE_LIMIT must be a number of charges per minute (0 turns it off)"))
		}
		c.ChargeRateLimit = n
	}
	st.ChargeRetention = envDuration("CHARGE_RETENTION", st.ChargeRetention, &errs)
	st.AudioRetention = envDuration("AUDIO_RETENTION", st.AudioRetention, &errs)

	st.StreamerID = env("STREAMER_ID", st.StreamerID)
	st.LiveLabel = env("LIVE_LABEL", st.LiveLabel)
	st.WalletAddress = env("WALLET_ADDRESS", "")
	st.USDCMint = env("USDC_MINT", st.USDCMint)
	st.USDCTokenAccount = env("USDC_TOKEN_ACCOUNT", "")
	st.ChargeTTL = envDuration("CHARGE_TTL", st.ChargeTTL, &errs)
	st.FinalityTimeout = envDuration("FINALITY_TIMEOUT", st.FinalityTimeout, &errs)
	st.FinalityRetry = envDuration("FINALITY_RETRY", st.FinalityRetry, &errs)
	st.Grace = envDuration("ALERT_GRACE", st.Grace, &errs)
	if v := env("ALERT_MIN_CARD_MS", ""); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil {
			errs = append(errs, fmt.Errorf("ALERT_MIN_CARD_MS: %w", err))
		}
		st.MinCardMs = n
	}
	for key, asset := range map[string]domain.Asset{"MIN_SOL": domain.SOL, "MIN_USDC": domain.USDC} {
		if v := env(key, ""); v != "" {
			a, err := domain.ParseAmount(asset, v)
			if err != nil {
				errs = append(errs, fmt.Errorf("%s: %w", key, err))
			}
			st.Minimums[asset] = a.Units
		}
	}
	c.Settings = st

	if !base58.IsPublicKey(st.WalletAddress) {
		errs = append(errs, errors.New("WALLET_ADDRESS must be a Solana public key"))
	}
	if st.USDCTokenAccount != "" && !base58.IsPublicKey(st.USDCTokenAccount) {
		errs = append(errs, errors.New("USDC_TOKEN_ACCOUNT must be a Solana public key"))
	}
	if st.USDCTokenAccount == "" {
		errs = append(errs, errors.New("USDC_TOKEN_ACCOUNT is required: USDC transfers cite the token account, not the wallet"))
	}
	if !sandbox {
		if u, err := url.Parse(c.PublicBaseURL); err != nil || u.Scheme != "https" || u.Host == "" {
			errs = append(errs, errors.New("PUBLIC_BASE_URL must be an https:// address outside the sandbox (the overlay then uses wss://)"))
		}
	}
	if c.RPCURL == "" {
		errs = append(errs, errors.New("SOLANA_RPC_URL is required"))
	}
	if c.OverlayToken == "" || c.AdminToken == "" {
		errs = append(errs, errors.New("OVERLAY_TOKEN and ADMIN_TOKEN are required outside the sandbox"))
	}
	if !sandbox {
		errs = append(errs, checkSecrets(c)...)
	}
	switch c.Store {
	case "postgres":
		if c.DatabaseURL == "" {
			errs = append(errs, errors.New("DATABASE_URL is required with STORE=postgres"))
		}
	case "memory":
	default:
		errs = append(errs, fmt.Errorf("STORE must be postgres or memory, got %q", c.Store))
	}
	if len(c.Voices) == 0 {
		errs = append(errs, errors.New("TTS_VOICES is empty"))
	}
	for _, v := range c.Voices {
		switch v {
		case "google", "piper", "fake", "fake-fail":
		default:
			errs = append(errs, fmt.Errorf("TTS_VOICES: unknown voice %q (google, piper, fake, fake-fail)", v))
		}
	}
	return c, errors.Join(errs...)
}

// MinTokenLength is the shortest OVERLAY_TOKEN or ADMIN_TOKEN accepted outside the sandbox
// (openssl rand -hex 32 gives 64 characters).
const MinTokenLength = 32

// MinDBPasswordLength is the shortest database password accepted outside the sandbox.
const MinDBPasswordLength = 16

// weakSecret reports why a secret is not acceptable, or "" if it is. It never returns the value.
func weakSecret(v string, min int) string {
	low := strings.ToLower(v)
	switch {
	case strings.Contains(low, "change-me") || strings.Contains(low, "changeme"):
		return "still has the example value from .env.example"
	case strings.Contains(low, "sandbox"):
		return "is a sandbox value"
	case len(v) < min:
		return fmt.Sprintf("must have at least %d characters", min)
	}
	return ""
}

// checkSecrets rejects example, sandbox and short tokens and database passwords (finding 7 of
// docs/security-review-2027-01.md). Generate with: openssl rand -hex 32
func checkSecrets(c Config) []error {
	var errs []error
	for name, v := range map[string]string{"OVERLAY_TOKEN": c.OverlayToken, "ADMIN_TOKEN": c.AdminToken} {
		if v == "" {
			continue
		}
		if why := weakSecret(v, MinTokenLength); why != "" {
			errs = append(errs, fmt.Errorf("%s %s (generate one with: openssl rand -hex 32)", name, why))
		}
	}
	if c.OverlayToken != "" && c.OverlayToken == c.AdminToken {
		errs = append(errs, errors.New("OVERLAY_TOKEN and ADMIN_TOKEN must be different"))
	}
	if c.Store == "postgres" && c.DatabaseURL != "" {
		u, err := url.Parse(c.DatabaseURL)
		if err != nil {
			errs = append(errs, errors.New("DATABASE_URL is not a valid URL"))
		} else {
			pw, _ := u.User.Password()
			if pw == u.User.Username() {
				errs = append(errs, errors.New("database password (POSTGRES_PASSWORD) must not be the user name or empty"))
			} else if why := weakSecret(pw, MinDBPasswordLength); why != "" {
				errs = append(errs, fmt.Errorf("database password (POSTGRES_PASSWORD) %s", why))
			}
		}
	}
	return errs
}
