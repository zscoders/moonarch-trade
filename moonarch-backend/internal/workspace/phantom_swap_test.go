package workspace

import (
	"context"
	"crypto/ed25519"
	"errors"
	"testing"
	"time"

	sol "github.com/gagliardetto/solana-go"
	"moonarch-backend/internal/execution"
	"moonarch-backend/internal/paper"
)

type phantomVenueTest struct {
	signed  []byte
	pending bool
}

func (f *phantomVenueTest) Prepare(_ context.Context, t execution.SwapTerms) (execution.PhantomOrder, error) {
	// Real wallet signature over reproducible fixture bytes.
	wire := make([]byte, 120)
	wire[0] = 1
	copy(wire[65:], []byte(t.Input))
	return execution.PhantomOrder{Wire: wire, Height: 99, Minimum: t.Floor}, nil
}
func (f *phantomVenueTest) Settle(_ context.Context, t execution.SwapTerms, w []byte, _ string, _ int64) (execution.PhantomReceipt, error) {
	if f.pending {
		f.signed = append([]byte{}, w...)
		return execution.PhantomReceipt{}, nil
	}
	return execution.PhantomReceipt{State: "FILLED", Received: t.Floor, Fee: 5000}, nil
}
func TestPhantomDirectTrading(t *testing.T) {
	ctx, open := testSchema(t)
	s := Store{open()}
	defer s.DB.Close()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, subject := range []string{"a", "b"} {
		check(s.CreateOperatorSession(ctx, subject+"-login", subject, subject+"@example.com", time.Now().Add(time.Hour), false))
	}
	w := sol.NewWallet()
	wallet := w.PublicKey().String()
	other := sol.NewWallet().PublicKey().String()
	cfg := WalletTradePlan{Strategy: paper.Policy, Budget: 20_000_000}
	plan, err := s.SetPhantomPlan(ctx, "a", wallet, cfg, true)
	check(err)
	_, err = s.SetPhantomPlan(ctx, "b", other, cfg, true)
	check(err)
	if _, err = s.SetPhantomPlan(ctx, "b", wallet, cfg, true); !errors.Is(err, ErrPlanChanged) {
		t.Fatal("cross-account plan", err)
	}
	if _, err = s.SetPhantomPlan(ctx, "a", wallet, WalletTradePlan{Strategy: paper.Policy, Budget: 50_000_001}, true); !errors.Is(err, ErrTradePlan) {
		t.Fatal("over budget", err)
	}
	v := &phantomVenueTest{}
	q := CycleQuote{}
	SeedPaperCandidate(t, s, ctx)
	offer, err := s.NextPhantomSwap(ctx, "a", wallet, plan.Revision, q, v)
	check(err)
	if offer.Wire == nil || offer.Side != "BUY" {
		t.Fatalf("missing buy: %+v", offer)
	}
	sign := func(o PhantomOffer) []byte {
		wire := append([]byte{}, o.Wire...)
		copy(wire[1:65], ed25519.Sign(ed25519.PrivateKey(w.PrivateKey), wire[65:]))
		return wire
	}
	signed := sign(offer)
	if err = s.AcceptPhantomSwap(ctx, "b", other, offer.ID, signed); !errors.Is(err, ErrPlanChanged) {
		t.Fatal("cross-account signature", err)
	}
	mutated := append([]byte{}, signed...)
	mutated[68] ^= 1
	if err = s.AcceptPhantomSwap(ctx, "a", wallet, offer.ID, mutated); !errors.Is(err, execution.ErrPolicy) {
		t.Fatal("modified transaction", err)
	}
	check(s.AcceptPhantomSwap(ctx, "a", wallet, offer.ID, signed))
	if err = s.AcceptPhantomSwap(ctx, "a", wallet, offer.ID, signed); !errors.Is(err, ErrPlanChanged) {
		t.Fatal("duplicate order", err)
	}
	v.pending = true
	check(s.SettleNextPhantom(ctx, v))
	check(s.DB.Close())
	s.DB = open()
	defer s.DB.Close()
	v.pending = false
	check(s.SettleNextPhantom(ctx, v))
	sell, err := s.NextPhantomSwap(ctx, "a", wallet, plan.Revision, CycleQuote{positive: true}, v)
	check(err)
	if sell.Side != "SELL" || sell.Amount != offer.Minimum {
		t.Fatalf("missing exit: %+v", sell)
	}
	_, err = s.SetPhantomPlan(ctx, "a", wallet, cfg, false)
	check(err)
	if err = s.AcceptPhantomSwap(ctx, "a", wallet, sell.ID, sign(sell)); !errors.Is(err, ErrPlanChanged) {
		t.Fatal("accepted signature after stop", err)
	}
	plan, err = s.SetPhantomPlan(ctx, "a", wallet, cfg, true)
	check(err)
	sell, err = s.NextPhantomSwap(ctx, "a", wallet, plan.Revision, CycleQuote{positive: true}, v)
	check(err)
	check(s.AcceptPhantomSwap(ctx, "a", wallet, sell.ID, sign(sell)))
	check(s.SettleNextPhantom(ctx, v))
	history, err := s.PhantomHistory(ctx, "a", wallet)
	check(err)
	if len(history) != 3 || history[0].State != "FILLED" || history[2].State != "FILLED" {
		t.Fatal(history)
	}
	history, err = s.PhantomHistory(ctx, "b", wallet)
	check(err)
	if len(history) != 0 {
		t.Fatal("cross-account history", history)
	}
}

func TestPhantomStrategySignals(t *testing.T) {
	ctx, open := testSchema(t)
	s := Store{open()}
	defer s.DB.Close()
	id := SeedPaperCandidate(t, s, ctx)
	var mint string
	if err := s.DB.QueryRowContext(ctx, "SELECT mint FROM token_security_snapshots WHERE id=$1", id).Scan(&mint); err != nil {
		t.Fatal(err)
	}
	detail, err := s.Token(ctx, mint, id)
	if err != nil {
		t.Fatal(err)
	}
	evidence := detail.Evidence
	buys, sells := int64(2), int64(1)
	evidence.Pair.Txns = map[string]struct{ Buys, Sells *int64 }{"m5": {&buys, &sells}}
	evidence.ReverseAtMinimum = true
	evidence.Quotes[1].Order.InAmount = evidence.Quotes[0].Order.OtherAmountThreshold
	if err = s.saveScreen(ctx, detail.Discovery, evidence, id); err != nil {
		t.Fatal(err)
	}
	if err = s.DB.QueryRowContext(ctx, "SELECT max(id) FROM token_security_snapshots").Scan(&id); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{paper.Policy, paper.SamplePolicy, paper.CandidatePolicy} {
		sig, err := s.phantomEntry(ctx, sol.NewWallet().PublicKey().String(), WalletTradePlan{Strategy: p}, CycleQuote{})
		if err != nil {
			t.Fatal(err)
		}
		if p == paper.CandidatePolicy {
			if sig.side != "" {
				t.Fatal("model buy issued without a causal prediction")
			}
			continue
		}
		if sig.side != "BUY" {
			t.Fatal(p, sig)
		}
	}
	_, err = s.DB.ExecContext(ctx, `INSERT INTO research_runs(id,screen_through,quote_through,created_at,report,artifact)
 VALUES('historical',0,0,now()-interval '1 day',jsonb_build_object('manifest',jsonb_build_object('policy',$1::text)),'{}')`, paper.CandidatePolicy)
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.DB.ExecContext(ctx, `INSERT INTO research_predictions VALUES('historical',$1,jsonb_build_object('mint',$2::text,'action','BUY','reason','QUALIFIED'))`, id, mint)
	if err != nil {
		t.Fatal(err)
	}
	sig, err := s.phantomEntry(ctx, sol.NewWallet().PublicKey().String(), WalletTradePlan{Strategy: paper.CandidatePolicy}, CycleQuote{})
	if err != nil || sig.side != "BUY" {
		t.Fatal("expected model BUY", sig, err)
	}
}
