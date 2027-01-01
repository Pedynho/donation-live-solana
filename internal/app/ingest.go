package app

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"
)

// Ingestor queues signatures (from the listener or the reconciler) and retries each one
// until it is finalized or FinalityTimeout passes.
type Ingestor struct {
	Handler  *TransactionHandler
	Chain    ChainReader
	Store    Store
	Settings Settings
	Log      *slog.Logger
	// PageSize is how many signatures each getSignaturesForAddress call asks for (default 1000,
	// the RPC maximum).
	PageSize int

	once     sync.Once
	queue    chan string
	mu       sync.Mutex
	inflight map[string]bool
}

func (in *Ingestor) init() {
	in.once.Do(func() {
		in.queue = make(chan string, 1024)
		in.inflight = map[string]bool{}
		if in.PageSize <= 0 {
			in.PageSize = 1000
		}
		if in.Log == nil {
			in.Log = slog.Default()
		}
	})
}

// Enqueue adds a signature unless it is already being processed.
func (in *Ingestor) Enqueue(sig string) {
	in.init()
	in.mu.Lock()
	if in.inflight[sig] {
		in.mu.Unlock()
		return
	}
	in.inflight[sig] = true
	in.mu.Unlock()
	in.queue <- sig
}

// RunWorkers starts n workers and blocks until ctx ends.
func (in *Ingestor) RunWorkers(ctx context.Context, n int) {
	in.init()
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-ctx.Done():
					return
				case sig := <-in.queue:
					in.process(ctx, sig)
				}
			}
		}()
	}
	wg.Wait()
}

func (in *Ingestor) process(ctx context.Context, sig string) {
	defer func() {
		in.mu.Lock()
		delete(in.inflight, sig)
		in.mu.Unlock()
	}()
	deadline := time.Now().Add(in.Settings.FinalityTimeout)
	for {
		outcome, err := in.Handler.Handle(ctx, sig)
		if err == nil {
			in.Log.Debug("signature handled", "signature", sig, "outcome", outcome)
			return
		}
		if !errors.Is(err, ErrNotFinalized) || time.Now().After(deadline) {
			in.Log.Error("signature dropped", "signature", sig, "err", err)
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(in.Settings.FinalityRetry):
		}
	}
}

// cursorAll marks an address that had no history at start-up: every later signature is new.
const cursorAll = "*"

// WatchedAddresses are the wallet (SOL) and its USDC token account, if configured.
func (in *Ingestor) WatchedAddresses() []string {
	out := []string{in.Settings.WalletAddress}
	if in.Settings.USDCTokenAccount != "" {
		out = append(out, in.Settings.USDCTokenAccount)
	}
	return out
}

// Reconcile lists new finalized signatures for each watched address and queues them.
// On the very first run it only records where the chain is, so old transfers never become alerts.
func (in *Ingestor) Reconcile(ctx context.Context) error {
	in.init()
	for _, addr := range in.WatchedAddresses() {
		cursor, err := in.Store.GetCursor(ctx, addr)
		if err != nil {
			return err
		}
		if cursor == "" {
			sigs, err := in.Chain.RecentSignatures(ctx, addr, "", "", 1)
			if err != nil {
				return err
			}
			start := cursorAll
			if len(sigs) > 0 {
				start = sigs[0].Signature
			}
			if err := in.Store.SetCursor(ctx, addr, start); err != nil {
				return err
			}
			continue
		}
		until := cursor
		if until == cursorAll {
			until = ""
		}
		sigs, err := in.newSignatures(ctx, addr, until)
		if err != nil {
			return err
		}
		if len(sigs) == 0 {
			continue
		}
		for i := len(sigs) - 1; i >= 0; i-- { // oldest first
			if !sigs[i].Failed {
				in.Enqueue(sigs[i].Signature)
			}
		}
		if err := in.Store.SetCursor(ctx, addr, sigs[0].Signature); err != nil {
			return err
		}
	}
	return nil
}

// newSignatures pages back from the newest signature until it reaches until, so a burst of
// transactions between two reads cannot push older ones out of sight. The cursor only moves after
// every page was read.
func (in *Ingestor) newSignatures(ctx context.Context, addr, until string) ([]SignatureInfo, error) {
	var all []SignatureInfo
	before := ""
	for pages := 1; ; pages++ {
		page, err := in.Chain.RecentSignatures(ctx, addr, before, until, in.PageSize)
		if err != nil {
			return nil, err
		}
		all = append(all, page...)
		if len(page) < in.PageSize {
			return all, nil
		}
		in.Log.Warn("many new signatures since the last read, reading another page",
			"address", addr, "pages", pages, "signatures", len(all))
		before = page[len(page)-1].Signature
	}
}

// RunReconciler calls Reconcile every interval.
func (in *Ingestor) RunReconciler(ctx context.Context, interval time.Duration) {
	in.init()
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		if err := in.Reconcile(ctx); err != nil && ctx.Err() == nil {
			in.Log.Warn("reconcile failed", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}
