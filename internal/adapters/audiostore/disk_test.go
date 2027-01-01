package audiostore

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestSaveAndServe(t *testing.T) {
	d := &Disk{Dir: t.TempDir(), PublicURL: "http://x/audio/"}
	url, err := d.Save(context.Background(), "a1.wav", []byte("RIFF"), "audio/wav")
	if err != nil || url != "http://x/audio/a1.wav" {
		t.Fatalf("%s %v", url, err)
	}
	if _, err := d.Save(context.Background(), "../evil", nil, ""); err == nil {
		t.Fatal("path traversal accepted")
	}
	rec := httptest.NewRecorder()
	d.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/a1.wav", nil))
	if rec.Code != 200 || rec.Header().Get("Access-Control-Allow-Origin") != "*" || rec.Body.String() != "RIFF" {
		t.Fatalf("code %d headers %v", rec.Code, rec.Header())
	}
}
