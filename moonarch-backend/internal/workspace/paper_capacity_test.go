package workspace

import (
	"database/sql"
	"fmt"
	"testing"

	"moonarch-backend/internal/paper"
)

func TestTrialLossStreakUsesOwnPolicyAndExpires(t *testing.T) {
	ctx, open := testSchema(t)
	s := Store{DB: open()}
	defer s.DB.Close()
	sim := paperSimulator(t, s)
	for i := range 3 {
		id, _ := seedGrowthExit(t, ctx, s, fmt.Sprintf("loss-%d", i), 1_000_000)
		_, err := s.DB.ExecContext(ctx, `INSERT INTO paper_decisions(session_id,screen_id,policy,action,reason,score,components)
		  SELECT session_id,screen_id,$2,'BUY','QUALIFIED',0,'{}' FROM paper_positions WHERE id=$1`, id, paper.SamplePolicy)
		if err != nil {
			t.Fatal(err)
		}
		for _, q := range []CycleQuote{{}, {sellMinimum: "978000"}, {}} {
			if err := sim.exitTick(ctx, q); err != nil {
				t.Fatal(err)
			}
		}
	}
	tx, err := s.DB.BeginTx(ctx, &sql.TxOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	check := func(strategy, want string) {
		t.Helper()
		if _, err := tx.ExecContext(ctx, "UPDATE paper_engine SET strategy=$1 WHERE session_id=$2", strategy, sim.SessionID); err != nil {
			t.Fatal(err)
		}
		got, err := capitalGate(ctx, tx, sim.SessionID)
		if err != nil || got != want {
			t.Fatalf("%s: got %q, want %q, err %v", strategy, got, want, err)
		}
	}
	check(paper.CandidatePolicy, "")
	check(paper.SamplePolicy, "LOSS_STREAK")
	if _, err := tx.ExecContext(ctx, "UPDATE paper_decisions SET policy=$1", paper.CandidatePolicy); err != nil {
		t.Fatal(err)
	}
	check(paper.CandidatePolicy, "LOSS_STREAK")
	if _, err := tx.ExecContext(ctx, "UPDATE paper_ledger SET posted_at=now()-interval '16 minutes'"); err != nil {
		t.Fatal(err)
	}
	check(paper.CandidatePolicy, "")
}

func TestGrowthSlotsUseSettledGainsAndShareOneExposureBudget(t *testing.T) {
	ctx, open := testSchema(t)
	s := Store{DB: open()}
	defer s.DB.Close()
	if _, err := s.DB.ExecContext(ctx, "UPDATE paper_engine SET strategy=$1 WHERE mode IN ('PAPER','SHADOW')", paper.CandidatePolicy); err != nil {
		t.Fatal(err)
	}
	session, err := s.Session(ctx, "PAPER")
	if err != nil {
		t.Fatal(err)
	}
	read := func() PaperGrowth {
		t.Helper()
		p, err := s.Portfolio(ctx, session.ID)
		if err != nil {
			t.Fatal(err)
		}
		return *p.Growth
	}
	if g := read(); g.NextEntry != 5_000_000 || g.SlotsLimit != 1 {
		t.Fatalf("opening book: %+v", g)
	}
	seedGrowthExit(t, ctx, s, "initial", 5_000_000)
	// This private fixture deliberately earns exactly 70 USDC to exercise
	// the threshold. A high mark alone must not change slot capacity.
	if err := paperSimulator(t, s).exitTick(ctx, CycleQuote{}); err != nil {
		t.Fatal(err)
	}
	if err := paperSimulator(t, s).exitTick(ctx, CycleQuote{sellMinimum: "75002000"}); err != nil {
		t.Fatal(err)
	}
	if g := read(); g.SlotsLimit != 1 || g.SettledEquity != 30_000_000 {
		t.Fatalf("pending sale counted: %+v", g)
	}
	if err := paperSimulator(t, s).exitTick(ctx, CycleQuote{}); err != nil {
		t.Fatal(err)
	}
	var total int64
	for i := 0; i < 6; i++ {
		g := read()
		if g.SettledEquity != 100_000_000 || g.SlotsLimit != 6 || g.SlotsUsed != i || g.NextEntry != (30_000_000-total)/int64(6-i) {
			t.Fatalf("slot %d: %+v", i, g)
		}
		total += g.NextEntry
		seedGrowthExit(t, ctx, s, fmt.Sprintf("growth-%d", i), g.NextEntry)
	}
	if g := read(); total != 30_000_000 || g.NextEntry != 0 || g.SlotsUsed != 6 {
		t.Fatalf("exposure %d: %+v", total, g)
	}
	if err := paperSimulator(t, s).exitTick(ctx, CycleQuote{}); err != nil {
		t.Fatal(err)
	}
	if err := paperSimulator(t, s).AuditPaper(ctx, true); err != nil {
		t.Fatal(err)
	}
	p, err := s.Portfolio(ctx, session.ID)
	if err != nil || p.Fault != "" || p.Active != 6 || *p.Exposure != "30000000" || *p.Reserve != "34000000" {
		t.Fatalf("recovered book %+v, err=%v", p.Growth, err)
	}
}
