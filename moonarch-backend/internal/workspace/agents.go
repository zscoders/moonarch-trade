package workspace

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"moonarch-backend/internal/market"
	"moonarch-backend/internal/paper"
	"moonarch-backend/internal/shield"
)

const agentModes = "('PAPER_BLITZ','PAPER_SAGE','PAPER_HYPE','PAPER_HEX','PAPER_GHOST')"

func (s Store) AgentSimulators(ctx context.Context) ([]Simulator, error) {
	rows, err := s.DB.QueryContext(ctx, "SELECT session_id FROM paper_engine WHERE mode IN "+agentModes+" ORDER BY mode")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var v []Simulator
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			return nil, err
		}
		v = append(v, Simulator{s, id})
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	if len(v) != 5 {
		return nil, errors.New("expected five paper agent books")
	}
	return v, nil
}

func (s Store) RunAgentEntries(ctx context.Context, q Quoter) {
	worker(ctx, 500*time.Millisecond, "agent entries", func(tick context.Context) error { return s.agentEntry(tick, q) })
}

// One cursor and one pair of quote-only requests for all five accounts. Commit the
// decisions, simulated orders and cursor together. A second replica can skip a busy desk.
func (s Store) agentEntry(ctx context.Context, q Quoter) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var last, id int64
	var started time.Time
	var mint string
	var trending bool
	err = tx.QueryRowContext(ctx, "SELECT last_screen,started_at FROM paper_agent_desk FOR UPDATE SKIP LOCKED").Scan(&last, &started)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	err = tx.QueryRowContext(ctx, `SELECT s.id,s.mint,EXISTS(SELECT 1 FROM discovery_cohorts c WHERE c.discovery=s.discovery
 AND c.cohort IN ('jupiter_trending_5m','jupiter_trending_24h') AND c.first_seen_at<=s.observed_at
 AND c.last_flow_observation BETWEEN s.observed_at-interval '5 minutes' AND s.observed_at)
 FROM token_security_snapshots s WHERE s.id>$1 AND s.rule_version=$2 AND s.sample_eligible
 AND s.observed_at BETWEEN greatest($3::timestamptz,now()-interval '90 seconds') AND now()
 AND NOT EXISTS(SELECT 1 FROM token_security_snapshots n WHERE n.discovery=s.discovery AND n.id>s.id)
 ORDER BY s.id LIMIT 1`, last, shield.Version, started).Scan(&id, &mint, &trending)
	if errors.Is(err, sql.ErrNoRows) {
		_, err = tx.ExecContext(ctx, "UPDATE paper_agent_desk SET checked_at=clock_timestamp() WHERE checked_at IS NULL OR checked_at<now()-interval '5 seconds'")
		if err != nil {
			return err
		}
		return tx.Commit()
	}
	if err != nil {
		return err
	}
	d, err := readToken(ctx, tx, mint, id)
	if err != nil {
		return err
	}
	type book struct {
		id, policy string
		decision   paper.Decision
	}
	var books []book
	screenReady := d.Replay == "VERIFIED" && paper.SampleProbe(d.Report, d.Evidence) && paper.SampleReady(d.Report, d.Evidence, time.Now())
	rows, err := tx.QueryContext(ctx, `SELECT session_id,strategy,state='RUNNING' AND NOT EXISTS(
 SELECT 1 FROM paper_positions p WHERE p.session_id=e.session_id AND p.state<>'CLOSED')
 FROM paper_engine e WHERE mode IN `+agentModes+" ORDER BY mode")
	if err != nil {
		return err
	}
	wants := false
	for rows.Next() {
		var b book
		var available bool
		if err = rows.Scan(&b.id, &b.policy, &available); err != nil {
			rows.Close()
			return err
		}
		b.decision = paper.AgentDecision(b.policy, d.Report, d.Evidence, trending)
		if !screenReady {
			b.decision.Reason = "SCREEN_INELIGIBLE"
		}
		wants = wants || (available && b.decision.Reason == "QUALIFIED")
		books = append(books, b)
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return err
	}
	if len(books) != 5 {
		return errors.New("incomplete paper agent cohort")
	}
	var buy, sell shield.Quote
	quoteIssue := "QUOTE_NOT_REQUESTED"
	// Reuse both legs of the verified one-USDC screen only while they meet
	// the stricter agent limits. Recheck freshness after locking the books.
	if wants && d.Evidence.ReverseAtMinimum {
		b, r := d.Evidence.Quotes[0], d.Evidence.Quotes[1]
		if _, ok := paper.SizedEntryQuotes(b, r, mint, paper.Notional, time.Now()); ok {
			buy, sell, quoteIssue = b, r, ""
		}
	}
	if wants && quoteIssue != "" {
		quoteIssue = ""
		buy, err = q.PaperQuote(ctx, shield.USDC, mint, "1000000")
		if err != nil {
			quoteIssue = "BUY_" + market.IssueCode(err)
		} else if qty, ok := paper.Minimum(buy, shield.USDC, mint, "1000000", time.Now()); ok {
			sell, err = q.PaperQuote(ctx, mint, shield.USDC, qty)
			if err != nil {
				quoteIssue = "REVERSE_" + market.IssueCode(err)
			} else {
				sell.Parent = buy.Order.RequestID
			}
		} else {
			quoteIssue = "BUY_QUOTE_INVALID"
		}
	}
	// Exit workers take their own engine lock. Lock in stable order, after network I/O.
	for _, b := range books {
		var k string
		if err = tx.QueryRowContext(ctx, "SELECT session_id FROM paper_engine WHERE session_id=$1 FOR UPDATE", b.id).Scan(&k); err != nil {
			return err
		}
	}
	if _, err = tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock(64721,2)"); err != nil {
		return err
	}
	var superseded bool
	if err = tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM token_security_snapshots WHERE discovery=$1 AND id>$2)", d.Discovery.Sequence, id).Scan(&superseded); err != nil {
		return err
	}
	for i := range books {
		b := &books[i]
		if superseded {
			b.decision.Reason = "SCREEN_SUPERSEDED"
		} else if b.decision.Reason == "QUALIFIED" {
			b.decision.Reason, err = agentAccountGate(ctx, tx, b.id, d.Discovery.Sequence, paper.SampleSignal(d.Evidence))
			if err != nil {
				return err
			}
		}
	}
	// Use the same observation time for all accounts, after the risk checks.
	now := time.Now().UTC()
	screenFresh := paper.SampleReady(d.Report, d.Evidence, now)
	qty, ok := paper.SizedEntryQuotes(buy, sell, mint, paper.Notional, now)
	_, costCovered := paper.MomentumEntryQuotes(buy, sell, mint, paper.Notional, now, d.Evidence.Pair.PriceChange["m5"])
	if quoteIssue == "" && !ok {
		quoteIssue = "STALE_OR_UNECONOMIC_QUOTE"
	}
	br, err := json.Marshal(buy)
	if err != nil {
		return err
	}
	sr, err := json.Marshal(sell)
	if err != nil {
		return err
	}
	for _, b := range books {
		reason := b.decision.Reason
		if !superseded && !screenFresh {
			reason = "SCREEN_INELIGIBLE"
		}
		if reason == "" {
			reason = quoteIssue
			if reason == "" && (b.policy != paper.Hex || paper.EarlyPool(d.Evidence)) && !costCovered {
				reason = "MOMENTUM_BELOW_FRESH_COST"
			}
		}
		action := "WAIT"
		var pos int64
		if reason == "" {
			err = tx.QueryRowContext(ctx, `INSERT INTO paper_positions(session_id,screen_id,discovery,mint,symbol,state,quantity,entry_quote,entry_probe,entry_notional,simulation_screen)
     VALUES($1,$2,$3,$4,$5,'BUY_PENDING',$6,$7,$8,$9,true) RETURNING id`, b.id, id, d.Discovery.Sequence, mint, d.Report.Symbol, qty, br, sr, paper.Notional).Scan(&pos)
			if err != nil {
				return err
			}
			action, reason = "BUY", "QUALIFIED"
		}
		components, err := json.Marshal(b.decision.Components)
		if err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, `INSERT INTO paper_decisions(session_id,screen_id,policy,action,reason,score,components)
   VALUES($1,$2,$3,$4,$5,$6,$7)`, b.id, id, b.policy, action, reason, b.decision.Score, components); err != nil {
			return err
		}
		if pos != 0 {
			if err = event(ctx, tx, engineRow{ID: b.id}, "BUY_DECISION", pos); err != nil {
				return err
			}
		}
	}
	if _, err = tx.ExecContext(ctx, "UPDATE paper_agent_desk SET last_screen=$1,evaluated=evaluated+1,checked_at=clock_timestamp()", id); err != nil {
		return err
	}
	return tx.Commit()
}

func agentAccountGate(ctx context.Context, tx *sql.Tx, id string, discovery int64, signal string) (string, error) {
	var running, ready, room, used bool
	err := tx.QueryRowContext(ctx, `SELECT e.state='RUNNING',coalesce(e.fault='' AND e.recovered_at IS NOT NULL AND
 e.exit_heartbeat>clock_timestamp()-interval '12 seconds' AND e.last_audit>clock_timestamp()-interval '12 seconds',false),
 cap.next_entry=$4 AND cap.equity IS NOT NULL,
 EXISTS(SELECT 1 FROM paper_positions p JOIN token_security_snapshots t ON p.screen_id=t.id
 WHERE p.session_id=$1 AND p.discovery=$2 AND t.evidence#>>'{quotes,0,order,RequestID}'=$3)
 FROM paper_engine e JOIN paper_capacity cap USING(session_id) WHERE session_id=$1`, id, discovery, signal, paper.Notional).Scan(&running, &ready, &room, &used)
	if err != nil {
		return "", err
	}
	switch {
	case !running:
		return "ACCOUNT_PAUSED", nil
	case !ready:
		return "WORKER_NOT_READY", nil
	case !room:
		return "POSITION_OR_CAPITAL_LIMIT", nil
	case used:
		return "SIGNAL_ALREADY_TRADED", nil
	}
	return capitalGate(ctx, tx, id)
}
