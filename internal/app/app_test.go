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
	if sol.SolanaPayURL != "solana:"+wallet+"?amount=0.5&reference=Ref0001&label=Live%20do%20Afonso" {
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

func TestSolanaPayLabelEncodesSpacesAsPercent20(t *testing.T) {
	st := app.DefaultSettings()
	st.WalletAddress = wallet
	st.LiveLabel = "Live do Afonso & cia + 1"
	c := domain.Charge{Amount: domain.Amount{Asset: domain.SOL, Units: 500_000_000}, Reference: "Ref"}
	got := app.SolanaPayURL(c, st)
	if !strings.HasSuffix(got, "&label=Live%20do%20Afonso%20%26%20cia%20%2B%201") {
		t.Fatalf("label: %s", got)
	}
}

func TestAnonymousChargeReachesOverlayAsAnonymousAndIsPaid(t *testing.T) {
	for _, name := range []string{"", "Anônimo"} {
		e := newEnv()
		v, err := e.charges.Create(context.Background(), app.CreateChargeInput{DonorName: name, Message: "segredo", Asset: "SOL", Amount: "0.5"})
		if err != nil {
			t.Fatalf("%q: %v", name, err)
		}
		if !v.Charge.Anonymous() || v.Charge.Message != "" {
			t.Fatalf("%q: charge should be anonymous without message: %+v", name, v.Charge)
		}
		e.chain.Add(apptest.SOLTransfer("sig1", payer, wallet, 500_000_000, v.Charge.Reference), 0)
		if out, err := e.handler.Handle(context.Background(), "sig1"); err != nil || out != app.OutcomeAlert {
			t.Fatalf("%q: out=%s err=%v", name, out, err)
		}
		al := e.alerts(t)
		if len(al) != 1 || !al[0].Anonymous || al[0].DonorName != "" || al[0].Message != "" {
			t.Fatalf("%q: want anonymous alert, got %+v", name, al)
		}
		d, _ := e.store.GetDonation(context.Background(), "sig1")
		if !d.Anonymous || d.ChargeID != v.Charge.ID {
			t.Fatalf("%q: donation should be anonymous and linked to the charge: %+v", name, d)
		}
		if got, _ := e.charges.Get(context.Background(), v.Charge.ID); got.Status != domain.ChargePaid {
			t.Fatalf("%q: charge status %s", name, got.Status)
		}
	}
}

func confirmingEnv(perSecond int) (*env, *[]string) {
	e := newEnv()
	var seen []string
	e.settings.ConfirmCheckInterval = 3 * time.Second
	e.settings.ConfirmChecksPerSecond = perSecond
	e.charges.Settings = e.settings
	e.charges.Chain = e.chain
	e.charges.OnSeen = func(sig string) { seen = append(seen, sig) }
	return e, &seen
}

func TestChargeReadsConfirmingWhenPaymentSeenButNotFinalized(t *testing.T) {
	e, seen := confirmingEnv(5)
	ctx := context.Background()
	c := e.charge(t, "SOL", "0.5", "oi")
	if v, _ := e.charges.Get(ctx, c.Charge.ID); v.Status != domain.ChargePending {
		t.Fatalf("nothing on chain yet: %s", v.Status)
	}
	e.clock.Advance(3 * time.Second)
	e.chain.Add(apptest.SOLTransfer("sig1", payer, wallet, 500_000_000, c.Charge.Reference), 5) // confirmed, not finalized
	v, _ := e.charges.Get(ctx, c.Charge.ID)
	if v.Status != domain.ChargeConfirming {
		t.Fatalf("want confirming, got %s", v.Status)
	}
	if len(*seen) != 1 || (*seen)[0] != "sig1" {
		t.Fatalf("the seen signature should be handed to the ingestor: %v", *seen)
	}
	calls := e.chain.ConfirmedCalls()
	e.clock.Advance(time.Second)
	if v, _ := e.charges.Get(ctx, c.Charge.ID); v.Status != domain.ChargeConfirming {
		t.Fatalf("still confirming, got %s", v.Status)
	}
	if e.chain.ConfirmedCalls() != calls {
		t.Fatal("once seen, the chain is not asked again")
	}
	if _, err := e.handler.Handle(ctx, "sig1"); !errors.Is(err, app.ErrNotFinalized) {
		t.Fatalf("not finalized yet: %v", err)
	}
	e.chain.Add(apptest.SOLTransfer("sig1", payer, wallet, 500_000_000, c.Charge.Reference), 0)
	if _, err := e.handler.Handle(ctx, "sig1"); err != nil {
		t.Fatal(err)
	}
	if v, _ := e.charges.Get(ctx, c.Charge.ID); v.Status != domain.ChargePaid {
		t.Fatalf("want paid, got %s", v.Status)
	}
}

func TestConfirmingLookupIsThrottled(t *testing.T) {
	e, _ := confirmingEnv(1)
	ctx := context.Background()
	a := e.charge(t, "SOL", "0.5", "")
	b := e.charge(t, "SOL", "0.5", "")
	_, _ = e.charges.Get(ctx, a.Charge.ID)
	_, _ = e.charges.Get(ctx, a.Charge.ID)
	if n := e.chain.ConfirmedCalls(); n != 1 {
		t.Fatalf("one lookup per charge per interval, got %d", n)
	}
	_, _ = e.charges.Get(ctx, b.Charge.ID)
	if n := e.chain.ConfirmedCalls(); n != 1 {
		t.Fatalf("global budget of 1 per second, got %d lookups", n)
	}
	e.clock.Advance(3 * time.Second)
	_, _ = e.charges.Get(ctx, b.Charge.ID)
	_, _ = e.charges.Get(ctx, a.Charge.ID)
	if n := e.chain.ConfirmedCalls(); n != 2 {
		t.Fatalf("next second: one more lookup, got %d", n)
	}
}

func TestConfirmingIgnoresFailedTransactionsAndChainErrors(t *testing.T) {
	e, seen := confirmingEnv(5)
	ctx := context.Background()
	c := e.charge(t, "SOL", "0.5", "")
	failed := apptest.SOLTransfer("sigF", payer, wallet, 500_000_000, c.Charge.Reference)
	failed.Failed = true
	e.chain.Add(failed, 5)
	if v, _ := e.charges.Get(ctx, c.Charge.ID); v.Status != domain.ChargePending || len(*seen) != 0 {
		t.Fatalf("a failed transaction is not a payment: %s %v", v.Status, *seen)
	}
	e.chain.FailConfirmed(errors.New("rpc down"))
	e.clock.Advance(3 * time.Second)
	if v, err := e.charges.Get(ctx, c.Charge.ID); err != nil || v.Status != domain.ChargePending {
		t.Fatalf("a chain error keeps the last status: %s %v", v.Status, err)
	}
}

func TestConfirmingLookupOffWithoutChainOrBudget(t *testing.T) {
	e, _ := confirmingEnv(0)
	c := e.charge(t, "SOL", "0.5", "")
	e.chain.Add(apptest.SOLTransfer("sig1", payer, wallet, 500_000_000, c.Charge.Reference), 5)
	if v, _ := e.charges.Get(context.Background(), c.Charge.ID); v.Status != domain.ChargePending || e.chain.ConfirmedCalls() != 0 {
		t.Fatalf("CONFIRM_CHECKS_PER_SECOND=0 turns the lookup off: %s", v.Status)
	}
}
