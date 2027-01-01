package piper

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Pedynho/donation-live-solana/internal/platform/wav"
)

func TestSynthesize(t *testing.T) {
	var body map[string]string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&body)
		_, _ = w.Write(wav.Tone(1200, 22050))
	}))
	defer srv.Close()
	sp, err := New(srv.URL).Synthesize(context.Background(), "olá")
	if err != nil || body["text"] != "olá" || sp.DurationMs != 1200 {
		t.Fatalf("%+v %v %v", sp, err, body)
	}
	if _, err := New("").Synthesize(context.Background(), "x"); err == nil {
		t.Fatal("empty url must fail")
	}
}
