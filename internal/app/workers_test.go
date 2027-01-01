package app_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/Pedynho/donation-live-solana/internal/app"
	"github.com/Pedynho/donation-live-solana/internal/app/apptest"
	"github.com/Pedynho/donation-live-solana/internal/domain"
)

func newPreparer(e *env, voices ...app.SpeechSynthesizer) *app.AlertPreparer {
	return &app.AlertPreparer{Store: e.store, Voices: voices, Audio: &apptest.AudioStore{},
		Filter: e.filter, Clock: e.clock, Wake: app.NewSignal()}
}

func queueAnon(t *testing.T, e *env, sig string, lamports int64) {
	t.Helper()
	e.chain.Add(apptest.SOLTransfer(sig, payer, wallet, lamports), 0)
	if _, err := e.handler.Handle(context.Background(), sig); err != nil {
		t.Fatal(err)
	}
}

func TestPreparerUsesFallbackVoiceThenNoAudio(t *testing.T) {
	e := newEnv()
	google := &apptest.Voice{VoiceName: "google"}
	piper := &apptest.Voice{VoiceName: "piper"}
	p := newPreparer(e, google, piper)

	google.Fail.Store(true)
	queueAnon(t, e, "s1", 500_000_000)
	if n, _ := p.PrepareQueued(context.Background()); n != 1 {
		t.Fatalf("prepared %d", n)
	}
	if piper.LastText() != "Doação anônima de 0,5 SOL" {
		t.Fatalf("piper not used: %q", piper.LastText())
	}

	piper.Fail.Store(true)
	queueAnon(t, e, "s2", 600_000_000)
	_, _ = p.PrepareQueued(context.Background())
	ready, _ := e.store.AlertsByStatus(context.Background(), domain.AlertReady, 0)
	if len(ready) != 2 || ready[0].Audio == nil || ready[1].Audio != nil {
		t.Fatalf("want first with audio, second without: %+v", ready)
	}
}

func TestPreparerCensorsBeforeVoice(t *testing.T) {
	e := newEnv()
	v := &apptest.Voice{VoiceName: "v"}
	c := e.charge(t, "SOL", "1", "ok")
	// word list grows after the charge was created: the preparer filters again
	e.filter = domain.NewModerationFilter([]string{"ok"})
	e.chain.Add(apptest.SOLTransfer("s1", payer, wallet, 1_000_000_000, c.Charge.Reference), 0)
	_, _ = e.handler.Handle(context.Background(), "s1")
	p := newPreparer(e, v)
	_, _ = p.PrepareQueued(context.Background())
	if v.LastText() != "Fulano doou 1 SOL: **" {
		t.Fatalf("spoken %q", v.LastText())
	}
}

type dispEnv struct {
	*env
	sender *apptest.Sender
	disp   *app.Dispatcher
	cancel context.CancelFunc
}

func startDispatcher(t *testing.T, connected bool, minCard, grace time.Duration) *dispEnv {
	e := newEnv()
	st := e.settings
	st.MinCardMs = int(minCard / time.Millisecond)
	st.Grace = grace
	s := apptest.NewSender(connected)
	d := app.NewDispatcher(e.store, s, e.clock, st, nil)
	ctx, cancel := context.WithCancel(context.Background())
	go d.Run(ctx)
	t.Cleanup(cancel)
	return &dispEnv{env: e, sender: s, disp: d, cancel: cancel}
}

func (de *dispEnv) readyAlert(t *testing.T, id string, durMs int) {
	t.Helper()
	a := domain.Alert{ID: id, Status: domain.AlertReady, Amount: domain.Amount{Asset: domain.SOL, Units: 1},
		CreatedAt: de.clock.Now(), Audio: &domain.Audio{URL: "u", Mime: "audio/wav", DurationMs: durMs}}
	de.clock.Advance(time.Millisecond)
	if err := de.store.CreateAlert(context.Background(), a); err != nil {
		t.Fatal(err)
	}
	de.disp.Wake()
}

func (de *dispEnv) status(id string) domain.AlertStatus {
	a, _ := de.store.GetAlert(context.Background(), id)
	return a.Status
}

func waitStatus(t *testing.T, de *dispEnv, id string, want domain.AlertStatus) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if de.status(id) == want {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("alert %s: want %s, got %s", id, want, de.status(id))
}

func TestDispatcherOneAlertAtATime(t *testing.T) {
	de := startDispatcher(t, true, time.Hour, time.Hour)
	de.readyAlert(t, "a1", 10)
	de.readyAlert(t, "a2", 10)
	first, ok := de.sender.NextPlay(time.Second)
	if !ok || first.ID != "a1" {
		t.Fatalf("first play: %+v", first)
	}
	if _, ok := de.sender.NextPlay(100 * time.Millisecond); ok {
		t.Fatal("second alert sent before the first ended")
	}
	de.disp.AlertError("a1", "audio_error") // informational only
	if _, ok := de.sender.NextPlay(50 * time.Millisecond); ok {
		t.Fatal("alert.error must not end the alert")
	}
	de.disp.AlertEnded("a1")
	second, ok := de.sender.NextPlay(time.Second)
	if !ok || second.ID != "a2" {
		t.Fatalf("second play: %+v", second)
	}
	waitStatus(t, de, "a1", domain.AlertPlayed)
}

func TestDispatcherTimeoutUsesMinimumCardTime(t *testing.T) {
	de := startDispatcher(t, true, 150*time.Millisecond, 50*time.Millisecond)
	de.readyAlert(t, "a1", 10) // voice shorter than the minimum card
	start := time.Now()
	if _, ok := de.sender.NextPlay(time.Second); !ok {
		t.Fatal("no play")
	}
	waitStatus(t, de, "a1", domain.AlertPlayed)
	if el := time.Since(start); el < 190*time.Millisecond {
		t.Fatalf("finished too early: %v (min card 150ms + grace 50ms)", el)
	}
}

func TestDispatcherTimerRestartsOnStarted(t *testing.T) {
	de := startDispatcher(t, true, 200*time.Millisecond, 0)
	de.readyAlert(t, "a1", 10)
	de.sender.NextPlay(time.Second)
	time.Sleep(150 * time.Millisecond)
	de.disp.AlertStarted("a1")
	time.Sleep(120 * time.Millisecond)
	if de.status("a1") != domain.AlertPlaying {
		t.Fatal("timer should restart at alert.started")
	}
	waitStatus(t, de, "a1", domain.AlertPlayed)
}

func TestDispatcherKeepsQueueWhileDisconnectedAndResumes(t *testing.T) {
	de := startDispatcher(t, false, time.Hour, time.Hour)
	de.readyAlert(t, "a1", 10)
	de.readyAlert(t, "a2", 10)
	if _, ok := de.sender.NextPlay(100 * time.Millisecond); ok {
		t.Fatal("nothing should be sent while disconnected")
	}
	de.sender.SetConnected(true)
	de.disp.OverlayConnected("")
	if a, _ := de.sender.NextPlay(time.Second); a.ID != "a1" {
		t.Fatalf("got %s", a.ID)
	}
	// overlay drops mid-alert, comes back: same alert again
	de.sender.SetConnected(false)
	de.disp.OverlayDisconnected()
	time.Sleep(20 * time.Millisecond)
	de.sender.SetConnected(true)
	de.disp.OverlayConnected("")
	if a, _ := de.sender.NextPlay(time.Second); a.ID != "a1" {
		t.Fatalf("resend: got %s", a.ID)
	}
	de.disp.AlertEnded("a1")
	if a, _ := de.sender.NextPlay(time.Second); a.ID != "a2" {
		t.Fatalf("got %s", a.ID)
	}
}

func TestDispatcherHelloWithLastEndedDoesNotReplay(t *testing.T) {
	de := startDispatcher(t, true, time.Hour, time.Hour)
	de.readyAlert(t, "a1", 10)
	de.readyAlert(t, "a2", 10)
	de.sender.NextPlay(time.Second)
	// OBS page reloaded after finishing a1 but before the backend saw alert.ended
	de.disp.OverlayConnected("a1")
	if a, _ := de.sender.NextPlay(time.Second); a.ID != "a2" {
		t.Fatalf("want a2, got %s", a.ID)
	}
	waitStatus(t, de, "a1", domain.AlertPlayed)
}

func TestDispatcherSkip(t *testing.T) {
	de := startDispatcher(t, true, time.Hour, time.Hour)
	de.readyAlert(t, "a1", 10)
	de.readyAlert(t, "a2", 10)
	de.readyAlert(t, "a3", 10)
	de.sender.NextPlay(time.Second)
	if err := de.disp.Skip(context.Background(), "a2"); err != nil { // still queued
		t.Fatal(err)
	}
	if err := de.disp.Skip(context.Background(), "a1"); err != nil { // playing
		t.Fatal(err)
	}
	select {
	case id := <-de.sender.Skips:
		if id != "a1" {
			t.Fatalf("skip sent for %s", id)
		}
	case <-time.After(time.Second):
		t.Fatal("alert.skip not sent")
	}
	if a, _ := de.sender.NextPlay(time.Second); a.ID != "a3" {
		t.Fatalf("want a3, got %s", a.ID)
	}
	if de.status("a1") != domain.AlertSkipped || de.status("a2") != domain.AlertSkipped {
		t.Fatal("skipped statuses not saved")
	}
	if err := de.disp.Skip(context.Background(), "a1"); err != app.ErrNotSkippable {
		t.Fatalf("want ErrNotSkippable, got %v", err)
	}
}

func TestReconcilerStartsFromNowThenQueuesNewSignatures(t *testing.T) {
	e := newEnv()
	e.chain.Add(apptest.SOLTransfer("old", payer, wallet, 900_000_000), 0)
	in := &app.Ingestor{Handler: e.handler, Chain: e.chain, Store: e.store, Settings: e.settings}
	in.Settings.FinalityRetry = 5 * time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go in.RunWorkers(ctx, 2)

	if err := in.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	e.chain.Add(apptest.SOLTransfer("new", payer, wallet, 500_000_000), 2) // finalizes on the 3rd read
	if err := in.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if ok, _ := e.store.DonationExists(ctx, "new"); ok {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if ok, _ := e.store.DonationExists(ctx, "new"); !ok {
		t.Fatal("new signature not processed")
	}
	if ok, _ := e.store.DonationExists(ctx, "old"); ok {
		t.Fatal("history before start-up must not become a donation")
	}
}

func TestAdminTestAlert(t *testing.T) {
	e := newEnv()
	woke := false
	s := &app.AdminService{Store: e.store, IDs: &apptest.Seq{Prefix: "t"}, Clock: e.clock,
		Settings: e.settings, Filter: e.filter, OnAlertQueued: func() { woke = true }}
	a, err := s.CreateTestAlert(context.Background(), app.TestAlertInput{})
	if err != nil || !a.Test || a.DonorName != "Teste" || !woke {
		t.Fatalf("%+v %v", a, err)
	}
	if _, err := s.CreateTestAlert(context.Background(), app.TestAlertInput{Amount: "x"}); !domain.IsValidation(err) {
		t.Fatalf("want validation, got %v", err)
	}
}

// Finding 5 of docs/security-review-2027-01.md: a flood of tiny transfers between two reads used to
// push real donations past the single page of signatures, and they were lost for good.
func TestReconcilerPaginatesUntilTheCursor(t *testing.T) {
	e := newEnv()
	e.chain.Add(apptest.SOLTransfer("start", payer, wallet, 900_000_000), 0)
	in := &app.Ingestor{Handler: e.handler, Chain: e.chain, Store: e.store, Settings: e.settings, PageSize: 3}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := in.Reconcile(ctx); err != nil { // records the start
		t.Fatal(err)
	}
	e.chain.Add(apptest.SOLTransfer("real", payer, wallet, 500_000_000), 0) // oldest of the new ones
	for i := 0; i < 7; i++ {
		e.chain.Add(apptest.SOLTransfer(fmt.Sprintf("dust%d", i), payer, wallet, 1), 0)
	}
	if err := in.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	go in.RunWorkers(ctx, 2)
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if ok, _ := e.store.DonationExists(ctx, "real"); ok {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if ok, _ := e.store.DonationExists(ctx, "real"); !ok {
		t.Fatal("donation older than the first page was lost")
	}
	if c, _ := e.store.GetCursor(ctx, wallet); c != "dust6" {
		t.Fatalf("cursor should move to the newest signature, got %q", c)
	}
}
