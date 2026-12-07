package workspace

import (
	"fmt"
	"testing"

	"moonarch-backend/internal/paper"
)

func TestGrowthSlotsUseSettledGainsAndShareOneExposureBudget(t *testing.T) {
	ctx, open := testSchema(t)
	s := Store{DB: open()}
	defer s.DB.Close()
	if _, err := s.DB.ExecContext(ctx, "UPDATE paper_engine SET strategy=$1", paper.CandidatePolicy); err != nil {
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
	if err := s.exitTick(ctx, CycleQuote{}); err != nil {
		t.Fatal(err)
	}
	if err := s.exitTick(ctx, CycleQuote{sellMinimum: "75002000"}); err != nil {
		t.Fatal(err)
	}
	if g := read(); g.SlotsLimit != 1 || g.SettledEquity != 30_000_000 {
		t.Fatalf("pending sale counted: %+v", g)
	}
	if err := s.exitTick(ctx, CycleQuote{}); err != nil {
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
	if err := s.exitTick(ctx, CycleQuote{}); err != nil {
		t.Fatal(err)
	}
	if err := s.AuditPaper(ctx, true); err != nil {
		t.Fatal(err)
	}
	p, err := s.Portfolio(ctx, session.ID)
	if err != nil || p.Fault != "" || p.Active != 6 || *p.Exposure != "30000000" || *p.Reserve != "34000000" {
		t.Fatalf("recovered book %+v, err=%v", p.Growth, err)
	}
}
