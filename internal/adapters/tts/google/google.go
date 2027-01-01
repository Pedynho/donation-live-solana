// Package google is the Google Cloud Text-to-Speech adapter (Chirp 3: HD voices, pt-BR),
// called over REST with an API key. It asks for LINEAR16, which Google returns with a WAV header.
package google

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/Pedynho/donation-live-solana/internal/app"
	"github.com/Pedynho/donation-live-solana/internal/platform/wav"
)

// DefaultVoice is a pt-BR Chirp 3: HD voice. Change GOOGLE_TTS_VOICE to pick another.
const DefaultVoice = "pt-BR-Chirp3-HD-Charon"

// Voice calls texttospeech.googleapis.com.
type Voice struct {
	APIKey    string
	VoiceName string
	BaseURL   string // default https://texttospeech.googleapis.com
	HTTP      *http.Client
}

var _ app.SpeechSynthesizer = (*Voice)(nil)

// New builds the adapter.
func New(apiKey, voice string) *Voice {
	if voice == "" {
		voice = DefaultVoice
	}
	return &Voice{APIKey: apiKey, VoiceName: voice, BaseURL: "https://texttospeech.googleapis.com",
		HTTP: &http.Client{Timeout: 20 * time.Second}}
}

func (v *Voice) Name() string { return "google:" + v.VoiceName }

// Synthesize calls v1/text:synthesize.
func (v *Voice) Synthesize(ctx context.Context, text string) (app.Speech, error) {
	if v.APIKey == "" {
		return app.Speech{}, fmt.Errorf("google tts: GOOGLE_TTS_API_KEY not set")
	}
	body, _ := json.Marshal(map[string]any{
		"input":       map[string]string{"text": text},
		"voice":       map[string]string{"languageCode": "pt-BR", "name": v.VoiceName},
		"audioConfig": map[string]any{"audioEncoding": "LINEAR16", "sampleRateHertz": 24000},
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, v.BaseURL+"/v1/text:synthesize", bytes.NewReader(body))
	if err != nil {
		return app.Speech{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Goog-Api-Key", v.APIKey)
	resp, err := v.HTTP.Do(req)
	if err != nil {
		return app.Speech{}, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if resp.StatusCode != http.StatusOK {
		return app.Speech{}, fmt.Errorf("google tts: http %d: %.200s", resp.StatusCode, raw)
	}
	var out struct {
		AudioContent string `json:"audioContent"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return app.Speech{}, fmt.Errorf("google tts: %w", err)
	}
	data, err := base64.StdEncoding.DecodeString(out.AudioContent)
	if err != nil {
		return app.Speech{}, fmt.Errorf("google tts: %w", err)
	}
	d, err := wav.DurationMs(data)
	if err != nil {
		return app.Speech{}, fmt.Errorf("google tts: %w", err)
	}
	return app.Speech{Data: data, Mime: "audio/wav", DurationMs: d}, nil
}
