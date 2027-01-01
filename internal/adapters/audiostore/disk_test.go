package audiostore

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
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

// Finding 13 of docs/security-review-2027-01.md: donors' voices were kept and cached for a year.
func TestShortCacheAndCleanup(t *testing.T) {
	dir := t.TempDir()
	d := &Disk{Dir: dir, PublicURL: "http://x/audio"}
	ctx := context.Background()
	for _, n := range []string{"old.wav", "new.wav"} {
		if _, err := d.Save(ctx, n, []byte("RIFF"), "audio/wav"); err != nil {
			t.Fatal(err)
		}
	}
	past := time.Now().Add(-8 * 24 * time.Hour)
	if err := os.Chtimes(filepath.Join(dir, "old.wav"), past, past); err != nil {
		t.Fatal(err)
	}
	n, err := d.DeleteOlderThan(ctx, time.Now().Add(-7*24*time.Hour))
	if err != nil || n != 1 {
		t.Fatalf("deleted %d, err %v", n, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "old.wav")); !os.IsNotExist(err) {
		t.Fatal("old audio should be gone")
	}
	rec := httptest.NewRecorder()
	d.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/new.wav", nil))
	cc := rec.Header().Get("Cache-Control")
	if rec.Code != 200 || strings.Contains(cc, "immutable") || strings.Contains(cc, "31536000") {
		t.Fatalf("code %d, Cache-Control %q", rec.Code, cc)
	}
}
