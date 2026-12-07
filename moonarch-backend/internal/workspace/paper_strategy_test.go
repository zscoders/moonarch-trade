package workspace

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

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
	for _, buyReason := range []string{"QUALIFIED", "PAPER_MODEL_TRIAL"} {
		t.Run(buyReason, func(t *testing.T) { checkModelDecision(t, buyReason) })
	}
}

func checkModelDecision(t *testing.T, buyReason string) {
	ctx, open := testSchema(t)
	s := Store{DB: open()}
	defer func() { s.DB.Close() }()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	session, err := s.Session(ctx, "PAPER")
	check(err)
	shadow, err := s.Session(ctx, "SHADOW")
	check(err)
	command := func(action, strategy string) PaperCommand {
		t.Helper()
		p, err := s.Portfolio(ctx, session.ID)
		check(err)
		return PaperCommand{Session: session.ID, Key: uuid.NewString(), Action: action, Strategy: strategy, Expected: p.Version}
	}
	check(paperSimulator(t, s).AuditPaper(ctx, true))
	check(paperSimulator(t, s).exitTick(ctx, CycleQuote{}))
	check(s.Command(ctx, command("resume", "")))
	// A switch while entry quotes are outstanding invalidates that worker's decision.
	id := SeedPaperCandidate(t, s, ctx)
	change := command("set-strategy", paper.CandidatePolicy)
	otherSession := change
	otherSession.Session = shadow.ID
	otherSession.Expected = 0
	if !errors.Is(s.Command(ctx, otherSession), ErrConflict) {
		t.Fatal("Shadow accepted a stale command")
	}
	check(paperSimulator(t, s).entry(ctx, &switchDuringQuote{switchOnce: func() { check(s.Command(ctx, change)) }}))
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
	check(paperSimulator(t, s).entry(ctx, CycleQuote{}))
	p, err = s.Portfolio(ctx, session.ID)
	check(err)
	if p.LocalDecisions != 0 {
		t.Fatal("missing or non-causal prediction consumed the screen")
	}
	if ready := p.Growth.ModelSupport; ready == nil || !ready.HasModel || ready.HasBounds || ready.Eligible != 0 {
		t.Fatalf("model with no eligible samples reported usable coverage: %+v", ready)
	}
	predict("prior", "WAIT", "CALIBRATION_INCOMPLETE")
	check(paperSimulator(t, s).entry(ctx, CycleQuote{}))
	var action, reason, policy, model string
	check(s.DB.QueryRowContext(ctx, "SELECT action,reason,policy,research_run FROM paper_decisions WHERE screen_id=$1", id).Scan(&action, &reason, &policy, &model))
	if action != "WAIT" || reason != "CALIBRATION_INCOMPLETE" || policy != paper.CandidatePolicy || model != "prior" {
		t.Fatal("wrong AR-S2 wait decision", action, reason, policy, model)
	}
	nextScreen()
	// The in-sample test run is eligible for this later screen. Only its
	// prediction for this exact screen can authorize an entry.
	predict("in_sample", "BUY", buyReason)
	check(paperSimulator(t, s).entry(ctx, CycleQuote{sellMinimum: "4998000"}))
	check(paperSimulator(t, s).entry(ctx, CycleQuote{sellMinimum: "4998000"}))
	var score int
	check(s.DB.QueryRowContext(ctx, "SELECT action,policy,research_run,score,reason FROM paper_decisions WHERE screen_id=$1", id).Scan(&action, &policy, &model, &score, &reason))
	if action != "BUY" || policy != paper.CandidatePolicy || model != "in_sample" || score >= 85 || reason != buyReason {
		t.Fatalf("distinct model entry: %s %s %s %d", action, policy, model, score)
	}
	check(paperSimulator(t, s).exitTick(ctx, CycleQuote{}))
	p, err = s.Portfolio(ctx, session.ID)
	check(err)
	if p.Growth == nil || p.Growth.SlotsUsed != 1 || p.Growth.NextEntry != 0 || *p.Cash != "3000000" || *p.Reserve != "20000000" || *p.Exposure != "5000000" {
		t.Fatalf("incorrect five-USDC paper position: %+v", p.Growth)
	}
	if perf := p.Growth.ModelPerformance; perf == nil || *perf != (ModelPerformance{Open: 1}) {
		t.Fatalf("wrong open model performance: %+v", perf)
	}
	check(s.Command(ctx, command("set-strategy", paper.Policy)))
	check(paperSimulator(t, s).exitTick(ctx, CycleQuote{sellMinimum: "15003000"}))
	check(paperSimulator(t, s).exitTick(ctx, CycleQuote{}))
	check(paperSimulator(t, s).AuditPaper(ctx, false))
	p, err = s.Portfolio(ctx, session.ID)
	check(err)
	var recent []struct{ Policy, ResearchRun string }
	check(json.Unmarshal(p.Recent, &recent))
	if p.Strategy != paper.Policy || p.Active != 0 || p.Closed != 1 || p.Fault != "" || len(recent) != 1 || recent[0].Policy != paper.CandidatePolicy || recent[0].ResearchRun != "in_sample" || *p.Realized != "10001000" || p.Growth.PositionsAboveTarget != 1 {
		t.Fatalf("incorrect exit attribution %s %s %s", p.Strategy, p.Fault, p.Recent)
	}
	check(s.Command(ctx, command("set-strategy", paper.CandidatePolicy)))
	p, err = s.Portfolio(ctx, session.ID)
	check(err)
	if perf := p.Growth.ModelPerformance; perf == nil || *perf != (ModelPerformance{Closed: 1, Wins: 1, Net: 10_001_000}) {
		t.Fatalf("wrong closed model performance: %+v", perf)
	}
}
