//go:build integration

package postgres

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/Pedynho/donation-live-solana/internal/app"
	"github.com/Pedynho/donation-live-solana/internal/app/storetest"
)

// Run with: make test-integration (starts Postgres in Docker and sets DATABASE_URL).
func TestContract(t *testing.T) {
	url := os.Getenv("DATABASE_URL")
	if url == "" {
		t.Skip("DATABASE_URL not set")
	}
	ctx := context.Background()
	s, err := Open(ctx, url, 30*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.Migrate(ctx); err != nil { // second run must be a no-op
		t.Fatal(err)
	}
	storetest.Run(t, func(t *testing.T) app.Store {
		_, err := s.DB.Exec(ctx, `TRUNCATE alerts, donations, charges, chain_cursors`)
		if err != nil {
			t.Fatal(err)
		}
		return s
	})
}
