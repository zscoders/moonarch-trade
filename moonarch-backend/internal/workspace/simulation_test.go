package workspace

import (
	"encoding/json"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"moonarch-backend/internal/paper"
	"moonarch-backend/internal/shield"
)

func TestSimulationAccountsTradeAndCompoundIndependently(t *testing.T) {
	ctx, open := testSchema(t)
	s := Store{DB: open()}
	defer s.DB.Close()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	original := SeedPaperCandidate(t, s, ctx)
	var mint string
	check(s.DB.QueryRowContext(ctx, "SELECT mint FROM token_security_snapshots WHERE id=$1", original).Scan(&mint))
	d, err := s.Token(ctx, mint, original)
	check(err)
	e := d.Evidence
	e.Trace = nil
	buys, sells := int64(2), int64(1)
	e.Pair.Txns = map[string]struct{ Buys, Sells *int64 }{"m5": {&buys, &sells}}
	e.ReverseAtMinimum = true
	e.Quotes[1].Order.InAmount = e.Quotes[0].Order.OtherAmountThreshold
	impact := 0.8
	e.Quotes[1].Order.PriceImpact = &impact
	r := shield.Evaluate(d.Discovery, e)
	if r.Verdict != "BLOCK" || !paper.SampleProbe(r, e) {
		t.Fatalf("invalid sample fixture: %+v", r)
	}
	for _, g := range []shield.Gate{
		{Code: "TOP10_CONCENTRATION", Status: "RISK"}, {Code: "NO_ROUTE", Status: "RISK"},
		{Code: "MINT_AUTHORITY", Status: "RISK"}, {Code: "MYSTERY", Status: "UNKNOWN"},
	} {
		risk := r
		risk.Gates = append(append([]shield.Gate{}, r.Gates...), g)
		if paper.SampleProbe(risk, e) {
			t.Fatal("accepted", g.Code)
		}
	}
	if paper.SampleReady(r, e, e.DecisionAt.Add(91*time.Second)) {
		t.Fatal("stale sample")
	}
	t.Run("early momentum covers costs with strict linked quotes", func(t *testing.T) {
		early := e
		early.Quotes = append([]shield.Quote(nil), e.Quotes...)
		early.Pair.PairCreatedAt = early.PairAt.Add(-7 * time.Minute).UnixMilli()
		early.Pair.PriceChange = map[string]float64{"m5": 7.3}
		lowImpact := .3
		for i := range early.Quotes {
			early.Quotes[i].Order.PriceImpact = &lowImpact
		}
		report := shield.Evaluate(d.Discovery, early)
		if !paper.SampleProbe(report, early) || paper.Assess(report, early, true, early.DecisionAt).InProfile() {
			t.Fatalf("early research probe: %+v", report)
		}
		repriced := early.Quotes[1]
		repriced.Order.OutAmount, repriced.Order.OtherAmountThreshold = "991000", "990000"
		if _, ok := paper.SizedEntryQuotes(early.Quotes[0], repriced, r.Mint, paper.Notional, early.DecisionAt); !ok {
			t.Fatal("fixture must pass the ordinary round-trip cost budget")
		}
		if _, ok := paper.MomentumEntryQuotes(early.Quotes[0], repriced, r.Mint, paper.Notional, early.DecisionAt, 1.1); ok {
			t.Fatal("accepted a five-minute gain below the refreshed cost including both fees")
		}
		early.Pair.PriceChange["m5"] = .001
		if paper.SampleProbe(report, early) {
			t.Fatal("momentum did not cover round trip")
		}
		early.Pair.PairCreatedAt = early.PairAt.Add(-29*time.Minute - 50*time.Second).UnixMilli()
		if paper.SampleReady(report, early, early.DecisionAt.Add(20*time.Second)) {
			t.Fatal("a delayed decision crossed the age gate without a fresh observation")
		}
		early.Pair.PriceChange["m5"] = 7.3
		early.Quotes[1].Order.PriceImpact = &impact
		if paper.SampleProbe(report, early) {
			t.Fatal("high impact early quote")
		}
		early.Quotes[1].Order.PriceImpact = &lowImpact
		early.Pair.PairCreatedAt = early.PairAt.Add(-4 * time.Minute).UnixMilli()
		if paper.SampleProbe(report, early) {
			t.Fatal("incomplete five-minute history")
		}
	})
	check(s.saveScreen(ctx, d.Discovery, e, original))
	var engines []Simulator
	for _, mode := range []string{"PAPER", "SHADOW"} {
		session, err := s.Session(ctx, mode)
		check(err)
		if session.SigningAllowed || !session.AutoCompounding {
			t.Fatal(session)
		}
		engine := Simulator{s, session.ID}
		check(engine.AuditPaper(ctx, true))
		check(engine.exitTick(ctx, CycleQuote{}))
		for _, cmd := range []PaperCommand{{Action: "set-strategy", Strategy: paper.SamplePolicy, Expected: 1}, {Action: "resume", Expected: 2}} {
			cmd.Key, cmd.Session = uuid.NewString(), session.ID
			check(s.Command(ctx, cmd))
		}
		engines = append(engines, engine)
	}
	var workers sync.WaitGroup
	for _, engine := range engines {
		for range 2 {
			workers.Go(func() {
				if err := engine.entry(ctx, CycleQuote{}); err != nil {
					t.Error(err)
				}
			})
		}
	}
	workers.Wait()
	for _, engine := range engines {
		check(engine.exitTick(ctx, CycleQuote{}))
		book, err := s.Portfolio(ctx, engine.SessionID)
		check(err)
		if book.Active != 1 || book.LocalDecisions != 1 || *book.Cash != "7000000" {
			t.Fatalf("missing isolated entry: %+v", book)
		}
		var positions []struct{ Policy string }
		check(json.Unmarshal(book.Rows, &positions))
		if len(positions) != 1 || positions[0].Policy != paper.SamplePolicy {
			t.Fatal(positions)
		}
	}
	shadow := engines[1]
	check(shadow.exitTick(ctx, CycleQuote{positive: true}))
	check(shadow.exitTick(ctx, CycleQuote{}))
	check(shadow.AuditPaper(ctx, false))
	book, err := s.Portfolio(ctx, shadow.SessionID)
	check(err)
	if book.Closed != 1 || *book.Realized != "48000" || *book.Reserve != "20009600" || book.Growth.NextEntry != 1004800 || book.Fault != "" {
		t.Fatalf("shadow allocation: %+v", book)
	}
	p, err := s.Portfolio(ctx, engines[0].SessionID)
	check(err)
	if p.Active != 1 || p.Closed != 0 || *p.Realized != "0" || *p.Reserve != "20000000" {
		t.Fatal("settlement crossed accounts")
	}
}
