// Package piper calls a Piper HTTP server (piper1-gpl `python3 -m piper.http_server`), which takes
// {"text": "..."} and returns a WAV. Running it as a separate process keeps the GPL code out of the Go binary.
package piper

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/Pedynho/donation-live-solana/internal/app"
	"github.com/Pedynho/donation-live-solana/internal/platform/wav"
)

// Voice calls Piper over HTTP.
type Voice struct {
	URL  string
	HTTP *http.Client
}

var _ app.SpeechSynthesizer = (*Voice)(nil)

// New builds the adapter.
func New(url string) *Voice { return &Voice{URL: url, HTTP: &http.Client{Timeout: 30 * time.Second}} }

func (v *Voice) Name() string { return "piper" }

// Synthesize posts the text and reads the WAV back.
func (v *Voice) Synthesize(ctx context.Context, text string) (app.Speech, error) {
	if v.URL == "" {
		return app.Speech{}, fmt.Errorf("piper: PIPER_URL not set")
	}
	body, _ := json.Marshal(map[string]string{"text": text})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, v.URL, bytes.NewReader(body))
	if err != nil {
		return app.Speech{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := v.HTTP.Do(req)
	if err != nil {
		return app.Speech{}, err
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if resp.StatusCode != http.StatusOK {
		return app.Speech{}, fmt.Errorf("piper: http %d", resp.StatusCode)
	}
	d, err := wav.DurationMs(data)
	if err != nil {
		return app.Speech{}, fmt.Errorf("piper: %w", err)
	}
	return app.Speech{Data: data, Mime: "audio/wav", DurationMs: d}, nil
}
