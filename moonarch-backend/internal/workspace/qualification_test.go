package workspace

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strconv"
	"testing"
	"time"

	"github.com/google/uuid"
	"moonarch-backend/internal/market"
)

// Opt-in open-loop journal workload in a fresh test schema. Schedule lag includes
// storage backpressure. The producer holds one batch and never drops financial work.
func TestQualificationReplay(t *testing.T) {
	if os.Getenv("MOONARCH_QUALIFY_REPLAY") != "1" {
		t.Skip("opt-in synthetic load")
	}
	_, open := testSchema(t)
	db := open()
	defer db.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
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
	SeedPaperCandidate(t, s, ctx)
	check(paperSimulator(t, s).entry(ctx, CycleQuote{}))
	check(paperSimulator(t, s).exitTick(ctx, CycleQuote{}))

	normalSeconds := 1
	if raw := os.Getenv("MOONARCH_QUALIFY_SECONDS"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > 60 {
			t.Fatal("MOONARCH_QUALIFY_SECONDS must be 1–60")
		}
		normalSeconds = n
	}
	const mints = 10000
	tokens := make([]string, mints)
	for i := range tokens {
		tokens[i] = fixtureKey(fmt.Sprintf("phase6-token-%d", i))
	}
	for _, rate := range []int{10000, 30000} {
		seconds := 1
		if rate == 10000 {
			seconds = normalSeconds
		}
		events := make([]market.Event, rate*seconds)
		for i := range events {
			key := fmt.Sprintf("q6/%d/%d", rate, i)
			payload, _ := json.Marshal(map[string]any{"mint": tokens[i%mints], "slot": i + 1})
			events[i] = market.Event{Kind: "pool.transaction", Key: key, Payload: payload}
		}
		cp, err := s.checkpoint(ctx, "solana")
		check(err)
		var latencies, lags []float64
		var exitDone chan error
		var exitTime time.Duration
		start := time.Now()
		for i := 0; i < len(events); i += 128 {
			due := start.Add(time.Duration(i) * time.Second / time.Duration(rate))
			time.Sleep(time.Until(due))
			before := time.Now()
			check(s.commit(ctx, "solana", cp, before, market.Batch{Events: events[i:min(i+128, len(events))]}, nil))
			cp.Revision++
			latencies = append(latencies, float64(time.Since(before))/float64(time.Millisecond))
			lags = append(lags, float64(time.Since(due))/float64(time.Millisecond))
			if i == 0 && rate == 30000 {
				exitDone = make(chan error, 1)
				go func() {
					at := time.Now()
					err := paperSimulator(t, s).exitTick(ctx, CycleQuote{positive: true})
					if err == nil {
						err = paperSimulator(t, s).exitTick(ctx, CycleQuote{})
					}
					if err == nil {
						err = paperSimulator(t, s).AuditPaper(ctx, false)
					}
					exitTime = time.Since(at)
					exitDone <- err
				}()
			}
		}
		elapsed := time.Since(start)
		if exitDone != nil {
			check(<-exitDone)
		}
		sort.Float64s(latencies)
		sort.Float64s(lags)
		q := func(v []float64, p int) float64 { return v[(len(v)*p+99)/100-1] }
		t.Logf("offered=%d/s stored=%d elapsed=%s achieved=%.0f/s batch_ms(p50,p95,p99)=%.2f,%.2f,%.2f schedule_ms(p95,p99)=%.2f,%.2f exit_reconcile_ms=%.2f", rate, len(events), elapsed, float64(len(events))/elapsed.Seconds(), q(latencies, 50), q(latencies, 95), q(latencies, 99), q(lags, 95), q(lags, 99), float64(exitTime)/float64(time.Millisecond))
	}
	readStart := time.Now()
	var after int64
	var fence *int64
	seen := map[string]int{}
	for {
		page, err := s.Replay(ctx, "solana", after, fence, 100)
		check(err)
		if fence == nil {
			hi := page.Through
			fence = &hi
		}
		for _, event := range page.Events {
			var payload struct{ Mint string }
			check(json.Unmarshal(event.Payload, &payload))
			seen[payload.Mint]++
		}
		after = page.Next
		if !page.More {
			break
		}
	}
	readTime := time.Since(readStart)
	if len(seen) != mints {
		t.Fatalf("replayed %d identities", len(seen))
	}
	for _, mint := range tokens {
		if seen[mint] != normalSeconds+3 {
			t.Fatalf("unexpected event count for mint, got %d", seen[mint])
		}
	}
	p, err := s.Portfolio(ctx, session.ID)
	check(err)
	var ledger []json.RawMessage
	check(json.Unmarshal(p.Ledger, &ledger))
	if p.Active != 0 || p.Closed != 1 || p.Fault != "" || len(ledger) != 2 || p.Realized == nil || *p.Realized != "48000" {
		t.Fatal("exit did not reconcile during burst")
	}
	t.Logf("frozen replay: %d events, 10000 mints, %.0f events/s; reconciled BUY/SELL", mints*(normalSeconds+3), float64(mints*(normalSeconds+3))/readTime.Seconds())
}
