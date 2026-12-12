package workspace

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"
	"moonarch-backend/internal/market"
	"moonarch-backend/internal/paper"
	"moonarch-backend/internal/shield"
)

func TestBlitz24Exit(t *testing.T) {
	now := time.Now()
	p := exposure{Profile: exitBlitz24Profile, Notional: 10_000_000, BuyFee: paper.Fee, Opened: now}
	for _, tc := range []struct {
		net     int64
		seconds int
		reason  string
	}{
		{4_999_999, 2, ""}, {5_000_000, 2, "TAKE_PROFIT"}, {-200_000, 20, "STOP_LOSS"}, {0, 100, "TIME_LIMIT"},
	} {
		if got := p.priceExit(tc.net, false, now.Add(time.Duration(tc.seconds)*time.Second)); got != tc.reason {
			t.Fatalf("%+v: got %s", tc, got)
		}
	}
}

func TestBlitz24CompoundingAndDeadline(t *testing.T) {
	ctx, open := testSchema(t)
	s := Store{open()}
	defer s.DB.Close()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	book, err := s.Session(ctx, "PAPER_BLITZ_24H")
	check(err)
	sim := Simulator{s, book.ID}
	check(sim.AuditPaper(ctx, true))
	check(sim.exitTick(ctx, CycleQuote{}))
	id := SeedPaperCandidate(t, s, ctx)
	var mint string
	check(s.DB.QueryRowContext(ctx, "SELECT mint FROM token_security_snapshots WHERE id=$1", id).Scan(&mint))
	d, err := s.Token(ctx, mint, id)
	check(err)
	ev := d.Evidence
	buys, sells := int64(8), int64(1)
	ev.Pair.Txns = map[string]struct{ Buys, Sells *int64 }{"m5": {&buys, &sells}}
	ev.ReverseAtMinimum = true
	ev.Quotes[1].Order.InAmount = ev.Quotes[0].Order.OtherAmountThreshold
	step := 0
	next := func() {
		t.Helper()
		now := time.Now().UTC().Truncate(time.Microsecond)
		ev.DecisionAt, ev.PairAt, ev.ChainAt, ev.Stats.UpdatedAt, ev.HoldersAt = now, now, now, now, now
		for j := range ev.Quotes {
			ev.Quotes[j].ReceivedAt = now
		}
		ev.Quotes[0].Order.RequestID = uuid.NewString()
		ev.Quotes[1].Parent = ev.Quotes[0].Order.RequestID
		snapshot := ev
		snapshot.Quotes = append([]shield.Quote(nil), ev.Quotes...)
		switch step {
		case 0, 1:
			snapshot.Quotes = snapshot.Quotes[:step]
			snapshot.Issues = map[string]string{"quotes": "RATE_LIMITED"}
		case 2:
			snapshot.Quotes[1].Order.OtherAmountThreshold = "940000"
		case 3:
			impact := 1.25
			snapshot.Quotes[0].Order.PriceImpact = &impact
		}
		if step < 4 {
			r := shield.Evaluate(d.Discovery, snapshot)
			if paper.SampleReady(r, snapshot, now) || !paper.BlitzRequoteReady(r, snapshot, now) {
				t.Fatalf("step %d: %+v", step, r.Gates)
			}
			young := snapshot
			young.Pair.PairCreatedAt = now.Add(-12 * time.Minute).UnixMilli()
			if paper.BlitzRequoteReady(r, young, now) || paper.BlitzRequoteReady(r, snapshot, now.Add(91*time.Second)) {
				t.Fatal("accepted young or stale pool")
			}
		}
		step++
		check(s.saveScreen(ctx, d.Discovery, snapshot, id))
		check(s.DB.QueryRowContext(ctx, "SELECT max(id) FROM token_security_snapshots").Scan(&id))
	}
	// A throttled small probe must never excuse a bad actual-size quote.
	next()
	check(sim.agentEntry(ctx, &agentQuotes{q: CycleQuote{sellMinimum: "9500000"}}))
	var rejected string
	check(s.DB.QueryRowContext(ctx, "SELECT reason FROM paper_decisions WHERE session_id=$1 AND screen_id=$2 AND action='REJECTED'", book.ID, id).Scan(&rejected))
	if rejected != "STALE_OR_UNECONOMIC_QUOTE" {
		t.Fatal("unexpected decision", rejected)
	}
	step = 0
	var balance int64 = 30_000_000
	for i := 0; i < 5; i++ {
		next()
		size := balance / 3
		q := &countAgentQuotes{CycleQuote: CycleQuote{sellMinimum: fmt.Sprint(size - 5000)}}
		check(sim.agentEntry(ctx, &agentQuotes{q: q}))
		var action, reason string
		check(s.DB.QueryRowContext(ctx, "SELECT action,reason FROM paper_decisions WHERE session_id=$1 AND screen_id=$2", book.ID, id).Scan(&action, &reason))
		if action != "BUY" || q.calls.Load() != 2 {
			t.Fatalf("step %d %s %s requests %d", i, action, reason, q.calls.Load())
		}
		check(sim.exitTick(ctx, q))
		gain := (size + 1) / 2
		if i == 1 {
			gain = -size / 40
		}
		check(sim.exitTick(ctx, CycleQuote{sellMinimum: fmt.Sprint(size + gain + 2*paper.Fee)}))
		check(sim.exitTick(ctx, q))
		check(sim.AuditPaper(ctx, false))
		check(s.DB.QueryRowContext(ctx, "SELECT exit_reason FROM paper_positions WHERE session_id=$1 AND screen_id=$2", book.ID, id).Scan(&reason))
		if reason != "TAKE_PROFIT" && reason != "STOP_LOSS" {
			t.Fatal("unexpected exit", i, reason)
		}
		balance += gain
		board, err := s.AgentBoard(ctx)
		check(err)
		var run struct {
			Settled, NextEntry int64
			Closed, Entries10m int
			Fault              string
		}
		check(json.Unmarshal(board.Blitz24, &run))
		if run.Fault != "" || run.Settled != balance || run.Closed != i+1 || run.Entries10m != i+1 || run.NextEntry != balance/3 || board.Evaluated != 0 {
			t.Fatalf("step %d %+v", i, run)
		}
	}
	next()
	q := new(countAgentQuotes)
	check(sim.agentEntry(ctx, &agentQuotes{q: q}))
	var reason string
	check(s.DB.QueryRowContext(ctx, "SELECT reason FROM paper_decisions WHERE session_id=$1 AND screen_id=$2", book.ID, id).Scan(&reason))
	if reason != "ENTRY_LIMIT_10M" || q.calls.Load() != 0 {
		t.Fatal(reason, q.calls.Load())
	}
	_, err = s.DB.ExecContext(ctx, "UPDATE paper_positions SET opened_at=opened_at-interval '11 minutes' WHERE session_id=$1", book.ID)
	check(err)
	size, reason, err := blitzTicket(ctx, s.DB, book.ID)
	check(err)
	if size != balance/3 || reason != "" {
		t.Fatal(size, reason)
	}
	next()
	check(sim.agentEntry(ctx, &agentQuotes{q: CycleQuote{sellMinimum: fmt.Sprint(size - 5000)}}))
	check(sim.exitTick(ctx, CycleQuote{}))
	_, err = s.DB.ExecContext(ctx, "UPDATE paper_agent_v2 SET started_at=now()-interval '25 hours' WHERE session_id=$1", book.ID)
	check(err)
	check(sim.exitTick(ctx, CycleQuote{unavailable: true}))
	_, err = s.DB.ExecContext(ctx, "UPDATE paper_positions SET next_check=now() WHERE session_id=$1", book.ID)
	check(err)
	check(sim.exitTick(ctx, CycleQuote{sellMinimum: fmt.Sprint(size)}))
	check(sim.exitTick(ctx, CycleQuote{}))
	check(s.DB.QueryRowContext(ctx, "SELECT exit_reason FROM paper_positions WHERE session_id=$1 AND screen_id=$2 AND state='CLOSED'", book.ID, id).Scan(&reason))
	if reason != "EXPERIMENT_ENDED" {
		t.Fatal(reason)
	}
	next()
	check(sim.agentEntry(ctx, &agentQuotes{q: q}))
	var count int
	check(s.DB.QueryRowContext(ctx, "SELECT count(*) FROM paper_decisions WHERE session_id=$1", book.ID).Scan(&count))
	if count != 8 {
		t.Fatal("unexpected decisions after expiry", count)
	}
}

type limitedBlitzQuote struct {
	calls      int
	failAt     int
	persistent bool
}

func (q *limitedBlitzQuote) PaperQuote(ctx context.Context, in, out, amount string) (shield.Quote, error) {
	q.calls++
	if q.calls == q.failAt || q.persistent {
		return shield.Quote{}, market.Issue("RATE_LIMITED")
	}
	v, err := (CycleQuote{sellMinimum: "9990000"}).PaperQuote(ctx, in, out, amount)
	v.Order.RequestID = fmt.Sprint(q.calls)
	return v, err
}

func TestBlitz24RetriesWholePairOnce(t *testing.T) {
	for _, tc := range []struct {
		failAt            int
		persistent, retry bool
		calls             int
		issue             string
	}{
		{1, false, true, 3, ""}, {2, false, true, 4, ""}, {1, true, true, 2, "BUY_RATE_LIMITED"}, {2, false, false, 2, "REVERSE_RATE_LIMITED"},
	} {
		q := &limitedBlitzQuote{failAt: tc.failAt, persistent: tc.persistent}
		quotes := &agentQuotes{q: q}
		d := SecurityDetail{}
		d.Report.Mint = "fixture"
		got := quotes.pair(t.Context(), 1, d, 10_000_000, tc.retry)
		if got.issue != tc.issue || q.calls != tc.calls {
			t.Fatalf("%+v: %s, %d", tc, got.issue, q.calls)
		}
		if got.issue == "" && (got.buy.Order.RequestID != fmt.Sprint(tc.calls-1) || got.sell.Parent != got.buy.Order.RequestID) {
			t.Fatal("reused first buy")
		}
	}
}
