package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strconv"
	"time"

	"moonarch-backend/internal/market"
	"moonarch-backend/internal/paper"
	"moonarch-backend/internal/shield"
	"moonarch-backend/internal/workspace"
)

const growthTicks = 360

type growthObserver struct{ nextCheck time.Time }
type growthBook struct{ cost, settled, free int64 }

// An existing micro input has 12 fixed deadlines. Check every window overlapping
// the proposed request budget, including earlier outstanding work. A new micro
// input cannot become due until 15s after publication under normal capture.
func roomForGrowth(ctx context.Context, conn *sql.Conn, span time.Duration) (growthBook, error) {
	var book growthBook
	err := conn.QueryRowContext(ctx, `SELECT c.next_entry,c.settled,c.cash-c.pending_cost FROM paper_capacity c JOIN paper_engine e USING(session_id)
 WHERE e.mode='PAPER' AND c.slots=0 AND c.next_entry>0 AND c.strategy=$1 AND e.state='RUNNING' AND e.fault=''
 AND e.exit_heartbeat>=now()-interval '12 seconds' AND e.last_audit>=now()-interval '12 seconds'
 AND NOT EXISTS (
 SELECT 1 FROM research_exit_inputs i CROSS JOIN generate_series(1,12) k
 WHERE i.observed_at>now()-interval '195 seconds'
 AND i.observed_at+make_interval(secs=>15*k)<=now()+$2::bigint*interval '1 millisecond'
 AND i.observed_at+make_interval(secs=>15*(k+1))>now()
 AND NOT EXISTS(SELECT 1 FROM research_exit_quotes q WHERE q.screen_id=i.screen_id AND q.tick=k))`, paper.CandidatePolicy, span.Milliseconds()).Scan(&book.cost, &book.settled, &book.free)
	if errors.Is(err, sql.ErrNoRows) {
		return growthBook{}, nil
	}
	return book, err
}

func (g *growthObserver) observe(ctx context.Context, conn *sql.Conn, j market.Jupiter, b *budget, now time.Time) (int, error) {
	g.nextCheck = now.Add(time.Second)
	var s slot
	err := conn.QueryRowContext(ctx, `SELECT id,mint,quantity::text,observed_at FROM research_growth_entries
 WHERE issue='' AND observed_at>now()-interval '5415 seconds' ORDER BY observed_at DESC LIMIT 1`).Scan(&s.id, &s.mint, &s.quantity, &s.due)
	if err == nil {
		s.tick = int(now.Sub(s.due) / tickDuration)
		if s.tick < 1 || s.tick > growthTicks {
			return 0, nil
		}
		s.due = s.due.Add(time.Duration(s.tick) * tickDuration)
		var recorded bool
		if err = conn.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM research_growth_ticks WHERE entry_id=$1 AND tick=$2)", s.id, s.tick).Scan(&recorded); err != nil || recorded {
			return 0, err
		}
		book, err := roomForGrowth(ctx, conn, requestSpacing+250*time.Millisecond)
		if err != nil || book.cost == 0 {
			return 0, err
		}
		return 1, observeGrowthTick(ctx, conn, j, s)
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return 0, err
	}
	// Save a two-request burst only after two unused slots. Recheck the live
	// provider backoff and Paper lane between the two requests.
	if now.Sub(b.lastStart) < 2*requestSpacing {
		return 0, nil
	}
	book, err := roomForGrowth(ctx, conn, 2*requestSpacing+500*time.Millisecond)
	if err != nil || book.cost == 0 {
		return 0, err
	}
	r, source, err := workspace.GrowthResearchCandidate(ctx, conn, now)
	if err != nil || r.Snapshot == 0 {
		g.nextCheck = now.Add(3 * time.Second)
		return 0, err
	}
	return growthEntry(ctx, conn, j, b, book, r, source, now)
}

func storedQuote(q shield.Quote) ([]byte, error) {
	if q.Order.RequestID == "" {
		return nil, nil
	}
	return json.Marshal(q)
}

func growthEntry(ctx context.Context, conn *sql.Conn, j market.Jupiter, b *budget, book growthBook, r workspace.ScreeningObservation, source string, selected time.Time) (int, error) {
	amount := strconv.FormatInt(book.cost, 10)
	buy, buyErr := j.PaperQuote(ctx, shield.USDC, r.Mint, amount)
	quantity, buyOK := paper.Minimum(buy, shield.USDC, r.Mint, amount, time.Now())
	n := 1
	var reverse shield.Quote
	var issue string
	valid := false
	switch {
	case buyErr != nil:
		issue = market.IssueCode(buyErr)
	case !buyOK:
		issue = "INVALID_OR_STALE_BUY"
	case time.Now().Before(b.resume):
		issue = "RATE_LIMITED"
	default:
		free, err := roomForGrowth(ctx, conn, requestSpacing+250*time.Millisecond)
		if err != nil {
			return n, err
		}
		if free != book {
			issue = "PRIORITY_YIELD"
			break
		}
		// Both receipts must coexist as fresh executable quotes at the reverse read.
		deadline, cancel := context.WithDeadline(ctx, buy.ReceivedAt.Add(2*time.Second))
		reverse, err = j.PaperQuote(deadline, r.Mint, shield.USDC, quantity)
		cancel()
		n++
		seen := time.Now().UTC()
		_, reverseOK := paper.Minimum(reverse, r.Mint, shield.USDC, quantity, seen)
		switch {
		case err != nil:
			issue = market.IssueCode(err)
		case !reverseOK || !paper.Fresh(buy.ReceivedAt, seen, 2*time.Second) || reverse.ReceivedAt.Before(buy.ReceivedAt) || reverse.Order.RequestID == buy.Order.RequestID:
			issue = "INVALID_OR_STALE_REVERSE"
		default:
			reverse.Parent = buy.Order.RequestID
			_, valid = paper.SizedEntryQuotes(buy, reverse, r.Mint, book.cost, seen)
		}
	}
	braw, err := storedQuote(buy)
	if err != nil {
		return n, err
	}
	sraw, err := storedQuote(reverse)
	if err != nil {
		return n, err
	}
	anchor := time.Now().UTC()
	if issue == "" {
		anchor = reverse.ReceivedAt
	}
	_, err = conn.ExecContext(ctx, `INSERT INTO research_growth_entries
 (screen_id,selected_at,observed_at,settled,free_cash,mint,notional,quantity,source,shield_verdict,buy_quote,reverse_quote,entry_valid,issue)
 VALUES($1,$2,$3,$4,$5,$6,$7,nullif($8,'')::numeric,$9,$10,$11,$12,$13,$14) ON CONFLICT(screen_id) DO NOTHING`,
		r.Snapshot, selected, anchor, book.settled, book.free, r.Mint, book.cost, quantity, source, r.Verdict, braw, sraw, valid, issue)
	return n, err
}

func observeGrowthTick(ctx context.Context, conn *sql.Conn, j market.Jupiter, s slot) error {
	probe, cancel := context.WithDeadline(ctx, s.due.Add(tickDuration))
	q, readErr := j.PaperQuote(probe, s.mint, shield.USDC, s.quantity)
	cancel()
	now := time.Now().UTC()
	issue := ""
	if readErr != nil {
		issue = market.IssueCode(readErr)
	} else if _, ok := paper.Minimum(q, s.mint, shield.USDC, s.quantity, now); !ok || !s.contains(now) || !s.contains(q.ReceivedAt) {
		issue = "INVALID_OR_LATE"
	}
	raw, err := storedQuote(q)
	if err != nil {
		return err
	}
	_, err = conn.ExecContext(ctx, `INSERT INTO research_growth_ticks(entry_id,tick,quantity,observed_at,quote,issue)
 VALUES($1,$2,$3,$4,$5,$6) ON CONFLICT(entry_id,tick) DO NOTHING`, s.id, s.tick, s.quantity, now, raw, issue)
	return err
}
