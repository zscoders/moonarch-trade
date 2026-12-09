package workspace_test

import (
	"context"
	"database/sql"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"moonarch-backend/internal/httpapi"
	"moonarch-backend/internal/shield"
	"moonarch-backend/internal/workspace"
)

type uiQuotes struct{ sells atomic.Int64 }

func (q *uiQuotes) PaperQuote(ctx context.Context, in, out, amount string) (shield.Quote, error) {
	v, err := (workspace.CycleQuote{}).PaperQuote(ctx, in, out, amount)
	if out == shield.USDC && os.Getenv("MOONARCH_PAPER_UI_HOLD") != "true" && q.sells.Add(1) >= 18 {
		v.Order.OutAmount = "1051000"
		v.Order.OtherAmountThreshold = "1050000"
	}
	return v, err
}

// Opt-in harness for a real frontend and API with reproducible market inputs.
func TestPaperUIWorkers(t *testing.T) {
	dsn := os.Getenv("MOONARCH_PAPER_UI_FIXTURE_DSN")
	if dsn == "" {
		t.Skip("isolated browser fixture")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Minute)
	defer cancel()
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var name string
	if err = db.QueryRowContext(ctx, "SELECT current_database()").Scan(&name); err != nil || name != "paper_ui_fixture" {
		t.Fatal("isolated fixture database required")
	}
	secret, err := os.ReadFile(os.Getenv("MOONARCH_CONTROL_TOKEN_FILE"))
	if err != nil {
		t.Fatal(err)
	}
	if err = workspace.Migrate(ctx, db); err != nil {
		t.Fatal(err)
	}
	s := workspace.Store{DB: db}
	session, err := s.Session(ctx, "PAPER")
	if err != nil {
		t.Fatal(err)
	}
	engine := workspace.Simulator{Store: s, SessionID: session.ID}
	if err = engine.AuditPaper(ctx, true); err != nil {
		t.Fatal(err)
	}
	auth, err := httpapi.GoogleAuthFromEnv(s)
	if err != nil {
		t.Fatal(err)
	}
	api := httpapi.New(s, strings.TrimSpace(string(secret)), auth)
	defer api.Shutdown()
	go func() {
		addr := os.Getenv("MOONARCH_PAPER_UI_ADDR")
		if addr == "" {
			addr = "127.0.0.1:8184"
		}
		if err := api.Listen(addr); err != nil {
			t.Log(err)
			cancel()
		}
	}()
	q := new(uiQuotes)
	go engine.RunExits(ctx, q)
	go engine.Watch(ctx)
	go engine.RunEntries(ctx, q)
	for ctx.Err() == nil {
		var state string
		if err = db.QueryRowContext(ctx, "SELECT state FROM paper_engine WHERE mode='PAPER'").Scan(&state); err != nil {
			t.Fatal(err)
		}
		var exists bool
		if err = db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM paper_positions)").Scan(&exists); err != nil {
			t.Fatal(err)
		}
		if exists {
			break
		}
		if state == "RUNNING" {
			workspace.SeedPaperCandidate(t, s, ctx)
			break
		}
		time.Sleep(250 * time.Millisecond)
	}
	<-ctx.Done()
}
