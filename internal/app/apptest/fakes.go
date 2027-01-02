// Package apptest has fakes of the ports, shared by unit and BDD tests.
package apptest

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Pedynho/donation-live-solana/internal/app"
	"github.com/Pedynho/donation-live-solana/internal/domain"
)

// Clock is a settable clock.
type Clock struct {
	mu sync.Mutex
	T  time.Time
}

func NewClock(t time.Time) *Clock { return &Clock{T: t} }
func (c *Clock) Now() time.Time   { c.mu.Lock(); defer c.mu.Unlock(); return c.T }
func (c *Clock) Advance(d time.Duration) {
	c.mu.Lock()
	c.T = c.T.Add(d)
	c.mu.Unlock()
}

// Seq makes ids and references with a prefix and a counter.
type Seq struct {
	Prefix string
	n      atomic.Int64
}

func (s *Seq) NewID() string                 { return fmt.Sprintf("%s%04d", s.Prefix, s.n.Add(1)) }
func (s *Seq) NewReference() (string, error) { return s.NewID(), nil }

// Chain is an in-memory ChainReader.
type Chain struct {
	mu        sync.Mutex
	txs       map[string]*app.ChainTransaction
	pending   map[string]int // FinalizedTransaction returns ErrNotFinalized this many more times
	byAddress map[string][]string
	confirmed int
	confErr   error
}

func NewChain() *Chain {
	return &Chain{txs: map[string]*app.ChainTransaction{}, pending: map[string]int{}, byAddress: map[string][]string{}}
}

// Add stores a transaction; notFinalizedTimes makes the first reads return ErrNotFinalized.
// Adding the same signature again only changes that count.
func (c *Chain) Add(tx *app.ChainTransaction, notFinalizedTimes int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	_, known := c.txs[tx.Signature]
	c.txs[tx.Signature] = tx
	c.pending[tx.Signature] = notFinalizedTimes
	if known { // same transaction, now with another finality
		return
	}
	for _, k := range tx.AccountKeys {
		c.byAddress[k] = append([]string{tx.Signature}, c.byAddress[k]...)
	}
}

func (c *Chain) FinalizedTransaction(_ context.Context, sig string) (*app.ChainTransaction, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	tx, ok := c.txs[sig]
	if !ok {
		return nil, app.ErrNotFinalized
	}
	if c.pending[sig] > 0 {
		c.pending[sig]--
		return nil, app.ErrNotFinalized
	}
	return tx, nil
}

func (c *Chain) RecentSignatures(_ context.Context, addr, before, until string, limit int) ([]app.SignatureInfo, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	var out []app.SignatureInfo
	started := before == ""
	for _, s := range c.byAddress[addr] {
		if !started {
			started = s == before
			continue
		}
		if s == until {
			break
		}
		out = append(out, app.SignatureInfo{Signature: s, Failed: c.txs[s].Failed})
		if len(out) == limit {
			break
		}
	}
	return out, nil
}

// Transaction returns a stored transaction whether or not it is finalized.
func (c *Chain) Transaction(sig string) (*app.ChainTransaction, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	tx, ok := c.txs[sig]
	if !ok {
		return nil, errors.New("unknown transaction " + sig)
	}
	return tx, nil
}

// ConfirmedSignatures lists every transaction citing addr, finalized or not (newest first).
func (c *Chain) ConfirmedSignatures(_ context.Context, addr string, limit int) ([]app.SignatureInfo, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.confirmed++
	if c.confErr != nil {
		return nil, c.confErr
	}
	var out []app.SignatureInfo
	for _, s := range c.byAddress[addr] {
		out = append(out, app.SignatureInfo{Signature: s, Failed: c.txs[s].Failed})
		if len(out) == limit {
			break
		}
	}
	return out, nil
}

// ConfirmedCalls counts ConfirmedSignatures calls.
func (c *Chain) ConfirmedCalls() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.confirmed
}

// FailConfirmed makes ConfirmedSignatures return err (nil to stop failing).
func (c *Chain) FailConfirmed(err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.confErr = err
}

// SOLTransfer builds a transaction that moves lamports from a payer to to, citing refs.
func SOLTransfer(sig, payer, to string, lamports int64, refs ...string) *app.ChainTransaction {
	keys := append([]string{payer, to}, refs...)
	keys = append(keys, "11111111111111111111111111111111")
	return &app.ChainTransaction{Signature: sig, AccountKeys: keys, Signers: []string{payer},
		SOLDeltas: map[string]int64{payer: -lamports - 5000, to: lamports}}
}

// TokenTransfer builds an SPL transfer of units of mint to the owner's token account.
func TokenTransfer(sig, payer, owner, ownerTokenAccount, mint string, units int64, refs ...string) *app.ChainTransaction {
	keys := append([]string{payer, "payerATA", ownerTokenAccount}, refs...)
	return &app.ChainTransaction{Signature: sig, AccountKeys: keys, Signers: []string{payer},
		SOLDeltas: map[string]int64{payer: -5000},
		TokenDeltas: []app.TokenDelta{
			{Account: "payerATA", Owner: payer, Mint: mint, Delta: -units},
			{Account: ownerTokenAccount, Owner: owner, Mint: mint, Delta: units},
		}}
}

// Voice is a fake synthesizer that can be told to fail.
type Voice struct {
	VoiceName string
	Fail      atomic.Bool
	mu        sync.Mutex
	Texts     []string
}

func (v *Voice) Name() string { return v.VoiceName }
func (v *Voice) Synthesize(_ context.Context, text string) (app.Speech, error) {
	if v.Fail.Load() {
		return app.Speech{}, errors.New(v.VoiceName + " unavailable")
	}
	v.mu.Lock()
	v.Texts = append(v.Texts, text)
	v.mu.Unlock()
	return app.Speech{Data: []byte("audio:" + text), Mime: "audio/wav", DurationMs: 1000}, nil
}

// LastText returns the last text synthesized.
func (v *Voice) LastText() string {
	v.mu.Lock()
	defer v.mu.Unlock()
	if len(v.Texts) == 0 {
		return ""
	}
	return v.Texts[len(v.Texts)-1]
}

// AudioStore keeps files in memory.
type AudioStore struct {
	mu    sync.Mutex
	Files map[string][]byte
	// DeletedBefore is the cut-off of the last DeleteOlderThan call.
	DeletedBefore time.Time
}

func (s *AudioStore) DeleteOlderThan(_ context.Context, t time.Time) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.DeletedBefore = t
	return 0, nil
}

func (s *AudioStore) Save(_ context.Context, name string, data []byte, _ string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.Files == nil {
		s.Files = map[string][]byte{}
	}
	s.Files[name] = data
	return "http://test/audio/" + name, nil
}

// Sender is a fake overlay: it records alert.play and alert.skip.
type Sender struct {
	connected atomic.Bool
	Plays     chan domain.Alert
	Skips     chan string
}

func NewSender(connected bool) *Sender {
	s := &Sender{Plays: make(chan domain.Alert, 100), Skips: make(chan string, 100)}
	s.connected.Store(connected)
	return s
}

func (s *Sender) SetConnected(v bool) { s.connected.Store(v) }
func (s *Sender) Connected() bool     { return s.connected.Load() }
func (s *Sender) SendPlay(_ context.Context, a domain.Alert) error {
	s.Plays <- a
	return nil
}
func (s *Sender) SendSkip(_ context.Context, id string) error {
	s.Skips <- id
	return nil
}

// NextPlay waits for the next alert.play or fails after d.
func (s *Sender) NextPlay(d time.Duration) (domain.Alert, bool) {
	select {
	case a := <-s.Plays:
		return a, true
	case <-time.After(d):
		return domain.Alert{}, false
	}
}
