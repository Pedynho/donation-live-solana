// Package features runs the business scenarios (Gherkin in Portuguese) with godog,
// against the real use cases and in-memory fakes of every port.
package features

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/cucumber/godog"

	"github.com/Pedynho/donation-live-solana/internal/adapters/memory"
	"github.com/Pedynho/donation-live-solana/internal/app"
	"github.com/Pedynho/donation-live-solana/internal/app/apptest"
	"github.com/Pedynho/donation-live-solana/internal/domain"
)

const (
	wallet   = "Wallet111111111111111111111111111111111111"
	usdcAcct = "WalletUSDC1111111111111111111111111111111"
	payer    = "Payer11111111111111111111111111111111111"
)

type world struct {
	ctx      context.Context
	cancel   context.CancelFunc
	store    *memory.Store
	chain    *apptest.Chain
	clock    *apptest.Clock
	settings app.Settings
	sender   *apptest.Sender
	google   *apptest.Voice
	piper    *apptest.Voice
	disp     *app.Dispatcher
	charges  *app.ChargeService
	handler  *app.TransactionHandler
	charge   app.ChargeView
	lastSig  string
	last     domain.Alert
	sigN     int
}

func (w *world) start() {
	w.ctx, w.cancel = context.WithCancel(context.Background())
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	w.store, w.chain = memory.New(), apptest.NewChain()
	w.clock = apptest.NewClock(time.Date(2027, 1, 1, 20, 0, 0, 0, time.UTC))
	w.settings = app.DefaultSettings()
	w.settings.WalletAddress, w.settings.USDCTokenAccount = wallet, usdcAcct
	w.settings.MinCardMs, w.settings.Grace = 60_000, time.Minute // only alert.ended finishes an alert here
	w.sender = apptest.NewSender(true)
	w.google, w.piper = &apptest.Voice{VoiceName: "google"}, &apptest.Voice{VoiceName: "piper"}
	filter := domain.NewModerationFilter(domain.DefaultBlockedWords)
	ids := &apptest.Seq{Prefix: "id"}
	w.disp = app.NewDispatcher(w.store, w.sender, w.clock, w.settings, quiet)
	prep := &app.AlertPreparer{Store: w.store, Voices: []app.SpeechSynthesizer{w.google, w.piper},
		Audio: &apptest.AudioStore{}, Filter: filter, Clock: w.clock, OnReady: w.disp.Wake, Wake: app.NewSignal(), Log: quiet}
	w.charges = &app.ChargeService{Store: w.store, IDs: ids, Refs: &apptest.Seq{Prefix: "Ref"}, Clock: w.clock,
		Settings: w.settings, Filter: filter, Chain: w.chain, Log: quiet}
	w.handler = &app.TransactionHandler{Store: w.store, Chain: w.chain, IDs: ids, Clock: w.clock, Settings: w.settings,
		Filter: filter, OnAlertQueued: prep.Wake.Notify, Log: quiet}
	go w.disp.Run(w.ctx)
	go prep.Run(w.ctx, time.Hour)
}

func (w *world) minimums(usdc, sol string) error {
	u, err := domain.ParseAmount(domain.USDC, usdc)
	if err != nil {
		return err
	}
	s, err := domain.ParseAmount(domain.SOL, sol)
	if err != nil {
		return err
	}
	if w.settings.Minimums.Of(domain.USDC) != u || w.settings.Minimums.Of(domain.SOL) != s {
		return fmt.Errorf("mínimos configurados: %v", w.settings.Minimums)
	}
	return nil
}

// overlayConnected sends the hello event only on a real (re)connection: an extra hello while an
// alert plays makes the dispatcher resend it (as it should for a reloaded page), which made the
// scenarios flaky when the background step raced with the first alert.
func (w *world) overlayConnected() error {
	if w.sender.Connected() {
		return nil
	}
	w.sender.SetConnected(true)
	w.disp.OverlayConnected("")
	return nil
}

func (w *world) overlayDisconnected() error {
	w.sender.SetConnected(false)
	w.disp.OverlayDisconnected()
	return nil
}

func (w *world) newCharge(name, amount, asset, message string) error {
	v, err := w.charges.Create(w.ctx, app.CreateChargeInput{DonorName: name, Message: message, Asset: asset, Amount: amount})
	w.charge = v
	return err
}

func (w *world) pay(amount, asset, ref string) (string, error) {
	a, err := domain.ParseAmount(domain.Asset(asset), amount)
	if err != nil {
		return "", err
	}
	w.sigN++
	sig := fmt.Sprintf("sig%03d", w.sigN)
	var refs []string
	if ref != "" {
		refs = []string{ref}
	}
	if a.Asset == domain.SOL {
		w.chain.Add(apptest.SOLTransfer(sig, payer, wallet, a.Units, refs...), 0)
	} else {
		w.chain.Add(apptest.TokenTransfer(sig, payer, wallet, usdcAcct, w.settings.USDCMint, a.Units, refs...), 0)
	}
	w.lastSig = sig
	_, err = w.handler.Handle(w.ctx, sig)
	return sig, err
}

func (w *world) paidCharge(name, amount, asset, message string) error {
	if err := w.newCharge(name, amount, asset, message); err != nil {
		return err
	}
	_, err := w.pay(amount, asset, w.charge.Charge.Reference)
	return err
}

func (w *world) anonCharge(amount, asset, message string) error {
	return w.newCharge("", amount, asset, message)
}

// txConfirmed puts a transaction on the chain that is confirmed but not finalized yet.
func (w *world) txConfirmed(amount, asset string) error {
	a, err := domain.ParseAmount(domain.Asset(asset), amount)
	if err != nil {
		return err
	}
	w.sigN++
	w.lastSig = fmt.Sprintf("sig%03d", w.sigN)
	w.chain.Add(apptest.SOLTransfer(w.lastSig, payer, wallet, a.Units, w.charge.Charge.Reference), 1000)
	if _, err := w.handler.Handle(w.ctx, w.lastSig); !errors.Is(err, app.ErrNotFinalized) {
		return fmt.Errorf("a transação não deveria estar finalizada: %v", err)
	}
	return nil
}

func (w *world) lastTxFinalized() error {
	tx, err := w.chain.Transaction(w.lastSig)
	if err != nil {
		return err
	}
	w.chain.Add(tx, 0)
	_, err = w.handler.Handle(w.ctx, w.lastSig)
	return err
}

func (w *world) txFinalized(amount, asset string) error {
	_, err := w.pay(amount, asset, w.charge.Charge.Reference)
	return err
}

func (w *world) txSeenTimes(amount, asset string, n int) error {
	sig, err := w.pay(amount, asset, w.charge.Charge.Reference)
	if err != nil {
		return err
	}
	for i := 1; i < n; i++ {
		if _, err := w.handler.Handle(w.ctx, sig); err != nil {
			return err
		}
	}
	return nil
}

func (w *world) notLinkedToCharge() error {
	d, err := w.store.GetDonation(w.ctx, w.lastSig)
	if err != nil {
		return err
	}
	if d.ChargeID != "" || !d.Anonymous || d.DonorName != "" || d.Message != "" {
		return fmt.Errorf("doação ligada à cobrança: %+v", d)
	}
	return nil
}

// ownTransaction is, for example, the streamer swapping USDC for SOL or closing a token account.
func (w *world) ownTransaction(amount string) error {
	a, err := domain.ParseAmount(domain.SOL, amount)
	if err != nil {
		return err
	}
	w.sigN++
	w.lastSig = fmt.Sprintf("sig%03d", w.sigN)
	tx := &app.ChainTransaction{Signature: w.lastSig, AccountKeys: []string{wallet, "SwapPool111"},
		Signers: []string{wallet}, SOLDeltas: map[string]int64{wallet: a.Units, "SwapPool111": -a.Units}}
	w.chain.Add(tx, 0)
	_, err = w.handler.Handle(w.ctx, w.lastSig)
	return err
}

func (w *world) noDonationRecorded() error {
	if ok, _ := w.store.DonationExists(w.ctx, w.lastSig); ok {
		return fmt.Errorf("doação gravada para %s", w.lastSig)
	}
	return nil
}

func (w *world) anonTransfer(amount, asset string) error {
	_, err := w.pay(amount, asset, "")
	return err
}

func (w *world) nextAlert() (domain.Alert, error) {
	a, ok := w.sender.NextPlay(2 * time.Second)
	if !ok {
		return a, fmt.Errorf("nenhum alert.play chegou ao overlay")
	}
	w.last = a
	return a, nil
}

func (w *world) receivesAlert(name, display, message string) error {
	a, err := w.nextAlert()
	if err != nil {
		return err
	}
	if a.Anonymous || a.DonorName != name || a.Amount.Display() != display || a.Message != message {
		return fmt.Errorf("alerta recebido: %s doou %s: %q (anônimo=%v)", a.DonorName, a.Amount.Display(), a.Message, a.Anonymous)
	}
	return nil
}

func (w *world) receivesAnon(display string) error {
	a, err := w.nextAlert()
	if err != nil {
		return err
	}
	if !a.Anonymous || a.Message != "" || a.Amount.Display() != display {
		return fmt.Errorf("esperava anônimo de %s, veio %+v", display, a)
	}
	return nil
}

func (w *world) receivesExactly(n int) error {
	for i := 0; i < n; i++ {
		if _, err := w.nextAlert(); err != nil {
			return err
		}
		w.disp.AlertEnded(w.last.ID)
	}
	return w.noAlert()
}

func (w *world) noAlert() error {
	if a, ok := w.sender.NextPlay(200 * time.Millisecond); ok {
		return fmt.Errorf("não esperava alerta, veio %s de %s", a.ID, a.DonorName)
	}
	return nil
}

func (w *world) hasAudio() error {
	if w.last.Audio == nil || w.last.Audio.URL == "" {
		return fmt.Errorf("alerta sem áudio")
	}
	return nil
}

func (w *world) noAudio() error {
	if w.last.Audio != nil {
		return fmt.Errorf("esperava alerta sem áudio, veio %+v", w.last.Audio)
	}
	return nil
}

func (w *world) chargeStatus(want domain.ChargeStatus) func() error {
	return func() error {
		v, err := w.charges.Get(w.ctx, w.charge.Charge.ID)
		if err != nil {
			return err
		}
		if v.Status != want {
			return fmt.Errorf("cobrança está %s, esperava %s", v.Status, want)
		}
		return nil
	}
}

func (w *world) chargeUnpaid() error {
	v, err := w.charges.Get(w.ctx, w.charge.Charge.ID)
	if err != nil {
		return err
	}
	if v.Status == domain.ChargePaid {
		return fmt.Errorf("cobrança não deveria estar paga")
	}
	return nil
}

func (w *world) belowMinimumRecorded() error {
	d, err := w.store.GetDonation(w.ctx, w.lastSig)
	if err != nil {
		return err
	}
	if !d.BelowMinimum {
		return fmt.Errorf("doação não marcada como abaixo do mínimo")
	}
	return nil
}

func (w *world) voiceSays(text string) error {
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if w.google.LastText() == text {
			return nil
		}
		time.Sleep(10 * time.Millisecond)
	}
	return fmt.Errorf("a voz falou %q", w.google.LastText())
}

func (w *world) audioFromPiper() error {
	if w.piper.LastText() == "" || w.last.Audio == nil || !strings.Contains(w.piper.LastText(), w.last.DonorName) {
		return fmt.Errorf("o áudio não veio do Piper")
	}
	return nil
}

func (w *world) minutesPass(n int) error {
	w.clock.Advance(time.Duration(n) * time.Minute)
	return nil
}

func (w *world) overlayEnds() error {
	w.disp.AlertEnded(w.last.ID)
	return nil
}

func (w *world) streamerSkips() error {
	return w.disp.Skip(w.ctx, w.last.ID)
}

func (w *world) receivesSkip() error {
	select {
	case id := <-w.sender.Skips:
		if id != w.last.ID {
			return fmt.Errorf("alert.skip de %s, esperava %s", id, w.last.ID)
		}
		return nil
	case <-time.After(2 * time.Second):
		return fmt.Errorf("alert.skip não chegou")
	}
}

func initializeScenario(sc *godog.ScenarioContext) {
	w := &world{}
	sc.Before(func(ctx context.Context, _ *godog.Scenario) (context.Context, error) {
		w.start()
		return ctx, nil
	})
	sc.After(func(ctx context.Context, _ *godog.Scenario, err error) (context.Context, error) {
		w.cancel()
		return ctx, nil
	})
	sc.Step(`^que o mínimo é (\S+) USDC ou (\S+) SOL$`, w.minimums)
	sc.Step(`^que o overlay está conectado$`, w.overlayConnected)
	sc.Step(`^que o overlay está desconectado$`, w.overlayDisconnected)
	sc.Step(`^o overlay conecta$`, w.overlayConnected)
	sc.Step(`^uma cobrança de "([^"]*)" de (\S+) (SOL|USDC) com a mensagem "([^"]*)"$`, w.newCharge)
	sc.Step(`^uma cobrança de "([^"]*)" de (\S+) (SOL|USDC) com a mensagem "([^"]*)" já paga$`, w.paidCharge)
	sc.Step(`^a transação de (\S+) (SOL|USDC) com a referência da cobrança é finalizada$`, w.txFinalized)
	sc.Step(`^uma cobrança sem nome de (\S+) (SOL|USDC) com a mensagem "([^"]*)"$`, w.anonCharge)
	sc.Step(`^a transação de (\S+) (SOL|USDC) com a referência da cobrança é confirmada e ainda não finalizada$`, w.txConfirmed)
	sc.Step(`^a transação é finalizada$`, w.lastTxFinalized)
	sc.Step(`^a cobrança aparece como confirmando$`, w.chargeStatus(domain.ChargeConfirming))
	sc.Step(`^a transação de (\S+) (SOL|USDC) com a referência da cobrança é vista (\d+) vezes$`, w.txSeenTimes)
	sc.Step(`^outra transação de (\S+) (SOL|USDC) cita a referência da cobrança já paga$`, w.txFinalized)
	sc.Step(`^a doação nova não fica ligada à cobrança$`, w.notLinkedToCharge)
	sc.Step(`^a carteira do streamer assina uma transação que aumenta o próprio saldo em (\S+) SOL$`, w.ownTransaction)
	sc.Step(`^nenhuma doação é gravada para essa transação$`, w.noDonationRecorded)
	sc.Step(`^chega uma transferência de (\S+) (SOL|USDC) sem referência$`, w.anonTransfer)
	sc.Step(`^o overlay recebe um alerta de "([^"]*)" de "([^"]*)" com a mensagem "([^"]*)"$`, w.receivesAlert)
	sc.Step(`^o overlay recebe um alerta anônimo de "([^"]*)"$`, w.receivesAnon)
	sc.Step(`^o overlay recebe exatamente (\d+) alerta$`, w.receivesExactly)
	sc.Step(`^o overlay não recebe alerta$`, w.noAlert)
	sc.Step(`^o alerta tem áudio$`, w.hasAudio)
	sc.Step(`^o alerta vem sem áudio$`, w.noAudio)
	sc.Step(`^a cobrança fica paga$`, w.chargeStatus(domain.ChargePaid))
	sc.Step(`^a cobrança aparece como expirada$`, w.chargeStatus(domain.ChargeExpired))
	sc.Step(`^a cobrança continua sem pagamento$`, w.chargeUnpaid)
	sc.Step(`^a doação fica gravada como abaixo do mínimo$`, w.belowMinimumRecorded)
	sc.Step(`^a voz fala "([^"]*)"$`, w.voiceSays)
	sc.Step(`^que se passaram (\d+) minutos$`, w.minutesPass)
	sc.Step(`^que a voz do Google está fora do ar$`, func() error { w.google.Fail.Store(true); return nil })
	sc.Step(`^a voz do Piper também sai do ar$`, func() error { w.piper.Fail.Store(true); return nil })
	sc.Step(`^o áudio veio do Piper$`, w.audioFromPiper)
	sc.Step(`^o overlay termina o alerta$`, w.overlayEnds)
	sc.Step(`^o streamer pula o alerta$`, w.streamerSkips)
	sc.Step(`^o overlay recebe alert\.skip$`, w.receivesSkip)
}

func TestFeatures(t *testing.T) {
	suite := godog.TestSuite{
		Name:                "doacao",
		ScenarioInitializer: initializeScenario,
		Options: &godog.Options{Format: "pretty", Paths: []string{"."}, Strict: true, TestingT: t,
			Concurrency: 1},
	}
	if suite.Run() != 0 {
		t.Fatal("cenários BDD falharam")
	}
}
