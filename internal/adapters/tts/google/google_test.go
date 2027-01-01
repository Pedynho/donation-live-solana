package google

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Pedynho/donation-live-solana/internal/platform/wav"
)

func TestSynthesizeSendsVoiceAndReadsWAV(t *testing.T) {
	var got map[string]map[string]any
	var key string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key = r.Header.Get("X-Goog-Api-Key")
		_ = json.NewDecoder(r.Body).Decode(&got)
		_ = json.NewEncoder(w).Encode(map[string]string{"audioContent": base64.StdEncoding.EncodeToString(wav.Tone(2000, 24000))})
	}))
	defer srv.Close()
	v := New("k", "")
	v.BaseURL = srv.URL
	sp, err := v.Synthesize(context.Background(), "Fulano doou 1 SOL")
	if err != nil {
		t.Fatal(err)
	}
	if key != "k" || got["voice"]["name"] != DefaultVoice || got["voice"]["languageCode"] != "pt-BR" || got["input"]["text"] != "Fulano doou 1 SOL" {
		t.Fatalf("request %v key %q", got, key)
	}
	if sp.DurationMs != 2000 || sp.Mime != "audio/wav" {
		t.Fatalf("speech %+v", sp)
	}
}

func TestErrors(t *testing.T) {
	if _, err := New("", "").Synthesize(context.Background(), "x"); err == nil {
		t.Fatal("missing key must fail")
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, `{"error":{"code":403}}`, http.StatusForbidden)
	}))
	defer srv.Close()
	v := New("k", "")
	v.BaseURL = srv.URL
	if _, err := v.Synthesize(context.Background(), "x"); err == nil {
		t.Fatal("http error must fail")
	}
}
