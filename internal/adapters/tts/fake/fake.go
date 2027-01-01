// Package fake is the sandbox voice: a WAV of beeps whose length follows the text.
// It needs no account and no network.
package fake

import (
	"context"
	"errors"
	"unicode/utf8"

	"github.com/Pedynho/donation-live-solana/internal/app"
	"github.com/Pedynho/donation-live-solana/internal/platform/wav"
)

// Voice generates beeps. Set Fail to exercise the fallback path.
type Voice struct {
	VoiceName string
	Fail      bool
}

var _ app.SpeechSynthesizer = (*Voice)(nil)

func (v *Voice) Name() string {
	if v.VoiceName == "" {
		return "fake"
	}
	return v.VoiceName
}

// Synthesize makes about 60 ms of audio per character, between 1.5 s and 12 s.
func (v *Voice) Synthesize(_ context.Context, text string) (app.Speech, error) {
	if v.Fail {
		return app.Speech{}, errors.New("fake voice configured to fail")
	}
	ms := utf8.RuneCountInString(text) * 60
	ms = max(1500, min(ms, 12000))
	data := wav.Tone(ms, 16000)
	d, err := wav.DurationMs(data)
	if err != nil {
		return app.Speech{}, err
	}
	return app.Speech{Data: data, Mime: "audio/wav", DurationMs: d}, nil
}
