package app_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Pedynho/donation-live-solana/internal/adapters/memory"
	"github.com/Pedynho/donation-live-solana/internal/app"
	"github.com/Pedynho/donation-live-solana/internal/app/apptest"
	"github.com/Pedynho/donation-live-solana/internal/domain"
)

const (
	wallet   = "WaLLet1111111111111111111111111111111111111"
	usdcAcct = "WaLLetUSDC111111111111111111111111111111111"
	payer    = "Payer11111111111111111111111111111111111111"
)

type env struct {
	store    *memory.Store
	chain    *apptest.Chain
	clock    *apptest.Clock
	settings app.Settings
	filter   *domain.ModerationFilter
	charges  *app.ChargeService
	handler  *app.TransactionHandler
	queued   int
}

func newEnv() *env {
	st := app.DefaultSettings()
	st.WalletAddress = wallet
	st.USDCTokenAccount = usdcAcct
	st.LiveLabel = "Live do Afonso"
	e := &env{store: memory.New(), chain: apptest.NewChain(),
		clock: apptest.NewClock(time.Date(2027, 1, 1, 20, 0, 0, 0, time.UTC)), settings: st,
		filter: domain.NewModerationFilter([]string{"porra"})}
	ids := &apptest.Seq{Prefix: "id"}
	e.charges = &app.ChargeService{Store: e.store, IDs: ids, Refs: &apptest.Seq{Prefix: "Ref"},
		Clock: e.clock, Settings: st, Filter: e.filter}
	e.handler = &app.TransactionHandler{Store: e.store, Chain: e.chain, IDs: ids, Clock: e.clock,
		Settings: st, Filter: e.filter, OnAlertQueued: func() { e.queued++ }}
	return e
}

func (e *env) charge(t *testing.T, asset, amount, msg string) app.ChargeView {
	t.Helper()
	v, err := e.charges.Create(context.Background(), app.CreateChargeInput{DonorName: "Fulano", Message: msg, Asset: asset, Amount: amount})
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func (e *env) alerts(t *testing.T) []domain.Alert {
	t.Helper()
	a, _ := e.store.AlertsByStatus(context.Background(), domain.AlertQueued, 0)
	return a
}

func TestCreateChargeBuildsSolanaPayLink(t *testing.T) {
	e := newEnv()
	sol := e.charge(t, "sol", "0,5", "oi")
	if sol.SolanaPayURL != "solana:"+wallet+"?amount=0.5&reference=Ref0001&label=Live+do+Afonso" {
		t.Fatalf("SOL link: %s", sol.SolanaPayURL)
	}
	usdc := e.charge(t, "USDC", "5", "")
	if !strings.Contains(usdc.SolanaPayURL, "spl-token="+e.settings.USDCMint) {
		t.Fatalf("USDC link: %s", usdc.SolanaPayURL)
	}
	if strings.Contains(sol.SolanaPayURL, "oi") {
		t.Fatal("message must never go in the link")
	}
}

func TestCreateChargeRejectsBelowMinimumAndCensors(t *testing.T) {
	e := newEnv()
	_, err := e.charges.Create(context.Background(), app.CreateChargeInput{DonorName: "A", Asset: "USDC", Amount: "4.99"})
	if !domain.IsValidation(err) {
		t.Fatalf("want validation error, got %v", err)
	}
	v := e.charge(t, "SOL", "1", "que porra")
	if v.Charge.Message != "que *****" {
		t.Fatalf("message not censored: %q", v.Charge.Message)
	}
}

func TestPaidChargeQueuesAlertWithDonorMessage(t *testing.T) {
	e := newEnv()
	c := e.charge(t, "SOL", "0.5", "Salve!")
	// donor changed the amount in the wallet: the balance change wins
	e.chain.Add(apptest.SOLTransfer("sig1", payer, wallet, 700_000_000, c.Charge.Reference), 0)
	out, err := e.handler.Handle(context.Background(), "sig1")
	if err != nil || out != app.OutcomeAlert {
		t.Fatalf("out=%s err=%v", out, err)
	}
	al := e.alerts(t)
	if len(al) != 1 || al[0].DonorName != "Fulano" || al[0].Message != "Salve!" || al[0].Amount.Display() != "0,7 SOL" {
		t.Fatalf("alerts: %+v", al)
	}
	got, _ := e.charges.Get(context.Background(), c.Charge.ID)
	if got.Status != domain.ChargePaid {
		t.Fatalf("charge status %s", got.Status)
	}
	if e.queued != 1 {
		t.Fatal("preparer not woken")
	}
}

func TestSameTransactionTwiceMakesOneAlert(t *testing.T) {
	e := newEnv()
	c := e.charge(t, "USDC", "10", "")
	e.chain.Add(apptest.TokenTransfer("sig1", payer, wallet, usdcAcct, e.settings.USDCMint, 10_000_000, c.Charge.Reference), 0)
	for i := 0; i < 3; i++ {
		if _, err := e.handler.Handle(context.Background(), "sig1"); err != nil {
			t.Fatal(err)
		}
	}
	if n := len(e.alerts(t)); n != 1 {
		t.Fatalf("want 1 alert, got %d", n)
	}
}

func TestBelowMinimumIsRecordedWithoutAlert(t *testing.T) {
	e := newEnv()
	c := e.charge(t, "SOL", "0.1", "")
	e.chain.Add(apptest.SOLTransfer("sig1", payer, wallet, 50_000_000, c.Charge.Reference), 0)
	out, _ := e.handler.Handle(context.Background(), "sig1")
	if out != app.OutcomeBelowMinimum || len(e.alerts(t)) != 0 {
		t.Fatalf("out=%s alerts=%d", out, len(e.alerts(t)))
	}
	d, err := e.store.GetDonation(context.Background(), "sig1")
	if err != nil || !d.BelowMinimum {
		t.Fatalf("donation not recorded as below minimum: %+v %v", d, err)
	}
}

func TestDifferentTokenIsNotAcceptedAsTheCharge(t *testing.T) {
	e := newEnv()
	c := e.charge(t, "USDC", "10", "segredo")
	e.chain.Add(apptest.SOLTransfer("sig1", payer, wallet, 1_000_000_000, c.Charge.Reference), 0)
	_, _ = e.handler.Handle(context.Background(), "sig1")
	got, _ := e.charges.Get(context.Background(), c.Charge.ID)
	if got.Status == domain.ChargePaid {
		t.Fatal("charge must stay unpaid")
	}
	al := e.alerts(t)
	if len(al) != 1 || !al[0].Anonymous || al[0].Message != "" {
		t.Fatalf("expected anonymous alert without message: %+v", al)
	}
}

func TestTransferWithoutReferenceIsAnonymous(t *testing.T) {
	e := newEnv()
	e.chain.Add(apptest.SOLTransfer("sig1", payer, wallet, 500_000_000), 0)
	_, _ = e.handler.Handle(context.Background(), "sig1")
	al := e.alerts(t)
	if len(al) != 1 || !al[0].Anonymous || al[0].SpokenText() != "Doação anônima de 0,5 SOL" {
		t.Fatalf("alerts: %+v", al)
	}
}

func TestPaidAfterExpiryStillAlerts(t *testing.T) {
	e := newEnv()
	c := e.charge(t, "SOL", "0.5", "atrasado")
	e.clock.Advance(time.Hour)
	if v, _ := e.charges.Get(context.Background(), c.Charge.ID); v.Status != domain.ChargeExpired {
		t.Fatalf("want expired, got %s", v.Status)
	}
	e.chain.Add(apptest.SOLTransfer("sig1", payer, wallet, 500_000_000, c.Charge.Reference), 0)
	out, _ := e.handler.Handle(context.Background(), "sig1")
	if out != app.OutcomeAlert {
		t.Fatalf("out=%s", out)
	}
}

func TestIgnoresFailedAndOutgoingTransactions(t *testing.T) {
	e := newEnv()
	failed := apptest.SOLTransfer("sigF", payer, wallet, 500_000_000)
	failed.Failed = true
	e.chain.Add(failed, 0)
	e.chain.Add(apptest.SOLTransfer("sigOut", wallet, payer, 500_000_000), 0)
	if out, _ := e.handler.Handle(context.Background(), "sigF"); out != app.OutcomeFailedTx {
		t.Fatalf("failed tx: %s", out)
	}
	if out, _ := e.handler.Handle(context.Background(), "sigOut"); out != app.OutcomeOwnTx { // signed by the wallet
		t.Fatalf("outgoing tx: %s", out)
	}
}

func TestNotFinalizedAsksForRetry(t *testing.T) {
	e := newEnv()
	e.chain.Add(apptest.SOLTransfer("sig1", payer, wallet, 500_000_000), 1)
	if _, err := e.handler.Handle(context.Background(), "sig1"); !errors.Is(err, app.ErrNotFinalized) {
		t.Fatalf("want ErrNotFinalized, got %v", err)
	}
	if out, err := e.handler.Handle(context.Background(), "sig1"); err != nil || out != app.OutcomeAlert {
		t.Fatalf("second try: %s %v", out, err)
	}
}
