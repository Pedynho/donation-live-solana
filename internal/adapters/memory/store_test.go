package memory

import (
	"testing"

	"github.com/Pedynho/donation-live-solana/internal/app"
	"github.com/Pedynho/donation-live-solana/internal/app/storetest"
)

func TestContract(t *testing.T) {
	storetest.Run(t, func(*testing.T) app.Store { return New() })
}
