package workspace

import (
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestPaperExitTriggers(t *testing.T) {
	for _, reason := range []string{"STOP_LOSS", "TIME_LIMIT", "EXIT_ONLY", "OPERATOR_EXIT", "SECURITY_GATE"} {
		t.Run(reason, func(t *testing.T) {
			ctx, open := testSchema(t)
			db := open()
			defer db.Close()
			s := Store{db}
			check := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			check(paperSimulator(t, s).AuditPaper(ctx, true))
			check(paperSimulator(t, s).exitTick(ctx, CycleQuote{}))
			session, err := s.Session(ctx, "PAPER")
			check(err)
			check(s.Command(ctx, PaperCommand{Session: session.ID, Key: uuid.NewString(), Action: "resume", Expected: 1}))
			screen := SeedPaperCandidate(t, s, ctx)
			check(paperSimulator(t, s).entry(ctx, CycleQuote{}))
			check(paperSimulator(t, s).exitTick(ctx, CycleQuote{}))
			quote := CycleQuote{}
			switch reason {
			case "STOP_LOSS":
				quote.sellMinimum = "970000"
			case "TIME_LIMIT":
				_, err = db.ExecContext(ctx, "UPDATE paper_positions SET opened_at=now()-interval '181 seconds'")
				check(err)
			case "EXIT_ONLY":
				check(s.Command(ctx, PaperCommand{Session: session.ID, Key: uuid.NewString(), Action: "exit-only", Expected: 2}))
			case "OPERATOR_EXIT":
				var id, version int64
				check(db.QueryRowContext(ctx, "SELECT id,version FROM paper_positions").Scan(&id, &version))
				cmd := PaperCommand{Session: session.ID, Key: uuid.NewString(), Action: "exit", Position: id, Expected: version}
				check(s.Command(ctx, cmd))
				check(s.Command(ctx, cmd))
			case "SECURITY_GATE":
				var mint string
				check(db.QueryRowContext(ctx, "SELECT mint FROM paper_positions").Scan(&mint))
				d, err := s.Token(ctx, mint, screen)
				check(err)
				d.Evidence.Pair.Liquidity.USD = nil
				check(s.saveScreen(ctx, d.Discovery, d.Evidence, screen))
			}
			check(paperSimulator(t, s).exitTick(ctx, quote))
			check(paperSimulator(t, s).exitTick(ctx, quote))
			var got, state string
			check(db.QueryRowContext(ctx, "SELECT exit_reason,state FROM paper_positions").Scan(&got, &state))
			if got != reason || state != "CLOSED" {
				t.Fatalf("exit state %s, reason %s", state, got)
			}
			check(paperSimulator(t, s).AuditPaper(ctx, true))
			p, err := s.Portfolio(ctx, session.ID)
			check(err)
			if p.Fault != "" || p.Active != 0 || p.Closed != 1 {
				t.Fatalf("exit audit: %+v", p)
			}
		})
	}
}

func TestPaperRejectsStaleScreenAndInvalidFill(t *testing.T) {
	ctx, open := testSchema(t)
	db := open()
	defer db.Close()
	s := Store{db}
	now := time.Now().UTC()
	if _, err := db.Exec("UPDATE paper_engine SET recovered_at=now(),state='RUNNING',last_audit=now(),exit_heartbeat=now()"); err != nil {
		t.Fatal(err)
	}
	seedPaperCandidateAt(t, s, ctx, now.Add(-3*time.Minute))
	if err := paperSimulator(t, s).entry(ctx, CycleQuote{}); err != nil {
		t.Fatal(err)
	}
	seedPaperCandidateAt(t, s, ctx, now.Add(-time.Second))
	if err := paperSimulator(t, s).entry(ctx, CycleQuote{expired: true}); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := db.QueryRow("SELECT count(*) FROM paper_positions").Scan(&count); err != nil || count != 0 {
		t.Fatal(count, err)
	}
	var action, reason string
	if err := db.QueryRow("SELECT action,reason FROM paper_decisions").Scan(&action, &reason); err != nil || action != "WAIT" || reason != "BUY_QUOTE_INVALID" {
		t.Fatal(action, reason, err)
	}
}
