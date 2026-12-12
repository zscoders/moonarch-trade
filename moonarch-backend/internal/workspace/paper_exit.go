package workspace

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"strconv"
	"sync"
	"time"

	"moonarch-backend/internal/capital"
	"moonarch-backend/internal/market"
	"moonarch-backend/internal/paper"
	"moonarch-backend/internal/shield"
)

const exitBlitz24Profile = "blitz-24h/1"
const exitGrowthProfile = "paper-growth/1"
const exitReturnProfile = "paper-growth/2"
const exitAdaptiveProfile = "adaptive-growth/1"
const maxReturnMultiple = 10
const paperTargetPct = 51
const growthArm int64 = 5_000_000
const growthTarget int64 = 10_000_000

type exposure struct {
	ID, Version, Discovery, Notional, BuyFee, Peak, Screen int64
	Mint, Quantity, State, Reason, Profile                 string
	SimulationScreen                                       bool
	EntryCap                                               sql.NullFloat64
	Opened, ClaimUntil                                     time.Time
}

func (p exposure) profitArm() int64 {
	if p.Profile == exitAdaptiveProfile || p.Profile == exitReturnProfile {
		return ((p.Notional+p.BuyFee)*paperTargetPct + 99) / 100
	}
	return growthArm
}

// Each trigger uses net USDC atomic units after both sides of the trade.
func (p exposure) priceExit(net int64, momentum bool, now time.Time) string {
	if p.Profile == exitBlitz24Profile {
		switch {
		case net >= (p.Notional+1)/2:
			return "TAKE_PROFIT"
		case net <= -(p.Notional+49)/50:
			return "STOP_LOSS"
		case now.Sub(p.Opened) >= 100*time.Second:
			return "TIME_LIMIT"
		}
		return ""
	}
	if net <= -(p.Notional+p.BuyFee+49)/50 {
		return "STOP_LOSS"
	}
	if p.Profile != exitGrowthProfile && p.Profile != exitReturnProfile && p.Profile != exitAdaptiveProfile {
		switch {
		case net >= ((p.Notional+p.BuyFee)*3+99)/100:
			return "TAKE_PROFIT"
		case now.Sub(p.Opened) >= paper.Hold:
			return "TIME_LIMIT"
		}
		return ""
	}
	switch {
	case now.Sub(p.Opened) >= 90*time.Minute:
		return "TIME_LIMIT"
	case p.Profile == exitAdaptiveProfile:
		arm := p.profitArm()
		switch {
		case net >= (maxReturnMultiple-1)*(p.Notional+p.BuyFee):
			return "TAKE_PROFIT"
		case p.Peak >= arm:
			// Subtract the giveback to avoid multiplying an unbounded quote.
			if net < arm || (p.Peak > arm && net <= p.Peak-p.Peak/5) {
				return "TRAILING_STOP"
			}
			if !momentum {
				return "MOMENTUM_FADED"
			}
		case net >= arm && !momentum:
			return "TAKE_PROFIT"
		}
	case p.Profile == exitReturnProfile:
		if net >= p.profitArm() {
			return "TAKE_PROFIT"
		}
	case net >= growthTarget:
		return "TAKE_PROFIT"
	case p.Peak >= growthArm:
		// Floor inclusive, measured against the best earlier executable net.
		if net <= max(growthArm, p.Peak*4/5) {
			return "TRAILING_STOP"
		}
		if !momentum {
			return "MOMENTUM_FADED"
		}
	case net >= growthArm && !momentum:
		return "TAKE_PROFIT"
	}
	return ""
}

// Apply the durable simulation receipt once. The engine row serializes workers
// and the ledger's (position, side) key protects the financial effect.
func reconcile(ctx context.Context, tx *sql.Tx, e engineRow, p exposure) error {
	var err error
	if p.State == "BUY_PENDING" {
		_, err = tx.ExecContext(ctx, `INSERT INTO paper_ledger(position_id,side,cash_delta,reserve_delta,fee_delta,fee_cost,token_delta,proceeds)
    VALUES($1,'BUY',-($3::bigint),0,-($4::bigint),$4,$2,0)`, p.ID, p.Quantity, p.Notional, paper.Fee)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `UPDATE paper_positions SET state='OPEN',version=version+1,
    value_units=(entry_probe#>>'{order,OtherAmountThreshold}')::bigint,valued_at=(entry_probe->>'receivedAt')::timestamptz WHERE id=$1`, p.ID)
		if err != nil {
			return err
		}
		return event(ctx, tx, e, "BUY_RECONCILED", p.ID)
	}
	var proceeds, prior, high int64
	err = tx.QueryRowContext(ctx, `SELECT (exit_quote#>>'{order,OtherAmountThreshold}')::bigint,b.realized,
 greatest(0,coalesce((SELECT max(total) FROM (SELECT sum(realized) OVER (ORDER BY id) total FROM paper_ledger l WHERE side='SELL' AND EXISTS (SELECT 1 FROM paper_positions same_session WHERE same_session.id=l.position_id AND same_session.session_id=$2)) h),0))
 FROM paper_positions p JOIN paper_balances b USING(session_id) WHERE p.id=$1`, p.ID, e.ID).Scan(&proceeds, &prior, &high)
	if err != nil {
		return err
	}
	net := proceeds - p.Notional - p.BuyFee - paper.Fee
	_, reserve, feeTopup := capital.ProfitAllocation(prior, high, net)
	_, err = tx.ExecContext(ctx, `INSERT INTO paper_ledger(position_id,side,cash_delta,reserve_delta,fee_delta,fee_cost,token_delta,proceeds,realized)
 VALUES($1,'SELL',$2,$3,$4,$5,-($6::numeric),$7,$8)`, p.ID, proceeds-reserve-feeTopup, reserve, feeTopup-paper.Fee, paper.Fee, p.Quantity, proceeds, net)
	if err != nil {
		return err
	}
	res, err := tx.ExecContext(ctx, `UPDATE paper_positions SET state='CLOSED',realized=$2,closed_at=clock_timestamp(),version=version+1,quote_issue=''
 WHERE id=$1 AND (SELECT sum(token_delta) FROM paper_ledger WHERE position_id=$1)=0`, p.ID, net)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return errors.New("full exit residual did not reconcile")
	}
	return event(ctx, tx, e, "SELL_RECONCILED", p.ID)
}

func (s Simulator) dueExits(ctx context.Context) ([]exposure, error) {
	var due []exposure
	err := s.paperWrite(ctx, func(tx *sql.Tx, e engineRow) error {
		if _, err := tx.ExecContext(ctx, "UPDATE paper_engine SET exit_heartbeat=clock_timestamp() WHERE session_id=$1", e.ID); err != nil {
			return err
		}
		if e.Strategy == paper.Blitz24 && e.State != "EXIT_ONLY" {
			if _, err := tx.ExecContext(ctx, `UPDATE paper_engine SET state='EXIT_ONLY',version=version+1
    WHERE session_id=$1 AND EXISTS(SELECT 1 FROM paper_agent_v2 WHERE session_id=$1 AND started_at+interval '24 hours'<=clock_timestamp())`, e.ID); err != nil {
				return err
			}
		}
		if e.Fault == "LEDGER_MISMATCH" {
			return nil
		}
		rows, err := tx.QueryContext(ctx, `SELECT p.id,p.version,p.discovery,p.screen_id,p.mint,p.quantity::text,p.state,p.exit_reason,p.opened_at,
 p.entry_notional,p.exit_profile,p.simulation_screen,p.peak_net,coalesce(b.fee_cost,$2::bigint),p.entry_cap_usd FROM paper_positions p
 LEFT JOIN paper_ledger b ON b.position_id=p.id AND b.side='BUY'
 WHERE p.session_id=$1 AND p.state<>'CLOSED' AND p.next_check<=now()
 ORDER BY (p.state IN ('BUY_PENDING','EXIT_PENDING')) DESC,p.next_check,p.id LIMIT 6`, e.ID, paper.Fee)
		if err != nil {
			return err
		}
		var queue []exposure
		for rows.Next() {
			var p exposure
			if err = rows.Scan(&p.ID, &p.Version, &p.Discovery, &p.Screen, &p.Mint, &p.Quantity, &p.State, &p.Reason, &p.Opened, &p.Notional, &p.Profile, &p.SimulationScreen, &p.Peak, &p.BuyFee, &p.EntryCap); err != nil {
				rows.Close()
				return err
			}
			queue = append(queue, p)
		}
		rows.Close()
		if err = rows.Err(); err != nil {
			return err
		}
		for _, p := range queue {
			if p.State == "BUY_PENDING" || p.State == "EXIT_PENDING" {
				if err = reconcile(ctx, tx, e, p); err != nil {
					return err
				}
				continue
			}
			// The short lease avoids duplicate provider calls across workers and expires after a crash.
			err = tx.QueryRowContext(ctx, `UPDATE paper_positions SET next_check=clock_timestamp()+interval '8 seconds'
 WHERE id=$1 RETURNING next_check`, p.ID).Scan(&p.ClaimUntil)
			if err != nil {
				return err
			}
			due = append(due, p)
		}
		return nil
	})
	return due, err
}

// The timer continues reconciling receipts and scheduling other mints while
// slow provider calls complete. The durable lease excludes each in-flight mint.
func (s Simulator) runExitWorker(ctx context.Context, q Quoter) {
	var probes sync.WaitGroup
	defer probes.Wait()
	worker(ctx, time.Second, "exit", func(tickCtx context.Context) error {
		due, err := s.dueExits(tickCtx)
		if err != nil {
			return err
		}
		for _, p := range due {
			probes.Go(func() {
				probeCtx, cancel := context.WithTimeout(ctx, 12*time.Second)
				defer cancel()
				if err := s.probeExit(probeCtx, q, p); err != nil && ctx.Err() == nil {
					slog.Warn("paper exit quote", "position", p.ID, "error", err)
				}
			})
		}
		return nil
	})
}

// Synchronous iteration for deterministic recovery and qualification checks.
func (s Simulator) exitTick(ctx context.Context, q Quoter) error {
	due, err := s.dueExits(ctx)
	if err != nil {
		return err
	}
	var wg sync.WaitGroup
	errs := make([]error, len(due))
	for i, p := range due {
		wg.Go(func() { errs[i] = s.probeExit(ctx, q, p) })
	}
	wg.Wait()
	return errors.Join(errs...)
}

func (s Simulator) probeExit(ctx context.Context, q Quoter, p exposure) error {
	quoteCtx, cancel := context.WithTimeout(ctx, 6*time.Second)
	quote, fetchErr := q.PaperQuote(quoteCtx, p.Mint, shield.USDC, p.Quantity)
	cancel()
	return s.paperWrite(ctx, func(tx *sql.Tx, e engineRow) error {
		if e.Fault == "LEDGER_MISMATCH" {
			return nil
		}
		var current bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM paper_positions WHERE id=$1 AND version=$2 AND next_check=$3)`, p.ID, p.Version, p.ClaimUntil).Scan(&current); err != nil || !current {
			return err
		}
		now := time.Now().UTC()
		raw, ok := paper.Minimum(quote, p.Mint, shield.USDC, p.Quantity, now)
		proceeds, parseErr := strconv.ParseInt(raw, 10, 64)
		valid := fetchErr == nil && ok && parseErr == nil
		net := proceeds - p.Notional - p.BuyFee - paper.Fee
		trailing := p.Profile == exitGrowthProfile || p.Profile == exitAdaptiveProfile
		wantMomentum := trailing && (p.Peak >= p.profitArm() || (valid && net >= p.profitArm()))
		growth := trailing || p.Profile == exitReturnProfile
		asOf := now
		if valid && p.Profile == exitAdaptiveProfile {
			asOf = quote.ReceivedAt
		}
		reason, momentum, err := exitMarket(ctx, tx, e, p, wantMomentum, valid && net >= p.profitArm(), asOf)
		if err != nil {
			return err
		}
		if !valid {
			if growth && reason == "" {
				switch {
				case now.Sub(p.Opened) >= 90*time.Minute:
					reason = "TIME_LIMIT"
				case trailing && p.Peak >= p.profitArm() && !momentum:
					reason = "MOMENTUM_FADED"
				}
			}

			issue := "QUOTE_INVALID_OR_STALE"
			if fetchErr != nil {
				issue = market.IssueCode(fetchErr)
			}
			_, err := tx.ExecContext(ctx, `UPDATE paper_positions SET state='STRANDED',exit_reason=CASE WHEN $3::text='' THEN exit_reason ELSE $3 END,quote_issue=$2,failures=least(failures+1,6),version=version+1,
     next_check=clock_timestamp()+make_interval(secs=>least(60,1<<least(failures,6))),value_units=NULL WHERE id=$1`, p.ID, issue, reason)
			if err != nil {
				return err
			}
			if p.State != "STRANDED" {
				return event(ctx, tx, e, "ROUTE_UNAVAILABLE", p.ID)
			}
			if reason != "" && reason != p.Reason {
				return event(ctx, tx, e, "EXIT_AWAITING_ROUTE", p.ID)
			}
			return nil
		}
		if reason == "" {
			reason = p.priceExit(net, momentum, now)
		}
		peak := p.Peak
		if trailing {
			peak = max(peak, net)
		}
		if reason != "" {
			receipt, err := json.Marshal(quote)
			if err != nil {
				return err
			}
			_, err = tx.ExecContext(ctx, `UPDATE paper_positions SET state='EXIT_PENDING',exit_quote=$2,exit_reason=$3,quote_issue='',value_units=$4,valued_at=$5,peak_net=$6,next_check=now(),version=version+1 WHERE id=$1`, p.ID, receipt, reason, proceeds, quote.ReceivedAt, peak)
			if err != nil {
				return err
			}
			return event(ctx, tx, e, "FULL_EXIT_INTENT", p.ID)
		}
		_, err = tx.ExecContext(ctx, `UPDATE paper_positions SET state='OPEN',failures=0,quote_issue='',value_units=$2,valued_at=$3,peak_net=$4,
 next_check=clock_timestamp()+CASE WHEN exit_profile='blitz-24h/1' THEN interval '2 seconds' WHEN simulation_screen THEN interval '5 seconds' ELSE interval '0 seconds' END,
 version=version+1 WHERE id=$1`, p.ID, proceeds, quote.ReceivedAt, peak)
		if err != nil {
			return err
		}
		var persist bool
		if err = tx.QueryRowContext(ctx, "SELECT NOT EXISTS(SELECT 1 FROM paper_events WHERE position_id=$1 AND observed_at>now()-interval '15 seconds' AND equity_units IS NOT NULL)", p.ID).Scan(&persist); err != nil {
			return err
		}
		if persist || p.State == "STRANDED" {
			return event(ctx, tx, e, "EXECUTABLE_VALUATION", p.ID)
		}
		return nil
	})
}

// Read the latest screen of this exact discovery. Only a fresh, matching DEX
// observation can extend a growth position past its first profit objective.
func exitMarket(ctx context.Context, tx *sql.Tx, e engineRow, p exposure, wantMomentum, executableGain bool, now time.Time) (string, bool, error) {
	if p.Reason == "OPERATOR_EXIT" || p.Reason == "SECURITY_GATE" {
		return p.Reason, false, nil
	}
	var report, raw, pairAt []byte
	var issue string
	var reserveWarning, entryScreen bool
	var quoteIssue string
	err := tx.QueryRowContext(ctx, `SELECT reserve_warning($3,$4) IS NOT NULL,id=$3,coalesce(evidence#>>'{issues,quotes}',''),report,CASE WHEN $2 THEN evidence->'pair' END,
 CASE WHEN $2 THEN evidence->'pairAt' END,
 CASE WHEN $2 THEN coalesce(evidence#>>'{issues,dex}','') ELSE '' END
 FROM token_security_snapshots WHERE discovery=$1 ORDER BY id DESC LIMIT 1`, p.Discovery, wantMomentum, p.Screen, now).Scan(&reserveWarning, &entryScreen, &quoteIssue, &report, &raw, &pairAt, &issue)
	if errors.Is(err, sql.ErrNoRows) {
		return "SECURITY_GATE", false, nil
	}
	if err != nil {
		return "", false, err
	}
	if reserveWarning {
		return "RESERVE_OUTFLOW", false, nil
	}
	var r ScreeningObservation
	if err = json.Unmarshal(report, &r); err != nil {
		return "", false, err
	}
	allowed := r.Verdict == "PASS"
	if p.SimulationScreen {
		var current shield.Report
		if err := json.Unmarshal(report, &current); err != nil {
			return "", false, err
		}
		allowed = shield.SimulationScreen(current)
		// The entry already replaced this specific probe with a validated
		// full-size pair. A later screen must pass the normal exit checks.
		if !allowed && entryScreen && p.Profile == exitBlitz24Profile {
			allowed = shield.BlitzRequoteAllowed(current, quoteIssue)
		}
	}
	if !allowed || r.Mint != p.Mint {
		return "SECURITY_GATE", false, nil
	}
	if p.Profile == exitBlitz24Profile {
		var expired bool
		if err := tx.QueryRowContext(ctx, "SELECT started_at+interval '24 hours'<=clock_timestamp() FROM paper_agent_v2 WHERE session_id=$1", e.ID).Scan(&expired); err != nil {
			return "", false, err
		}
		if expired {
			return "EXPERIMENT_ENDED", false, nil
		}
	}
	if e.State == "EXIT_ONLY" || p.Reason == "EXIT_ONLY" {
		return "EXIT_ONLY", false, nil
	}
	if p.Reason != "" {
		return p.Reason, false, nil
	}
	if !wantMomentum || !paper.Fresh(r.AsOf, now, 90*time.Second) {
		return "", false, nil
	}
	if err = r.readMarket(raw, pairAt, issue); err != nil {
		return "", false, err
	}
	if r.PairAt == nil || !paper.Fresh(*r.PairAt, now, 90*time.Second) {
		return "", false, nil
	}
	if p.Profile == exitAdaptiveProfile {
		if !p.EntryCap.Valid || r.MarketCapUSD == nil || !r.PairAt.After(p.Opened) {
			return "", false, nil
		}
		multiple := *r.MarketCapUSD / p.EntryCap.Float64
		if multiple >= maxReturnMultiple && executableGain && now.Sub(p.Opened) < 90*time.Minute {
			return "MARKET_CAP_TARGET", false, nil
		}
		if multiple < 1.5 || r.Sells5m == nil || *r.Sells5m < 1 {
			return "", false, nil
		}
	}
	return "", r.Change5mPct != nil && *r.Change5mPct > 0 && r.Buys5m != nil && r.Sells5m != nil && *r.Sells5m >= 0 && *r.Buys5m > *r.Sells5m, nil
}
