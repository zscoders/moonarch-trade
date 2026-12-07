// This lane observes quote-only exits. It never places orders or writes the paper ledger.
package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
	"moonarch-backend/internal/market"
	"moonarch-backend/internal/paper"
	"moonarch-backend/internal/shield"
)

const tickDuration = 15 * time.Second
const requestSpacing = 2500 * time.Millisecond

type slot struct {
	id             int64
	tick           int
	mint, quantity string
	due            time.Time
}

func (s slot) contains(at time.Time) bool {
	return !at.Before(s.due) && at.Before(s.due.Add(tickDuration))
}

// Jupiter may share its quote budget with other local consumers. Extend the
// start-to-start interval when the server advertises exhaustion.
type budget struct{ resume, lastStart time.Time }

func retryAt(h http.Header, status int, now time.Time) time.Time {
	if status != http.StatusTooManyRequests && h.Get("X-RateLimit-Remaining") != "0" {
		return time.Time{}
	}
	var resume time.Time
	if reset, err := strconv.ParseInt(h.Get("X-RateLimit-Reset"), 10, 64); err == nil {
		resume = time.Unix(reset, 0)
	}
	value := h.Get("Retry-After")
	if n, err := strconv.Atoi(value); err == nil && n >= 0 && n <= 86400 {
		if t := now.Add(time.Duration(n) * time.Second); t.After(resume) {
			resume = t
		}
	} else if t, err := http.ParseTime(value); err == nil && t.After(resume) {
		resume = t
	}
	if !resume.After(now) && status == http.StatusTooManyRequests {
		return now.Add(time.Minute)
	}
	return resume
}

func (b *budget) RoundTrip(r *http.Request) (*http.Response, error) {
	b.lastStart = time.Now()
	res, err := http.DefaultTransport.RoundTrip(r)
	if err == nil {
		b.resume = retryAt(res.Header, res.StatusCode, time.Now())
	}
	return res, err
}

func observe(ctx context.Context, conn *sql.Conn, j market.Jupiter) (bool, error) {
	var s slot
	err := conn.QueryRowContext(ctx, `WITH due AS (
	 SELECT i.screen_id,i.mint,i.quantity,i.observed_at,floor(extract(epoch FROM now()-i.observed_at)/15)::int tick,
	        (s.sample_eligible OR s.report->>'verdict'='PASS') AS candidate
	 FROM research_exit_inputs i JOIN token_security_snapshots s ON s.id=i.screen_id
	 WHERE i.observed_at>now()-interval '195 seconds' AND i.observed_at<=now()-interval '15 seconds')
	 SELECT screen_id,mint,quantity,tick,observed_at+make_interval(secs=>15*tick) AS opens
	 FROM due WHERE tick BETWEEN 1 AND 12 AND NOT EXISTS(
	   SELECT 1 FROM research_exit_quotes q WHERE q.screen_id=due.screen_id AND q.tick=due.tick)
	 ORDER BY candidate DESC,opens,screen_id LIMIT 1`).Scan(&s.id, &s.mint, &s.quantity, &s.tick, &s.due)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	readCtx, cancel := context.WithDeadline(ctx, s.due.Add(tickDuration))
	q, readErr := j.PaperQuote(readCtx, s.mint, shield.USDC, s.quantity)
	cancel()
	now := time.Now().UTC()
	if ctx.Err() != nil {
		return true, ctx.Err()
	}
	if !s.contains(now) {
		slog.Warn("research quote missed deadline", "screen", s.id, "tick", s.tick)
		return true, nil
	}
	var raw []byte
	issue := ""
	if readErr != nil {
		issue = market.IssueCode(readErr)
	} else if _, ok := paper.Minimum(q, s.mint, shield.USDC, s.quantity, now); !ok || !s.contains(q.ReceivedAt) {
		issue = "INVALID_OR_STALE"
	} else {
		raw, err = json.Marshal(q)
		if err != nil {
			return true, err
		}
	}
	_, err = conn.ExecContext(ctx, `WITH guard AS MATERIALIZED (SELECT pg_advisory_xact_lock(64721,4))
	 INSERT INTO research_exit_quotes(screen_id,tick,quantity,quote,issue,observed_at)
	 SELECT $1,$2,$3,$4,$5,$6 FROM guard ON CONFLICT(screen_id,tick) DO NOTHING`, s.id, s.tick, s.quantity, raw, issue, now)
	return true, err
}

func coverage(ctx context.Context, conn *sql.Conn, since, until time.Time) error {
	var n, stored, issues int
	err := conn.QueryRowContext(ctx, `SELECT count(DISTINCT i.screen_id),count(q.id),count(q.id) FILTER(WHERE q.issue<>'')
	FROM research_exit_inputs i LEFT JOIN research_exit_quotes q ON q.screen_id=i.screen_id
	WHERE i.observed_at>$1::timestamptz-interval '195 seconds' AND i.observed_at<=$2::timestamptz-interval '195 seconds'`, since, until).Scan(&n, &stored, &issues)
	if err == nil {
		slog.Info("research exit coverage", "closed_screens", n, "stored", stored, "missing", n*12-stored, "issues", issues, "through", until.UTC())
	}
	return err
}

func wait(ctx context.Context, d time.Duration) {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
	case <-t.C:
	}
}

func sample(ctx context.Context, conn *sql.Conn, j market.Jupiter, b *budget) error {
	// SetMaxIdleConns(0) closes this session and releases leadership on return.
	var acquired bool
	if err := conn.QueryRowContext(ctx, "SELECT pg_try_advisory_lock(64721,5)").Scan(&acquired); err != nil || !acquired {
		return err
	}
	last := time.Now()
	growth := growthObserver{}
	for ctx.Err() == nil {
		start := time.Now()
		if start.Sub(last) >= time.Minute {
			if err := coverage(ctx, conn, last, start); err != nil {
				return err
			}
			last = start
		}
		if start.Before(b.resume) {
			wait(ctx, min(time.Second, time.Until(b.resume)))
			continue
		}
		worked, err := observe(ctx, conn, j)
		if err != nil {
			return err
		}
		requests := 0
		if worked {
			requests = 1
		} else if !start.Before(growth.nextCheck) {
			requests, err = growth.observe(ctx, conn, j, b, start)
			if err != nil && ctx.Err() == nil {
				slog.Warn("growth observation deferred", "error", err)
				growth.nextCheck = time.Now().Add(10 * time.Second)
			}
		}
		if requests > 0 {
			// Charge two start slots for a reserved buy/reverse lookup.
			wait(ctx, time.Until(start.Add(time.Duration(requests)*requestSpacing)))
		} else {
			wait(ctx, 250*time.Millisecond)
		}

	}
	return ctx.Err()
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	db, err := sql.Open("pgx", os.Getenv("DATABASE_URL"))
	if err != nil {
		panic(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(0)
	b := &budget{lastStart: time.Now()}
	j := market.Jupiter{Client: &http.Client{Transport: b, Timeout: 2 * time.Second, CheckRedirect: func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse }}, APIKey: os.Getenv("JUPITER_API_KEY")}
	for ctx.Err() == nil {
		conn, err := db.Conn(ctx)
		if err == nil {
			err = sample(ctx, conn, j, b)
			conn.Close()
		}
		if err != nil && ctx.Err() == nil {
			slog.Warn("research observer reconnecting", "error", err)
		}
		wait(ctx, time.Second)
	}
}
