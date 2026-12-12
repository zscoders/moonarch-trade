package workspace

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/google/uuid"
	"moonarch-backend/internal/paper"
	"moonarch-backend/internal/shield"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type countAgentQuotes struct {
	calls atomic.Int32
	CycleQuote
}

func (q *countAgentQuotes) PaperQuote(ctx context.Context, in, out, amount string) (shield.Quote, error) {
	q.calls.Add(1)
	return q.CycleQuote.PaperQuote(ctx, in, out, amount)
}

func TestAgentDeskComparison(t *testing.T) {
	ctx, open := testSchema(t)
	s := Store{open()}
	defer func() { s.DB.Close() }()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	desk := func() AgentBoard { t.Helper(); b, err := s.AgentBoard(ctx); check(err); return b }
	sims, err := s.AgentSimulators(ctx)
	check(err)
	for _, sim := range sims {
		check(sim.AuditPaper(ctx, true))
		check(sim.exitTick(ctx, CycleQuote{}))
	}
	initial := desk()
	if len(initial.Agents) != 5 || initial.Evaluated != 0 {
		t.Fatal(initial)
	}
	for _, book := range initial.Agents {
		if !book.Healthy || book.State != "RUNNING" || book.Equity == nil || *book.Equity != 30000000 || book.Cash != 8000000 || book.Reserve != 20000000 || book.FeeBalance != 2000000 {
			t.Fatal(book)
		}
	}
	id := SeedPaperCandidate(t, s, ctx)
	var mint string
	check(s.DB.QueryRowContext(ctx, "SELECT mint FROM token_security_snapshots WHERE id=$1", id).Scan(&mint))
	d, err := s.Token(ctx, mint, id)
	check(err)
	ev := d.Evidence
	buys, sells, hBuys, hSells := int64(5), int64(2), int64(9), int64(7)
	ev.Pair.Txns = map[string]struct{ Buys, Sells *int64 }{"m5": {&buys, &sells}, "h1": {&hBuys, &hSells}}
	ev.ReverseAtMinimum = true
	ev.Quotes[1].Order.InAmount = ev.Quotes[0].Order.OtherAmountThreshold
	next := func() {
		t.Helper()
		var now time.Time
		check(s.DB.QueryRowContext(ctx, "SELECT clock_timestamp()").Scan(&now))
		now = now.UTC()
		ev.DecisionAt = now
		ev.PairAt = now
		ev.ChainAt = now
		ev.Stats.UpdatedAt = now
		ev.HoldersAt = now
		for j := range ev.Quotes {
			ev.Quotes[j].ReceivedAt = now
		}
		ev.Quotes[0].Order.RequestID = uuid.NewString()
		ev.Quotes[1].Parent = ev.Quotes[0].Order.RequestID
		check(s.saveScreen(ctx, d.Discovery, ev, id))
		check(s.DB.QueryRowContext(ctx, "SELECT max(id) FROM token_security_snapshots").Scan(&id))
	}
	_, err = s.DB.ExecContext(ctx, "INSERT INTO discovery_cohorts(discovery,cohort,first_seen_at,admission,last_flow_observation) VALUES($1,'jupiter_trending_5m',now(),'{}',now())", d.Discovery.Sequence)
	check(err)
	next()
	q := new(countAgentQuotes)
	quotes := &agentQuotes{q: q}
	tick := func() error {
		for _, sim := range sims {
			if err := sim.agentEntry(ctx, quotes); err != nil {
				return err
			}
		}
		return nil
	}
	var parallel sync.WaitGroup
	for range 2 {
		parallel.Go(func() {
			if err := tick(); err != nil {
				t.Error(err)
			}
		})
	}
	parallel.Wait()
	if t.Failed() {
		return
	}
	b := desk()
	if b.LatestScreenAt == nil || b.Evaluated != 5 || q.calls.Load() != 0 {
		t.Fatalf("screens %d, quotes %d", b.Evaluated, q.calls.Load())
	}
	for _, v := range b.Agents {
		if v.Policy == paper.Sage {
			if v.Open != 0 {
				t.Fatal(v)
			}
			continue
		}
		if v.Open != 1 {
			t.Fatalf("missing shared fill %s decisions %s", v.Policy, v.Decisions)
		}
	}
	initialEvents, cursor, more, err := s.AgentEvents(ctx, AgentCursor{}, true)
	check(err)
	if more || len(initialEvents) != 5 {
		t.Fatalf("initial agent events %v", initialEvents)
	}
	for _, entry := range initialEvents {
		if entry.Score == nil || entry.SignalReason == "" || entry.Screen != fmt.Sprint(id) {
			t.Fatal("missing scoring data", entry)
		}
		if entry.Policy == paper.Sage && (entry.Action != "WATCHING" || entry.Reason != "hourPullback") {
			t.Fatal(entry)
		}
		if entry.Kind != "decision" || entry.Pool != d.Report.Pool || entry.Net != nil {
			t.Fatal(entry)
		}
	}
	parsed, err := ParseAgentCursor(cursor.String())
	check(err)
	if parsed != cursor {
		t.Fatal("invalid cursor round-trip")
	}
	points, err := s.AgentQuoteHistory(ctx, mint, d.Report.Pool)
	check(err)
	if len(points) == 0 || points[0].Price <= 0 {
		t.Fatalf("missing archived quote: %v", points)
	}
	// Recovery and retries must leave the same five decisions intact.
	check(s.DB.Close())
	s = Store{open()}
	sims, err = s.AgentSimulators(ctx)
	check(err)
	check(tick())
	if q.calls.Load() != 0 || desk().Evaluated != 5 {
		t.Fatal("replayed entry")
	}
	for _, sim := range sims {
		check(sim.AuditPaper(ctx, true))
		check(sim.exitTick(ctx, CycleQuote{}))
		check(sim.exitTick(ctx, CycleQuote{unavailable: true}))
	}
	for _, v := range desk().Agents {
		if v.Open == 1 && v.Equity != nil {
			t.Fatal("stranded valuation", v)
		}
	}
	_, err = s.DB.ExecContext(ctx, "UPDATE paper_positions SET next_check=now()")
	check(err)
	for _, sim := range sims {
		check(sim.exitTick(ctx, CycleQuote{positive: true}))
		check(sim.exitTick(ctx, CycleQuote{}))
		check(sim.AuditPaper(ctx, false))
	}
	for _, v := range desk().Agents {
		if v.Policy == paper.Sage {
			if v.Net != 0 || v.Fees != 0 {
				t.Fatal(v)
			}
			continue
		}
		var trends []struct {
			Trend             string
			Closed, Wins, Net int
		}
		check(json.Unmarshal(v.HourTrends, &trends))
		if len(trends) != 1 || trends[0].Trend != "up" || trends[0].Net != 48000 || trends[0].Wins != 1 || trends[0].Closed != 1 {
			t.Fatalf("unexpected trend breakdown %s", v.HourTrends)
		}
		if v.Closed != 1 || v.Wins != 1 || v.Net != 48000 || v.Fees != 2000 || v.Equity == nil || *v.Equity != 30048000 {
			t.Fatal(v)
		}
	}
	receipts, resumed, more, err := s.AgentEvents(ctx, cursor, false)
	check(err)
	counts := map[string]int{}
	for _, receipt := range receipts {
		if receipt.Kind != "fill" || receipt.Mint != mint || (receipt.Action == "SELL" && (receipt.Net == nil || *receipt.Net != 48000)) {
			t.Fatal(receipt)
		}
		counts[receipt.Action]++
	}
	if more || counts["BUY"] != 4 || counts["SELL"] != 4 {
		t.Fatalf("incorrect fills: %v", receipts)
	}
	empty, _, _, err := s.AgentEvents(ctx, resumed, false)
	check(err)
	if len(empty) != 0 {
		t.Fatal("replayed receipt", empty)
	}
	for _, m := range []string{"PAPER", "SHADOW"} {
		v, err := s.Session(ctx, m)
		check(err)
		p, err := s.Portfolio(ctx, v.ID)
		check(err)
		if p.LocalDecisions != 0 || p.Active+p.Closed != 0 {
			t.Fatal("legacy book contaminated")
		}
	}
	// An opposite market regime now admits the contrarian. Pausing one book leaves the other four alone.
	for _, v := range desk().Agents {
		if v.Policy == paper.Blitz {
			check(s.Command(ctx, PaperCommand{Session: v.ID, Key: uuid.NewString(), Expected: v.Version, Action: "pause"}))
			err = s.Command(ctx, PaperCommand{Session: v.ID, Key: uuid.NewString(), Expected: v.Version + 1, Action: "set-strategy", Strategy: paper.Policy})
			if !errors.Is(err, ErrConflict) {
				t.Fatal(err)
			}
		}
	}
	ev.Pair.PriceChange["h1"] = -2
	ev.Pair.PriceChange["m5"] = 0.16
	// A 70 bps probe is eligible for sampling but above the 50 bps entry
	// limit. The agents must ask for a new pair before accepting a trade.
	impact := 0.7
	ev.Quotes[0].Order.PriceImpact = &impact
	next()
	check(tick())
	if q.calls.Load() != 2 {
		t.Fatalf("expected one fresh round trip, got %d requests", q.calls.Load())
	}
	for _, v := range desk().Agents {
		if v.Policy == paper.Blitz && (v.Evaluated != 1 || v.Open != 0 || v.State != "PAUSED") {
			t.Fatal("paused worker progressed", v)
		}
		if v.Policy != paper.Blitz && v.Evaluated != 2 {
			t.Fatal("active worker stalled", v)
		}
		if (v.Policy == paper.Sage || v.Policy == paper.Hype || v.Policy == paper.Ghost) && v.Open != 1 {
			t.Fatal(v)
		}
	}
}

func TestAgentScansIncludeSkippedPoolsAndResume(t *testing.T) {
	ctx, open := testSchema(t)
	s := Store{open()}
	defer s.DB.Close()
	id := SeedPaperCandidate(t, s, ctx)
	board, err := s.ReadAgentBoard(ctx, true)
	if err != nil || len(board.Scans) != 7 || board.Scans[0].ID != fmt.Sprint(id) || board.Tokens15m != 1 {
		t.Fatalf("initial scans %d tokens %d err %v", len(board.Scans), board.Tokens15m, err)
	}
	_, err = s.DB.ExecContext(ctx, `INSERT INTO token_security_snapshots(discovery,previous_id,mint,rule_version,observed_at,evidence,report,sample_eligible,preflight_reason)
	SELECT discovery,id,mint,rule_version,now(),evidence,report,false,'LOW_LIQUIDITY' FROM token_security_snapshots WHERE id=$1`, id)
	if err != nil {
		t.Fatal(err)
	}
	scans, through, more, err := s.AgentScans(ctx, id, false)
	if err != nil || len(scans) != 1 || scans[0].Reason != "LOW_LIQUIDITY" || scans[0].Eligible || through <= id || more {
		t.Fatal(scans, through, more, err)
	}
	scans, _, _, err = s.AgentScans(ctx, through, false)
	if err != nil || len(scans) != 0 {
		t.Fatal("replayed scanner event", scans, err)
	}
	cursor, err := ParseAgentCursor("1.2.3.4.5.6.7.8.9.10")
	if err != nil || cursor[9] != 10 || cursor[10] != 0 {
		t.Fatal("legacy cursor", cursor, err)
	}
}

func TestAgentV2UpgradeAndIndependentCursors(t *testing.T) {
	ctx, open := testSchema(t)
	s := Store{open()}
	defer s.DB.Close()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	provider, err := migrationProvider(s.DB)
	check(err)
	_, err = provider.DownTo(ctx, 43)
	check(err)
	id := SeedPaperCandidate(t, s, ctx)
	_, err = s.DB.ExecContext(ctx, "UPDATE paper_engine SET state='RUNNING' WHERE mode IN "+archivedAgentModes+" AND mode<>'PAPER_HEX'")
	check(err)
	var old string
	check(s.DB.QueryRowContext(ctx, "SELECT session_id FROM paper_engine WHERE mode='PAPER_SAGE'").Scan(&old))
	_, err = s.DB.ExecContext(ctx, `INSERT INTO paper_decisions(session_id,screen_id,policy,action,reason,score,components)
 VALUES($1,$2,'AR-Sage/1','BUY','QUALIFIED',100,'{}')`, old, id)
	check(err)
	_, err = s.DB.ExecContext(ctx, `INSERT INTO paper_positions(session_id,screen_id,discovery,mint,symbol,state,quantity,entry_quote,entry_probe,simulation_screen)
 SELECT $1,id,discovery,mint,report->>'symbol','BUY_PENDING',(evidence#>>'{quotes,0,order,OtherAmountThreshold}')::numeric,evidence#>'{quotes,0}',evidence#>'{quotes,1}',true FROM token_security_snapshots WHERE id=$2`, old, id)
	check(err)
	check(Migrate(ctx, s.DB))
	retired, err := s.RetiredAgentExits(ctx)
	check(err)
	if len(retired) != 1 || retired[0].SessionID != old {
		t.Fatal("missing V1 exit")
	}
	check(retired[0].AuditPaper(ctx, true))
	check(retired[0].exitTick(ctx, CycleQuote{}))
	err = s.Command(ctx, PaperCommand{Session: old, Key: uuid.NewString(), Expected: 2, Action: "resume"})
	if !errors.Is(err, ErrConflict) {
		t.Fatal("retired policy resumed", err)
	}
	agents, err := s.AgentSimulators(ctx)
	check(err)
	quotes := &agentQuotes{q: new(countAgentQuotes)}
	for _, agent := range agents {
		check(agent.agentEntry(ctx, quotes))
	}
	board, err := s.AgentBoard(ctx)
	check(err)
	if board.Evaluated != 0 || len(board.Agents) != 5 {
		t.Fatal("V1 evaluations leaked")
	}
	for _, a := range board.Agents {
		if a.ID == old || a.Open != 0 || a.Closed != 0 || a.Net != 0 || (a.State == "PAUSED") != (a.Policy == paper.Hex) {
			t.Fatal(a)
		}
	}
	var archive []struct {
		Policy          string
		Evaluated, Open int
	}
	check(json.Unmarshal(board.Archive, &archive))
	if len(archive) != 5 {
		t.Fatal("missing V1 archive")
	}
	for _, a := range archive {
		if a.Policy == "AR-Sage/1" && (a.Evaluated != 1 || a.Open != 1) {
			t.Fatal(a)
		}
	}
	// A fresh full screen that fails replay must still be scored independently.
	// It cannot request a quote or buy even if the strategy score is high.
	_, err = s.DB.ExecContext(ctx, `INSERT INTO token_security_snapshots(discovery,previous_id,mint,rule_version,observed_at,evidence,report,sample_eligible)
 SELECT discovery,id,mint,rule_version,now(),evidence,report || '{"symbol":"changed"}',false FROM token_security_snapshots WHERE id=$1`, id)
	check(err)
	check(agents[0].agentEntry(ctx, quotes))
	board, err = s.AgentBoard(ctx)
	check(err)
	if board.Evaluated != 1 {
		t.Fatalf("expected one independent evaluation, got %d", board.Evaluated)
	}
	for _, agent := range agents {
		check(agent.agentEntry(ctx, quotes))
	}
	events, _, _, err := s.AgentEvents(ctx, AgentCursor{}, true)
	check(err)
	if len(events) != 4 || quotes.q.(*countAgentQuotes).calls.Load() != 0 {
		t.Fatal("paused policy or unsafe quote", events)
	}
	for _, e := range events {
		if e.Kind != "decision" || e.Action != "REJECTED" || e.Reason != "SCREEN_UNVERIFIED" || e.Score == nil || e.SignalReason == "" || e.Policy == paper.Hex {
			t.Fatal(e)
		}
	}
}
