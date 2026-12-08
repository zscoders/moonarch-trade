package workspace

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"sync"
	"testing"
	"time"

	"moonarch-backend/internal/market"
	"moonarch-backend/internal/shield"
)

func fixtureKey(label string) string {
	b := sha256.Sum256([]byte(label))
	return shield.PublicKey(b[:])
}

// Seed archived observations rather than a PASS verdict. Both the current
// snapshot and the six older wallet swaps run through the production evaluator.
func SeedPaperCandidate(t *testing.T, s Store, ctx context.Context) int64 {
	return seedPaperCandidateAt(t, s, ctx, time.Now().UTC().Truncate(time.Microsecond))
}
func seedPaperCandidateAt(t *testing.T, s Store, ctx context.Context, now time.Time) int64 {
	t.Helper()
	raw, err := os.ReadFile("testdata/ar_shield_paper.json")
	if err != nil {
		t.Fatal(err)
	}
	var f struct {
		Discovery shield.Candidate
		Evidence  shield.Evidence
	}
	if err = json.Unmarshal(raw, &f); err != nil {
		t.Fatal(err)
	}
	c, e := f.Discovery, f.Evidence
	c.ObservedAt = now.Add(-time.Hour)
	e.Pair.PairCreatedAt = c.ObservedAt.UnixMilli()
	price, score := 2_000_000., 85.
	e.Pair.MarketCap = &price
	e.Stats.OrganicScore = &score
	e.Pair.PriceChange = map[string]float64{"m5": 2, "h1": 9}
	for i := range 500 {
		e.Holders.Rows = append(e.Holders.Rows, shield.Holder{Address: fixtureKey(fmt.Sprint("account", i)), Owner: fixtureKey(fmt.Sprint("owner", i)), Amount: "1"})
	}
	c.Pair.BaseToken.Symbol = "PAPER-FIXTURE"
	e.Pair.BaseToken.Symbol = c.Pair.BaseToken.Symbol
	pair, _ := json.Marshal(c.Pair)
	cp, err := s.checkpoint(ctx, "discovery")
	if err != nil {
		t.Fatal(err)
	}
	if err = s.commit(ctx, "discovery", cp, c.ObservedAt, market.Batch{Events: []market.Event{{Key: c.Pair.PairAddress, Kind: "pool.discovered", Payload: pair}}}, nil); err != nil {
		t.Fatal(err)
	}
	if err = s.DB.QueryRowContext(ctx, "SELECT sequence FROM market_events WHERE kind='pool.discovered' AND payload->>'pairAddress'=$1", c.Pair.PairAddress).Scan(&c.Sequence); err != nil {
		t.Fatal(err)
	}
	trace := e.Trace
	ix := &trace.Transaction.Message.Instructions[0]
	for k := range 2 {
		addr := fixtureKey(fmt.Sprint("swap-account", k))
		ix.Accounts[5+k] = addr
		trace.Transaction.Message.AccountKeys = append(trace.Transaction.Message.AccountKeys, struct {
			Pubkey string `json:"pubkey"`
		}{addr})
		n := 2 + k
		b := shield.Balance{AccountIndex: &n, Mint: ix.Accounts[3+k]}
		b.UiTokenAmount.Amount = "1000"
		trace.Meta.PreTokenBalances = append(trace.Meta.PreTokenBalances, b)
		trace.Meta.PostTokenBalances = append(trace.Meta.PostTokenBalances, b)
	}
	var prev int64
	if err = s.DB.QueryRowContext(ctx, "SELECT coalesce(max(id),0) FROM token_security_snapshots WHERE discovery=$1", c.Sequence).Scan(&prev); err != nil {
		t.Fatal(err)
	}
	for i := range 7 {
		buy := i%2 == 0
		kind := "buy"
		if !buy {
			kind = "sell"
		}
		digest := sha256.Sum256([]byte("global:" + kind))
		ix.Data = shield.PublicKey(append(digest[:8:8], make([]byte, 16)...))
		base, quote := "1100", "900"
		if !buy {
			base, quote = "900", "1130"
		}
		trace.Meta.PostTokenBalances[2].UiTokenAmount.Amount = base
		trace.Meta.PostTokenBalances[3].UiTokenAmount.Amount = quote
		at := now.Add(time.Duration(i-6) * time.Second)
		trace.Slot = uint64(90 + i)
		trace.BlockTime = at.Unix()
		trace.Transaction.Signatures[0] = fmt.Sprint("paper-fixture-", i)
		e.DecisionAt = at
		e.Stats.UpdatedAt = at
		e.PairAt = at
		e.ChainAt = at
		e.HoldersAt = at
		for j := range e.Quotes {
			e.Quotes[j].ReceivedAt = at
		}
		if r := shield.Evaluate(c, e); r.Verdict != "PASS" {
			t.Fatalf("fixture gate: %+v", r.Gates)
		}
		if err = s.saveScreen(ctx, c, e, prev); err != nil {
			t.Fatal(err)
		}
		if err = s.DB.QueryRowContext(ctx, "SELECT max(id) FROM token_security_snapshots WHERE discovery=$1", c.Sequence).Scan(&prev); err != nil {
			t.Fatal(err)
		}
	}
	return prev
}

type CycleQuote struct {
	positive      bool
	unavailable   bool
	expired       bool
	sellMinimum   string
	reverseImpact *float64
}

func (q CycleQuote) PaperQuote(_ context.Context, in, out, amount string) (shield.Quote, error) {
	var v shield.Quote
	if q.unavailable {
		return v, market.Issue("NO_ROUTE")
	}
	impact := 0.1
	v.ReceivedAt = time.Now().UTC()
	if q.expired {
		v.ReceivedAt = v.ReceivedAt.Add(-3 * time.Second)
	}
	v.Order.InputMint = in
	v.Order.OutputMint = out
	v.Order.InAmount = amount
	v.Order.PriceImpact = &impact
	v.Order.SwapMode = "ExactIn"
	v.Order.RequestID = "quote-" + in
	v.Order.OtherAmountThreshold = "9990"
	v.Order.OutAmount = "10000"
	if out == shield.USDC {
		if q.reverseImpact != nil {
			v.Order.PriceImpact = q.reverseImpact
		}
		v.Order.OutAmount = "1000000"
		v.Order.OtherAmountThreshold = "998000"
		if q.positive {
			v.Order.OutAmount = "1051000"
			v.Order.OtherAmountThreshold = "1050000"
		}
		if q.sellMinimum != "" {
			v.Order.OutAmount = q.sellMinimum
			v.Order.OtherAmountThreshold = q.sellMinimum
		}
	}
	return v, nil
}

func TestPaperCycleRecovery(t *testing.T) {
	ctx, open := testSchema(t)
	db := open()
	s := Store{db}
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	restart := func() {
		t.Helper()
		check(s.DB.Close())
		s = Store{open()}
		check(paperSimulator(t, s).AuditPaper(ctx, true))
	}
	defer func() { s.DB.Close() }()
	state := func(want string) {
		t.Helper()
		var got string
		check(s.DB.QueryRowContext(ctx, "SELECT state FROM paper_positions").Scan(&got))
		if got != want {
			t.Fatalf("state %s want %s", got, want)
		}
	}
	session, err := s.Session(ctx, "PAPER")
	check(err)
	check(paperSimulator(t, s).AuditPaper(ctx, true))
	check(paperSimulator(t, s).exitTick(ctx, CycleQuote{}))
	cmd := PaperCommand{Session: session.ID, Key: "a73d4111-d6fe-4578-941d-053675ad696a", Action: "resume", Expected: 1}
	check(s.Command(ctx, cmd))
	check(s.Command(ctx, cmd))
	SeedPaperCandidate(t, s, ctx)
	var workers sync.WaitGroup
	for range 2 {
		workers.Go(func() {
			if err := paperSimulator(t, s).entry(ctx, CycleQuote{}); err != nil {
				t.Error(err)
			}
		})
	}
	workers.Wait()
	state("BUY_PENDING")
	restart()
	check(paperSimulator(t, s).exitTick(ctx, CycleQuote{}))
	state("OPEN")
	restart()
	check(paperSimulator(t, s).exitTick(ctx, CycleQuote{unavailable: true}))
	state("STRANDED")
	restart()
	snap, err := s.Portfolio(ctx, session.ID)
	check(err)
	if snap.Equity != nil || snap.Active != 1 {
		t.Fatal("unavailable route valued as cash", snap)
	}
	_, err = s.DB.ExecContext(ctx, "UPDATE paper_positions SET next_check=now()")
	check(err)
	check(paperSimulator(t, s).exitTick(ctx, CycleQuote{expired: true}))
	state("STRANDED")
	_, err = s.DB.ExecContext(ctx, "UPDATE paper_positions SET next_check=now()")
	check(err)
	check(paperSimulator(t, s).exitTick(ctx, CycleQuote{positive: true}))
	state("EXIT_PENDING")
	restart()
	for range 3 {
		workers.Go(func() {
			if err := paperSimulator(t, s).exitTick(ctx, CycleQuote{}); err != nil {
				t.Error(err)
			}
		})
	}
	workers.Wait()
	state("CLOSED")
	restart()
	check(paperSimulator(t, s).AuditPaper(ctx, false))
	snap, err = s.Portfolio(ctx, session.ID)
	check(err)
	if snap.Fault != "" || snap.Active != 0 || snap.Closed != 1 || *snap.Equity != "30048000" || *snap.Realized != "48000" || *snap.Expenses != "2000" {
		t.Fatalf("incorrect closed snapshot %+v", snap)
	}
	var n int
	var residual string
	check(s.DB.QueryRowContext(ctx, "SELECT count(*),sum(token_delta)::text FROM paper_ledger").Scan(&n, &residual))
	if n != 2 || residual != "0" {
		t.Fatalf("ledger %d residual %s", n, residual)
	}
	if *snap.Cash != "8035600" || *snap.Reserve != "20009600" || *snap.Fees != "2002800" {
		t.Fatalf("incorrect profit allocation %+v", snap)
	}
	closed, err := s.TradePage(ctx, session.ID, "CLOSED", 0, nil)
	check(err)
	if closed.Count != 1 {
		t.Fatal("closed trade missing from history")
	}
	id := SeedPaperCandidate(t, s, ctx)
	check(paperSimulator(t, s).entry(ctx, CycleQuote{}))
	var reason string
	check(s.DB.QueryRowContext(ctx, "SELECT reason FROM paper_decisions WHERE screen_id=$1", id).Scan(&reason))
	if reason != "SIGNAL_ALREADY_TRADED" {
		t.Fatal("repeated finalized swap", reason)
	}
	// A transfer between accounts still balances overall. Check the individual allocations.
	_, err = s.DB.ExecContext(ctx, "UPDATE paper_ledger SET cash_delta=cash_delta-1,reserve_delta=reserve_delta+1 WHERE side='SELL'")
	check(err)
	check(paperSimulator(t, s).AuditPaper(ctx, true))
	snap, err = s.Portfolio(ctx, session.ID)
	check(err)
	if snap.Fault != "LEDGER_MISMATCH" || snap.State != "PAUSED" {
		t.Fatalf("ledger corruption missed: %s %s", snap.Fault, snap.State)
	}
	shadow, err := s.Session(ctx, "SHADOW")
	check(err)
	other, err := s.Portfolio(ctx, shadow.ID)
	check(err)
	if other.Equity == nil || *other.Equity != "30000000" || other.Closed != 0 || string(other.Ledger) != "[]" {
		t.Fatal("shadow isolation")
	}
}
