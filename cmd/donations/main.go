// Command donations runs the crypto donation service: HTTP API, overlay WebSocket,
// chain reconciler, voice worker and alert dispatcher.
package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/Pedynho/donation-live-solana/internal/adapters/audiostore"
	"github.com/Pedynho/donation-live-solana/internal/adapters/httpapi"
	"github.com/Pedynho/donation-live-solana/internal/adapters/memory"
	"github.com/Pedynho/donation-live-solana/internal/adapters/overlayws"
	"github.com/Pedynho/donation-live-solana/internal/adapters/postgres"
	"github.com/Pedynho/donation-live-solana/internal/adapters/solanarpc"
	"github.com/Pedynho/donation-live-solana/internal/adapters/system"
	"github.com/Pedynho/donation-live-solana/internal/adapters/tts/fake"
	"github.com/Pedynho/donation-live-solana/internal/adapters/tts/google"
	"github.com/Pedynho/donation-live-solana/internal/adapters/tts/piper"
	"github.com/Pedynho/donation-live-solana/internal/app"
	"github.com/Pedynho/donation-live-solana/internal/domain"
)

func main() {
	if err := run(); err != nil {
		slog.Error("fatal", "err", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := LoadConfig()
	level := slog.LevelInfo
	if cfg.LogLevel == "debug" {
		level = slog.LevelDebug
	}
	log := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: level}))
	slog.SetDefault(log)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	var store app.Store
	if cfg.Store == "memory" {
		store = memory.New()
	} else {
		pg, err := postgres.Open(ctx, cfg.DatabaseURL, 60*time.Second)
		if err != nil {
			return err
		}
		defer pg.Close()
		store = pg
	}

	var voices []app.SpeechSynthesizer
	for _, v := range cfg.Voices {
		switch v {
		case "google":
			voices = append(voices, google.New(cfg.GoogleAPIKey, cfg.GoogleVoice))
		case "piper":
			voices = append(voices, piper.New(cfg.PiperURL))
		case "fake":
			voices = append(voices, &fake.Voice{})
		case "fake-fail":
			voices = append(voices, &fake.Voice{VoiceName: "fake-fail", Fail: true})
		}
	}

	st := cfg.Settings
	clock, ids := system.Clock{}, system.IDs{}
	filter := domain.NewModerationFilter(cfg.BlockedWords)
	chain := solanarpc.New(cfg.RPCURL)
	audio := &audiostore.Disk{Dir: cfg.AudioDir, PublicURL: cfg.PublicBaseURL + "/audio"}

	dispatcher := app.NewDispatcher(store, nil, clock, st, log.With("component", "dispatcher"))
	hub := overlayws.NewHub(cfg.OverlayToken, dispatcher, log.With("component", "overlay"))
	dispatcher.Sender = hub

	preparer := &app.AlertPreparer{Store: store, Voices: voices, Audio: audio, Filter: filter, Clock: clock,
		OnReady: dispatcher.Wake, Wake: app.NewSignal(), Log: log.With("component", "preparer")}
	handler := &app.TransactionHandler{Store: store, Chain: chain, IDs: ids, Clock: clock, Settings: st,
		Filter: filter, OnAlertQueued: preparer.Wake.Notify, Log: log.With("component", "transactions")}
	ingestor := &app.Ingestor{Handler: handler, Chain: chain, Store: store, Settings: st, Log: log.With("component", "ingestor")}

	api := &httpapi.Server{
		Charges: &app.ChargeService{Store: store, IDs: ids, Refs: system.References{}, Clock: clock, Settings: st, Filter: filter,
			Chain: chain, OnSeen: func(sig string) { go ingestor.Enqueue(sig) }, Log: log.With("component", "charges")},
		Admin: &app.AdminService{Store: store, IDs: ids, Clock: clock, Settings: st, Filter: filter,
			Dispatcher: dispatcher, OnAlertQueued: preparer.Wake.Notify},
		Store: store, Settings: st, AdminToken: cfg.AdminToken, Sandbox: cfg.Sandbox,
		Audio: audio.Handler(), Overlay: hub, Log: log.With("component", "http"),
		ChargeLimiter: &httpapi.RateLimiter{PerMinute: cfg.ChargeRateLimit, TrustProxy: cfg.TrustProxy},
		CORS:          httpapi.NewCORS(cfg.CORSAllowedOrigins),
		Streamer:      httpapi.StreamerProfile{Name: cfg.StreamerName, AvatarURL: cfg.StreamerAvatarURL},
	}
	janitor := &app.Janitor{Store: store, Clock: clock, ChargeRetention: st.ChargeRetention,
		Audio: audio, AudioRetention: st.AudioRetention, Log: log.With("component", "janitor")}
	srv := newHTTPServer(cfg.HTTPAddr, api.Handler(), defaultHTTPTimeouts)

	go dispatcher.Run(ctx)
	go preparer.Run(ctx, 5*time.Second)
	go ingestor.RunWorkers(ctx, 4)
	go ingestor.RunReconciler(ctx, cfg.ReconcileInterval)
	go janitor.Run(ctx, time.Hour)
	go func() {
		<-ctx.Done()
		shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdown)
	}()

	voiceNames := make([]string, len(voices))
	for i, v := range voices {
		voiceNames[i] = v.Name()
	}
	log.Info("donations service started", "addr", cfg.HTTPAddr, "sandbox", cfg.Sandbox, "store", cfg.Store,
		"rpc", chain.Endpoint(), "wallet", st.WalletAddress, "voices", voiceNames, "reconcile", cfg.ReconcileInterval.String(),
		"cors_origins", cfg.CORSAllowedOrigins)
	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
