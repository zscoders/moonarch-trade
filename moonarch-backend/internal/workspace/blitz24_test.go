package workspace

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"
	"moonarch-backend/internal/paper"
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
	next := func() {
		t.Helper()
		now := time.Now().UTC().Truncate(time.Microsecond)
		ev.DecisionAt, ev.PairAt, ev.ChainAt, ev.Stats.UpdatedAt, ev.HoldersAt = now, now, now, now, now
		for j := range ev.Quotes {
			ev.Quotes[j].ReceivedAt = now
		}
		ev.Quotes[0].Order.RequestID = uuid.NewString()
		ev.Quotes[1].Parent = ev.Quotes[0].Order.RequestID
		check(s.saveScreen(ctx, d.Discovery, ev, id))
		check(s.DB.QueryRowContext(ctx, "SELECT max(id) FROM token_security_snapshots").Scan(&id))
	}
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
	if count != 7 {
		t.Fatal("unexpected decisions after expiry", count)
	}
}
