// Package audiostore keeps audio on local disk and serves it over HTTP with CORS and a short cache.
// The janitor deletes old files (finding 13 of docs/security-review-2027-01.md).
package audiostore

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/Pedynho/donation-live-solana/internal/app"
)

// Disk writes files under Dir; PublicURL is the base the overlay uses (…/audio).
type Disk struct {
	Dir       string
	PublicURL string
}

var _ app.AudioStore = (*Disk)(nil)

var safeName = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)

// Save writes the file and returns its URL.
func (d *Disk) Save(_ context.Context, name string, data []byte, _ string) (string, error) {
	if !safeName.MatchString(name) || strings.HasPrefix(name, ".") {
		return "", fmt.Errorf("audiostore: bad name %q", name)
	}
	if err := os.MkdirAll(d.Dir, 0o755); err != nil {
		return "", err
	}
	tmp := filepath.Join(d.Dir, "."+name+".tmp")
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return "", err
	}
	if err := os.Rename(tmp, filepath.Join(d.Dir, name)); err != nil {
		return "", err
	}
	return strings.TrimRight(d.PublicURL, "/") + "/" + name, nil
}

// DeleteOlderThan removes audio files (and leftover temporary files) last written before t.
func (d *Disk) DeleteOlderThan(_ context.Context, t time.Time) (int, error) {
	entries, err := os.ReadDir(d.Dir)
	if os.IsNotExist(err) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	n := 0
	for _, e := range entries {
		if !e.Type().IsRegular() {
			continue
		}
		info, err := e.Info()
		if err != nil || !info.ModTime().Before(t) {
			continue
		}
		if err := os.Remove(filepath.Join(d.Dir, e.Name())); err == nil {
			n++
		}
	}
	return n, nil
}

// Handler serves the files. They are deleted after a few days, so the cache is short.
func (d *Disk) Handler() http.Handler {
	fs := http.FileServer(http.Dir(d.Dir))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimPrefix(r.URL.Path, "/")
		if !safeName.MatchString(name) || strings.HasPrefix(name, ".") {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Cache-Control", "public, max-age=3600")
		fs.ServeHTTP(w, r)
	})
}
