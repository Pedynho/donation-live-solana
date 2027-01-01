// Package audiostore keeps audio on local disk and serves it over HTTP with CORS and a long cache.
package audiostore

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"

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

// Handler serves the files. The file never changes, so it is cached for a year.
func (d *Disk) Handler() http.Handler {
	fs := http.FileServer(http.Dir(d.Dir))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimPrefix(r.URL.Path, "/")
		if !safeName.MatchString(name) || strings.HasPrefix(name, ".") {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		fs.ServeHTTP(w, r)
	})
}
