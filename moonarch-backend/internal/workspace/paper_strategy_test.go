package workspace

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"moonarch-backend/internal/paper"
	"moonarch-backend/internal/shield"
)

type switchDuringQuote struct {
	CycleQuote
	switchOnce func()
}

func (q *switchDuringQuote) PaperQuote(ctx context.Context, in, out, amount string) (shield.Quote, error) {
	if q.switchOnce != nil {
		q.switchOnce()
		q.switchOnce = nil
	}
	return q.CycleQuote.PaperQuote(ctx, in, out, amount)
}

func TestPaperStrategySwitchAndModelDecisions(t *testing.T) {
	for _, buyReason := range []string{"QUALIFIED", "PAPER_MODEL_TRIAL", "EARLY_MOMENTUM", "PAPER_MOMENTUM_TRIAL"} {
		for _, mode := range []string{"PAPER", "SHADOW"} {
			t.Run(mode+"/"+buyReason, func(t *testing.T) { checkModelDecision(t, buyReason, mode) })
		}
	}
}

func checkModelDecision(t *testing.T, buyReason, mode string) {
	ctx, open := testSchema(t)
	s := Store{DB: open()}
	defer func() { s.DB.Close() }()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	session, err := s.Session(ctx, mode)
	check(err)
	otherMode := "SHADOW"
	if mode == otherMode {
		otherMode = "PAPER"
	}
	other, err := s.Session(ctx, otherMode)
	check(err)
	command := func(action, strategy string) PaperCommand {
		t.Helper()
		p, err := s.Portfolio(ctx, session.ID)
		check(err)
		return PaperCommand{Session: session.ID, Key: uuid.NewString(), Action: action, Strategy: strategy, Expected: p.Version}
	}
	engine := Simulator{s, session.ID}
	check(engine.AuditPaper(ctx, true))
	check(s.Command(ctx, command("set-strategy", paper.Policy)))
	check(engine.exitTick(ctx, CycleQuote{}))
	check(s.Command(ctx, command("resume", "")))
	// A switch while entry quotes are outstanding invalidates that worker's decision.
	id := SeedPaperCandidate(t, s, ctx)
	change := command("set-strategy", paper.CandidatePolicy)
	otherSession := change
	otherSession.Session = other.ID
	otherSession.Expected = 0
	if !errors.Is(s.Command(ctx, otherSession), ErrConflict) {
		t.Fatal("other session accepted a stale command")
	}
	check(engine.entry(ctx, &switchDuringQuote{switchOnce: func() { check(s.Command(ctx, change)) }}))
	check(s.Command(ctx, change)) // Retrying a delivered command is safe.
	changed := change
	changed.Strategy = paper.Policy
	if !errors.Is(s.Command(ctx, changed), ErrConflict) {
		t.Fatal("request ID reused with a different strategy")
	}
	changed.Key = uuid.NewString()
	if !errors.Is(s.Command(ctx, changed), ErrConflict) {
		t.Fatal("stale version accepted")
	}
	check(s.DB.Close())
	s = Store{DB: open()}
	engine = Simulator{s, session.ID}
	p, err := s.Portfolio(ctx, session.ID)
	check(err)
	if p.Strategy != paper.CandidatePolicy || p.State != "RUNNING" || p.LocalDecisions != 0 || p.Active != 0 {
		t.Fatalf("switch or in-flight cancellation failed: strategy=%s entries=%d", p.Strategy, p.LocalDecisions)
	}
	if p.Growth.ModelSupport == nil || p.Growth.ModelSupport.HasModel {
		t.Fatal("new AR-S2 workspace should show it is awaiting its first model")
	}
	var mint string
	check(s.DB.QueryRowContext(ctx, "SELECT mint FROM token_security_snapshots WHERE id=$1", id).Scan(&mint))
	detail, err := s.Token(ctx, mint, id)
	check(err)
	ev := detail.Evidence
	ev.ReverseAtMinimum = true
	ev.Quotes[1].Order.InAmount = ev.Quotes[0].Order.OtherAmountThreshold
	// This eligible setup scores below AR-S1's threshold.
	delete(ev.Pair.PriceChange, "h1")
	delete(ev.Pair.Txns, "m5")
	nextScreen := func() {
		t.Helper()
		check(s.saveScreen(ctx, detail.Discovery, ev, id))
		check(s.DB.QueryRowContext(ctx, "SELECT max(id) FROM token_security_snapshots").Scan(&id))
	}
	nextScreen()
	run := func(key string, watermark int64, offset string) {
		t.Helper()
		_, err := s.DB.ExecContext(ctx, `INSERT INTO research_runs(id,screen_through,quote_through,created_at,report,artifact)
   VALUES($1,$2,0,$3::timestamptz+$4::interval,jsonb_build_object('manifest',jsonb_build_object('policy',$5::text)),'{}')`, key, watermark, ev.DecisionAt, offset, paper.CandidatePolicy)
		check(err)
	}
	predict := func(run, action, reason string) {
		t.Helper()
		_, err := s.DB.ExecContext(ctx, `INSERT INTO research_predictions VALUES($1,$2,jsonb_build_object('mint',$3::text,'action',$4::text,'reason',$5::text))`, run, id, mint, action, reason)
		check(err)
	}
	run("future", 0, "1 second")
	predict("future", "BUY", "QUALIFIED")
	run("in_sample", id, "-2 seconds")
	predict("in_sample", "BUY", buyReason)
	run("prior", 0, "-1 second")
	check(engine.entry(ctx, CycleQuote{}))
	p, err = s.Portfolio(ctx, session.ID)
	check(err)
	if p.LocalDecisions != 0 {
		t.Fatal("missing or non-causal prediction consumed the screen")
	}
	if ready := p.Growth.ModelSupport; ready == nil || !ready.HasModel || ready.HasBounds || ready.Eligible != 0 {
		t.Fatalf("model with no eligible samples reported usable coverage: %+v", ready)
	}
	predict("prior", "WAIT", "CALIBRATION_INCOMPLETE")
	check(engine.entry(ctx, CycleQuote{}))
	var action, reason, policy, model string
	check(s.DB.QueryRowContext(ctx, "SELECT action,reason,policy,research_run FROM paper_decisions WHERE screen_id=$1", id).Scan(&action, &reason, &policy, &model))
	if action != "WAIT" || reason != "CALIBRATION_INCOMPLETE" || policy != paper.CandidatePolicy || model != "prior" {
		t.Fatal("wrong AR-S2 wait decision", action, reason, policy, model)
	}
	if buyReason == "PAPER_MODEL_TRIAL" {
		// A saved BUY from an older model may have used the sampler's wider gate.
		originalEvidence := ev
		ev.Trace = nil
		buys, sells := int64(2), int64(1)
		ev.Pair.Txns = map[string]struct{ Buys, Sells *int64 }{"m5": {Buys: &buys, Sells: &sells}}
		ev.Quotes = append([]shield.Quote(nil), ev.Quotes...)
		over, limit := 0.50001, 0.5
		for _, tc := range []struct {
			screenImpact *float64
			want         string
		}{{&over, "PRICE_IMPACT"}, {&limit, "STALE_OR_UNECONOMIC_QUOTE"}} {
			ev.Quotes[1].Order.PriceImpact = tc.screenImpact
			nextScreen()
			predict("in_sample", "BUY", buyReason)
			check(engine.entry(ctx, CycleQuote{sellMinimum: "4998000", reverseImpact: &over}))
			check(s.DB.QueryRowContext(ctx, "SELECT action,reason FROM paper_decisions WHERE screen_id=$1 AND session_id=$2", id, session.ID).Scan(&action, &reason))
			if action != "WAIT" || reason != tc.want {
				t.Fatalf("AR-S2 trial impact: got %s / %s, want WAIT / %s", action, reason, tc.want)
			}
		}
		ev = originalEvidence
	}
	if buyReason == "EARLY_MOMENTUM" {
		ev.Pair.PairCreatedAt = ev.PairAt.Add(-7 * time.Minute).UnixMilli()
		buys, sells := int64(4), int64(2)
		ev.Pair.Txns = map[string]struct{ Buys, Sells *int64 }{"m5": {Buys: &buys, Sells: &sells}}
		ev.Pair.PriceChange["m5"] = 7.3
		nextScreen()
		predict("in_sample", "BUY", "PAPER_MODEL_TRIAL")
		check(engine.entry(ctx, CycleQuote{}))
		check(s.DB.QueryRowContext(ctx, "SELECT action,reason FROM paper_decisions WHERE screen_id=$1 AND session_id=$2", id, session.ID).Scan(&action, &reason))
		if action != "WAIT" || reason != "EARLY_POOL_SUPPORT" {
			t.Fatalf("old model authorized a launch: %s / %s", action, reason)
		}
	}
	if buyReason == "PAPER_MOMENTUM_TRIAL" {
		ev.Trace = nil
		buys, sells := int64(4), int64(2)
		ev.Pair.Txns = map[string]struct{ Buys, Sells *int64 }{"m5": {Buys: &buys, Sells: &sells}}
		ev.Pair.PriceChange["m5"] = 3
		nextScreen()
		predict("in_sample", "BUY", buyReason)
		check(engine.entry(ctx, CycleQuote{}))
		check(s.DB.QueryRowContext(ctx, "SELECT reason FROM paper_decisions WHERE screen_id=$1 AND session_id=$2", id, session.ID).Scan(&reason))
		if reason != "RISK_OR_EDGE" {
			t.Fatal("accepted missing hourly confirmation", reason)
		}
		ev.Pair.PriceChange["h1"] = 1
	}
	nextScreen()
	// The in-sample test run is eligible for this later screen. Only its
	// prediction for this exact screen can authorize an entry.
	expectedRun := "in_sample"
	if buyReason == "QUALIFIED" {
		_, err = s.DB.ExecContext(ctx, `INSERT INTO paper_model_checkpoints VALUES ('released','checksum','{}','{}')`)
		check(err)
		_, err = s.DB.ExecContext(ctx, `INSERT INTO paper_model_activations(run_id,activated_at)
 SELECT 'released', observed_at FROM token_security_snapshots WHERE id=$1`, id)
		check(err)
		if mode == "PAPER" {
			expectedRun = "released"
			predict("in_sample", "WAIT", "RISK_OR_EDGE")
			check(engine.entry(ctx, CycleQuote{}))
			var consumed bool
			check(s.DB.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM paper_decisions WHERE screen_id=$1)", id).Scan(&consumed))
			if consumed {
				t.Fatal("missing checkpoint prediction fell back to a native prediction")
			}
		} else {
			predict("in_sample", "BUY", buyReason)
		}
		fixedAction := "WAIT"
		if mode == "PAPER" {
			fixedAction = "BUY"
		}
		_, err = s.DB.ExecContext(ctx, `INSERT INTO paper_checkpoint_predictions VALUES('released',$1,
 jsonb_build_object('mint',$2::text,'action',$3::text,'reason','QUALIFIED'))`, id, mint, fixedAction)
		check(err)
	} else {
		predict("in_sample", "BUY", buyReason)
	}
	if buyReason == "PAPER_MOMENTUM_TRIAL" {
		// A newer WAIT on another pool must not consume the tick for a fresh BUY.
		_, err := s.DB.ExecContext(ctx, `WITH other AS (
 INSERT INTO market_events(source,event_key,kind,observed_at,payload)
 VALUES('discovery','other','pool.discovered',$2,'{}') RETURNING sequence),
 newer AS (INSERT INTO token_security_snapshots(discovery,previous_id,mint,rule_version,observed_at,report,evidence,sample_eligible)
 SELECT other.sequence,0,s.mint,s.rule_version,s.observed_at,s.report,s.evidence,true
 FROM other,token_security_snapshots s WHERE s.id=$1 RETURNING id,mint)
 INSERT INTO research_predictions(run_id,screen_id,prediction)
 SELECT 'in_sample',id,jsonb_build_object('mint',mint,'action','WAIT','reason','RISK_OR_EDGE') FROM newer`, id, ev.DecisionAt)
		check(err)
	}
	check(engine.entry(ctx, CycleQuote{sellMinimum: "4998000"}))
	var score int
	check(s.DB.QueryRowContext(ctx, "SELECT action,policy,coalesce(checkpoint_run,research_run),score,reason FROM paper_decisions WHERE screen_id=$1", id).Scan(&action, &policy, &model, &score, &reason))
	if action != "BUY" || policy != paper.CandidatePolicy || model != expectedRun || score >= 85 || reason != buyReason {
		t.Fatalf("distinct model entry: %s %s %s %d", action, policy, model, score)
	}
	check(engine.entry(ctx, CycleQuote{sellMinimum: "4998000"}))
	check(engine.exitTick(ctx, CycleQuote{}))
	p, err = s.Portfolio(ctx, session.ID)
	check(err)
	if p.Growth == nil || p.Growth.SlotsUsed != 1 || p.Growth.NextEntry != 0 || *p.Cash != "3000000" || *p.Reserve != "20000000" || *p.Exposure != "5000000" {
		t.Fatalf("incorrect five-USDC paper position: %+v", p.Growth)
	}
	var opened []struct {
		ResearchRun string
		ExitProfile string
		EntryCapUSD *float64
	}
	check(json.Unmarshal(p.Rows, &opened))
	if len(opened) != 1 || opened[0].ResearchRun != expectedRun || opened[0].ExitProfile != exitAdaptiveProfile || opened[0].EntryCapUSD == nil || *opened[0].EntryCapUSD != *ev.Pair.MarketCap {
		t.Fatalf("adaptive entry missing its original market cap: %s", p.Rows)
	}
	if perf := p.Growth.ModelPerformance; perf == nil || *perf != (ModelPerformance{Open: 1}) {
		t.Fatalf("wrong open model performance: %+v", perf)
	}
	check(s.Command(ctx, command("set-strategy", paper.Policy)))
	check(engine.exitTick(ctx, CycleQuote{sellMinimum: "7552509"}))
	if buyReason == "EARLY_MOMENTUM" || buyReason == "PAPER_MOMENTUM_TRIAL" {
		// Advance the simulation position's five-second quote schedule.
		_, err := s.DB.ExecContext(ctx, "UPDATE paper_positions SET next_check=now() WHERE session_id=$1 AND state='OPEN' AND simulation_screen", session.ID)
		check(err)
	}
	check(engine.exitTick(ctx, CycleQuote{sellMinimum: "7552510"}))
	check(engine.exitTick(ctx, CycleQuote{}))
	check(engine.AuditPaper(ctx, false))
	p, err = s.Portfolio(ctx, session.ID)
	check(err)
	var recent []struct{ Policy, ResearchRun string }
	check(json.Unmarshal(p.Recent, &recent))
	if p.Strategy != paper.Policy || p.Active != 0 || p.Closed != 1 || p.Fault != "" || len(recent) != 1 || recent[0].Policy != paper.CandidatePolicy || recent[0].ResearchRun != expectedRun || *p.Realized != "2550510" || p.Growth.ReturnProfileClosed != 1 || p.Growth.ReturnTargetHits != 1 {
		t.Fatalf("incorrect exit attribution %s %s %s", p.Strategy, p.Fault, p.Recent)
	}
	check(s.Command(ctx, command("set-strategy", paper.CandidatePolicy)))
	p, err = s.Portfolio(ctx, session.ID)
	check(err)
	if perf := p.Growth.ModelPerformance; perf == nil || *perf != (ModelPerformance{Closed: 1, Wins: 1, Net: 2_550_510}) {
		t.Fatalf("wrong closed model performance: %+v", perf)
	}
}
