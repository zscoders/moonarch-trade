package workspace

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"strconv"
	"time"

	"moonarch-backend/internal/market"
	"moonarch-backend/internal/paper"
	"moonarch-backend/internal/shield"
)

type Quoter interface {
	PaperQuote(context.Context, string, string, string) (shield.Quote, error)
}
type engineRow struct {
	ID, State, Fault, Strategy string
	Version                    int64
	Heartbeat                  sql.NullTime
	Recovered                  sql.NullTime
}

type Simulator struct {
	Store
	SessionID string
}

func (s Simulator) paperWrite(ctx context.Context, fn func(*sql.Tx, engineRow) error) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var e engineRow
	if err = tx.QueryRowContext(ctx, "SELECT session_id,state,version,exit_heartbeat,fault,strategy,recovered_at FROM paper_engine WHERE session_id=$1 FOR UPDATE", s.SessionID).Scan(&e.ID, &e.State, &e.Version, &e.Heartbeat, &e.Fault, &e.Strategy, &e.Recovered); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ErrSession
		}
		return err
	}
	if err = fn(tx, e); err != nil {
		return err
	}
	return tx.Commit()
}
func event(ctx context.Context, tx *sql.Tx, e engineRow, kind string, id int64) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO paper_events(session_id,kind,position_id,row_data,equity_units)
 SELECT $1,$2,nullif($3::bigint,0),(SELECT payload FROM paper_strategy_positions WHERE id=$3),
 cap.equity FROM paper_capacity cap WHERE cap.session_id=$1`, e.ID, kind, id)
	return err
}
func worker(ctx context.Context, interval time.Duration, name string, fn func(context.Context) error) {
	workerWithTimeout(ctx, interval, 14*time.Second, name, fn)
}

func workerWithTimeout(ctx context.Context, interval, timeout time.Duration, name string, fn func(context.Context) error) {
	for ctx.Err() == nil {
		bounded, stop := context.WithTimeout(ctx, timeout)
		err := fn(bounded)
		stop()
		if err != nil && ctx.Err() == nil {
			slog.Warn("paper worker", "worker", name, "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(interval):
		}
	}
}
func (s Simulator) RunEntries(ctx context.Context, q Quoter) {
	worker(ctx, time.Second, "entry", func(ctx context.Context) error { return s.entry(ctx, q) })
}
func (s Simulator) RunExits(ctx context.Context, q Quoter) {
	s.runExitWorker(ctx, q)
}
func (s Simulator) Watch(ctx context.Context) {
	worker(ctx, 3*time.Second, "watchdog", func(ctx context.Context) error { return s.AuditPaper(ctx, false) })
}

func (s Simulator) AuditPaper(ctx context.Context, start bool) error {
	return s.paperWrite(ctx, func(tx *sql.Tx, e engineRow) error {
		var broken bool
		err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM paper_positions p LEFT JOIN LATERAL
 (SELECT count(*) FILTER(WHERE side='BUY') buys,count(*) FILTER(WHERE side='SELL') sells,
 coalesce(sum(token_delta),0) qty,coalesce(sum(realized),0) pnl,
 bool_or(fee_cost<>1000 OR cash_delta+reserve_delta+fee_delta<>CASE side WHEN 'BUY' THEN -p.entry_notional-1000 ELSE proceeds-1000 END
 OR (side='BUY' AND (cash_delta<>-p.entry_notional OR fee_delta<>-1000 OR realized<>0 OR token_delta<>p.quantity))
 OR (side='SELL' AND (proceeds<> (p.exit_quote#>>'{order,OtherAmountThreshold}')::bigint OR realized<>proceeds-p.entry_notional-2000 OR token_delta<>-p.quantity))) bad
 FROM paper_ledger WHERE position_id=p.id) l ON true WHERE p.session_id=$1 AND (
 p.quantity<>(p.entry_quote#>>'{order,OtherAmountThreshold}')::numeric OR
 p.entry_notional IS DISTINCT FROM (p.entry_quote#>>'{order,InAmount}')::bigint OR coalesce(l.bad,false) OR
 (p.state='BUY_PENDING' AND l.buys+l.sells<>0) OR
 (p.state IN('OPEN','STRANDED','EXIT_PENDING') AND (l.buys<>1 OR l.sells<>0 OR l.qty<>p.quantity)) OR
 (p.state='CLOSED' AND (l.buys<>1 OR l.sells<>1 OR l.qty<>0 OR p.realized IS DISTINCT FROM l.pnl))))
 OR EXISTS(SELECT 1 FROM paper_balances JOIN paper_engine USING(session_id) WHERE session_id=$1 AND (cash<0 OR fees<0 OR reserve<CASE WHEN strategy=$2 THEN 10000000 ELSE 20000000 END))
 OR EXISTS(WITH totals AS (
   SELECT id,reserve_delta,fee_delta,realized,SUM(realized) OVER (ORDER BY id) AS total
   FROM paper_ledger WHERE side='SELL' AND position_id IN (SELECT id FROM paper_positions WHERE session_id=$1)
 ), gains AS (
   SELECT *,greatest(0,total-greatest(0,MAX(total) OVER (ORDER BY id ROWS BETWEEN UNBOUNDED PRECEDING AND 1 PRECEDING))) AS gain
   FROM totals
 ) SELECT 1 FROM gains WHERE reserve_delta<>trunc(gain/5) OR fee_delta<>trunc(gain/10)-1000)`, e.ID, paper.Blitz24).Scan(&broken)
		if err != nil {
			return err
		}
		fault := ""
		if broken {
			fault = "LEDGER_MISMATCH"
		} else if !start && (!e.Heartbeat.Valid || time.Since(e.Heartbeat.Time) > 12*time.Second) &&
			(!e.Recovered.Valid || time.Since(e.Recovered.Time) > 12*time.Second) {
			// Give the exit worker its normal heartbeat window after startup.
			// Entry and resume gates still require an actual fresh heartbeat.
			fault = "EXIT_WORKER_OVERDUE"
		}
		_, err = tx.ExecContext(ctx, `UPDATE paper_engine SET fault=$1,last_audit=clock_timestamp(),
 state=CASE WHEN $1<>'' AND state='RUNNING' THEN 'PAUSED' ELSE state END,
 version=version+CASE WHEN fault<>$1 THEN 1 ELSE 0 END,
 recovered_at=CASE WHEN $2 THEN clock_timestamp() ELSE recovered_at END WHERE session_id=$3`, fault, start, e.ID)
		if err != nil {
			return err
		}
		if start || fault != e.Fault {
			return event(ctx, tx, e, "RECOVERY_AUDIT", 0)
		}
		return nil
	})
}

func (s Store) buyerHistory(ctx context.Context, d SecurityDetail) (bool, error) {
	p := d.Evidence.Pair
	swap, ok := shield.SampleSwap(d.Evidence.Trace, p.PairAddress, p.BaseToken.Address, p.QuoteToken.Address)
	if !ok || !swap.Buy {
		return false, nil
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT evidence->'trace' FROM token_security_snapshots WHERE discovery=$1 AND id<$2 AND observed_at<=$3 AND evidence->'trace' IS NOT NULL ORDER BY id DESC LIMIT 256`, d.Discovery.Sequence, d.Report.Snapshot, d.Report.AsOf)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	var history []shield.WalletSwap
	for rows.Next() {
		var data []byte
		if err = rows.Scan(&data); err != nil {
			return false, err
		}
		var t shield.Trace
		if err = json.Unmarshal(data, &t); err != nil {
			return false, err
		}
		if v, ok := shield.SampleSwap(&t, p.PairAddress, p.BaseToken.Address, p.QuoteToken.Address); ok {
			history = append(history, v)
		}
	}
	return paper.QualifiedBuyer(swap, history), rows.Err()
}
func (s Simulator) entry(ctx context.Context, q Quoter) error {
	var id int64
	var mint, strategy string
	var version, aiRevision int64
	var aiEnabled bool
	var aiModel string
	var reviewResult sql.NullString
	var entryCost int64
	var run, checkpoint, prediction, reason sql.NullString
	// Use the newest model already available at the time of this screen. A
	// missing prediction leaves the screen eligible for the next inference poll.
	err := s.DB.QueryRowContext(ctx, `SELECT p.id,p.mint,e.strategy,e.version,r.run_id,ck.run_id,
 pred.prediction->>'action',pred.prediction->>'reason',cap.next_entry,ai.revision,ai.enabled,ai.model,review.result
 FROM token_security_snapshots p CROSS JOIN paper_engine e
 JOIN paper_capacity cap USING(session_id)
 CROSS JOIN ai_integration ai
 LEFT JOIN ai_reviews review ON ai.enabled AND review.revision=ai.revision AND review.screen_id=p.id
 AND review.session_id=e.session_id AND review.strategy=e.strategy
 LEFT JOIN paper_screen_checkpoint ck ON e.mode='PAPER' AND e.strategy=$2 AND ck.screen_id=p.id
 LEFT JOIN paper_screen_model r ON ck.run_id IS NULL AND e.strategy=$2 AND r.screen_id=p.id
 LEFT JOIN research_predictions native ON native.run_id=r.run_id AND native.screen_id=p.id
 LEFT JOIN paper_checkpoint_predictions fixed ON fixed.run_id=ck.run_id AND fixed.screen_id=p.id
 CROSS JOIN LATERAL (SELECT coalesce(fixed.prediction,native.prediction) AS prediction) pred
 WHERE e.session_id=$3 AND e.state='RUNNING' AND e.fault='' AND e.exit_heartbeat>now()-interval '12 seconds' AND e.recovered_at IS NOT NULL AND e.last_audit>now()-interval '12 seconds'
 AND (review.id IS NULL OR review.result<>'' OR coalesce(review.started_at + interval '52 seconds', review.created_at + interval '25 seconds') < now())
 AND (e.strategy<>$2 OR pred.prediction->>'mint'=p.mint)
 AND (p.report->>'verdict'='PASS' OR (e.strategy IN ($2,$4) AND p.sample_eligible)) AND p.rule_version=$1 AND p.observed_at>=now()-interval '90 seconds'
 AND NOT EXISTS(SELECT 1 FROM paper_decisions d WHERE d.screen_id=p.id AND d.session_id=e.session_id)
 AND NOT EXISTS(SELECT 1 FROM token_security_snapshots n WHERE n.discovery=p.discovery AND n.id>p.id)
 AND cap.next_entry>0 AND cap.equity IS NOT NULL
 AND NOT EXISTS(SELECT 1 FROM paper_positions pos WHERE pos.session_id=e.session_id AND pos.mint=p.mint AND pos.state<>'CLOSED')
 ORDER BY (pred.prediction->>'action'='BUY' AND (review.id IS NULL OR review.result='PASS')) IS TRUE DESC,
 (review.result IN ('PASS','WAIT')) DESC NULLS LAST,p.id DESC LIMIT 1`, shield.Version, paper.CandidatePolicy, s.SessionID, paper.SamplePolicy).Scan(&id, &mint, &strategy, &version, &run, &checkpoint, &prediction, &reason, &entryCost, &aiRevision, &aiEnabled, &aiModel, &reviewResult)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	d, err := s.Token(ctx, mint, id)
	if err != nil {
		return err
	}
	var smart bool
	if strategy != paper.SamplePolicy && d.Report.Verdict == "PASS" {
		smart, err = s.buyerHistory(ctx, d)
		if err != nil {
			return err
		}
	}
	decision, sample, momentumTrial, signal := assessStrategy(d, strategy, prediction, reason, smart)
	var reviewedModel *string
	if aiEnabled && decision.Reason == "QUALIFIED" {
		if !reviewResult.Valid {
			// Enqueue only numeric market evidence. The network call runs independently
			// of both quote acquisition and position management.
			market := map[string]any{
				"policy": strategy, "localScore": decision.Score, "shieldVerdict": d.Report.Verdict,
				"marketCapUsd": d.Evidence.Pair.MarketCap, "liquidityUsd": d.Evidence.Pair.Liquidity.USD,
			}
			for _, name := range []string{"netVolumeFlow1h", "organicBuyPct1h", "top10ObservedPct"} {
				if value, ok := d.Report.Features[name]; ok {
					market[name] = value
				}
			}
			for _, interval := range []string{"m5", "h1"} {
				if value, ok := d.Evidence.Pair.PriceChange[interval]; ok {
					market["priceChangePct_"+interval] = value
				}
			}
			features, err := json.Marshal(market)
			if err != nil {
				return err
			}
			_, err = s.DB.ExecContext(ctx, `INSERT INTO ai_reviews(revision,model,session_id,screen_id,strategy,features)
				VALUES($1,$2,$3,$4,$5,$6) ON CONFLICT DO NOTHING`, aiRevision, aiModel, s.SessionID, id, strategy, features)
			return err
		}
		reviewedModel = &aiModel
		switch reviewResult.String {
		case "PASS":
		case "":
			decision.Reason = "AI_REVIEW_TIMEOUT"
		default:
			decision.Reason = "AI_" + reviewResult.String
		}
	}
	var buy, reverse shield.Quote
	if decision.Reason == "QUALIFIED" {
		amount := strconv.FormatInt(entryCost, 10)
		buy, err = q.PaperQuote(ctx, shield.USDC, mint, amount)
		if err != nil {
			decision.Reason = "BUY_" + market.IssueCode(err)
		} else if qty, ok := paper.Minimum(buy, shield.USDC, mint, amount, time.Now()); ok {
			reverse, err = q.PaperQuote(ctx, mint, shield.USDC, qty)
			if err != nil {
				decision.Reason = "REVERSE_" + market.IssueCode(err)
			}
		} else {
			decision.Reason = "BUY_QUOTE_INVALID"
		}
	}
	return s.paperWrite(ctx, func(tx *sql.Tx, e engineRow) error {
		if e.Version != version || e.Strategy != strategy || e.State != "RUNNING" || e.Fault != "" || !e.Heartbeat.Valid || time.Since(e.Heartbeat.Time) > 12*time.Second {
			return nil
		}
		// A settings change invalidates any in-flight local or cloud entry assessment.
		var activeRevision int64
		if err := tx.QueryRowContext(ctx, "SELECT revision FROM ai_integration WHERE singleton FOR SHARE").Scan(&activeRevision); err != nil || activeRevision != aiRevision {
			return err
		}
		// Serialize against Phase 2 commits immediately before accepting the paper fill.
		if _, err := tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock(64721,2)"); err != nil {
			return err
		}
		var current bool
		err := tx.QueryRowContext(ctx, `SELECT NOT EXISTS(SELECT 1 FROM token_security_snapshots WHERE discovery=$1 AND id>$2)
 AND NOT EXISTS(SELECT 1 FROM paper_positions WHERE session_id=$3 AND mint=$4 AND state<>'CLOSED') AND NOT EXISTS(SELECT 1 FROM paper_decisions WHERE screen_id=$2 AND session_id=$3)
 AND EXISTS(SELECT 1 FROM paper_capacity WHERE session_id=$3 AND next_entry=$5 AND equity IS NOT NULL)
 AND EXISTS(SELECT 1 FROM paper_engine WHERE session_id=$3 AND last_audit>clock_timestamp()-interval '12 seconds')`, d.Discovery.Sequence, id, e.ID, mint, entryCost).Scan(&current)
		if err != nil || !current {
			return err
		}
		now := time.Now().UTC()
		qty, valid := paper.SizedEntryQuotes(buy, reverse, mint, entryCost, now)
		fresh := paper.FreshScreen(d.Evidence, now)
		if momentumTrial || (sample && paper.EarlyPool(d.Evidence)) {
			qty, valid = paper.MomentumEntryQuotes(buy, reverse, mint, entryCost, now, d.Evidence.Pair.PriceChange["m5"])
		} else if strategy == paper.SamplePolicy {
			qty, valid = paper.SimulationQuotes(buy, reverse, mint, entryCost, now)
		}
		if sample {
			fresh = paper.SampleReady(d.Report, d.Evidence, now)
		}
		if decision.Reason == "QUALIFIED" && (!valid || !fresh) {
			decision.Reason = "STALE_OR_UNECONOMIC_QUOTE"
		}
		if decision.Reason == "QUALIFIED" {
			// A new screen can observe the same finalized buy after a full exit.
			var used bool
			err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM paper_positions p
 JOIN token_security_snapshots t ON t.id=p.screen_id WHERE p.session_id=$1 AND p.discovery=$2
 AND CASE WHEN $4 THEN t.evidence#>>'{quotes,0,order,RequestID}' ELSE t.evidence#>>'{trace,transaction,signatures,0}' END=$3)`, e.ID, d.Discovery.Sequence, signal, sample).Scan(&used)
			if err != nil {
				return err
			}
			if used {
				decision.Reason = "SIGNAL_ALREADY_TRADED"
			}
		}
		if decision.Reason == "QUALIFIED" {
			reason, err := capitalGate(ctx, tx, e.ID)
			if err != nil {
				return err
			}
			if reason != "" {
				decision.Reason = reason
			}
		}
		action := "WAIT"
		var pos int64
		if decision.Reason == "QUALIFIED" {
			action = "BUY"
			b, err := json.Marshal(buy)
			if err != nil {
				return err
			}
			v, err := json.Marshal(reverse)
			if err != nil {
				return err
			}
			profile := "micro/1"
			var entryCap *float64
			if strategy == paper.CandidatePolicy {
				profile = exitAdaptiveProfile
				ev := d.Evidence
				pair := ev.Pair
				if ev.Issues["dex"] == "" && pair.ChainID == "solana" && pair.BaseToken.Address == mint &&
					pair.PairAddress == d.Report.Pool && pair.DexID == d.Report.DEX && pair.MarketCap != nil && *pair.MarketCap > 0 &&
					paper.Fresh(ev.PairAt, ev.DecisionAt, 90*time.Second) && paper.Fresh(ev.PairAt, buy.ReceivedAt, 90*time.Second) {
					entryCap = pair.MarketCap
				}
			}
			err = tx.QueryRowContext(ctx, `INSERT INTO paper_positions(session_id,screen_id,discovery,mint,symbol,state,quantity,entry_quote,entry_probe,entry_notional,exit_profile,simulation_screen,entry_cap_usd)
 VALUES($1,$2,$3,$4,$5,'BUY_PENDING',$6,$7,$8,$9,$10,$11,$12) RETURNING id`, e.ID, id, d.Discovery.Sequence, mint, d.Report.Symbol, qty, b, v, entryCost, profile, sample, entryCap).Scan(&pos)
			if err != nil {
				return err
			}
			if strategy == paper.CandidatePolicy && (reason.String == "PAPER_MODEL_TRIAL" || reason.String == "EARLY_MOMENTUM" || momentumTrial) {
				decision.Reason = reason.String
			}
		}
		components, _ := json.Marshal(decision.Components)
		_, err = tx.ExecContext(ctx, `INSERT INTO paper_decisions(screen_id,session_id,policy,action,reason,score,components,research_run,checkpoint_run,ai_model) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`, id, e.ID, strategy, action, decision.Reason, decision.Score, components, run, checkpoint, reviewedModel)
		if err != nil {
			return err
		}
		return event(ctx, tx, e, action+"_DECISION", pos)
	})
}

func capitalGate(ctx context.Context, tx *sql.Tx, session string) (string, error) {
	var nav, dayPnL, peak int64
	var equity sql.NullInt64
	var losses, emptyUnfunded bool
	err := tx.QueryRowContext(ctx, `SELECT settled,equity,slots=0 AND next_entry=0,
 coalesce((SELECT sum(realized) FROM paper_ledger WHERE position_id IN (SELECT id FROM paper_positions WHERE session_id=$1) AND posted_at>=date_trunc('day',now() AT TIME ZONE 'UTC') AT TIME ZONE 'UTC'),0),
 greatest(30000000,coalesce((SELECT max(equity_units) FROM paper_events WHERE session_id=$1),0)),
 (SELECT count(*)=3 AND coalesce(bool_and(realized<0),false)
  AND (cap.strategy=$2 OR max(posted_at)>now()-interval '15 minutes')
  FROM (SELECT l.realized,l.posted_at FROM paper_ledger l JOIN paper_positions p ON p.id=l.position_id
        LEFT JOIN paper_decisions d ON d.session_id=p.session_id AND d.screen_id=p.screen_id
        WHERE l.side='SELL' AND p.session_id=$1 AND coalesce(d.policy,$2)=cap.strategy
        ORDER BY l.id DESC LIMIT 3) x)
 FROM paper_capacity cap WHERE session_id=$1`, session, paper.Policy).Scan(&nav, &equity, &emptyUnfunded, &dayPnL, &peak, &losses)
	if err != nil {
		return "", err
	}
	switch {
	case emptyUnfunded:
		return "CAPITAL_OR_FEES", nil
	case !equity.Valid:
		return "VALUATION_UNAVAILABLE", nil
	case min(int64(0), equity.Int64-nav)+dayPnL <= -(nav-dayPnL)*3/100:
		return "DAILY_LOSS_LIMIT", nil
	case min(nav, equity.Int64) <= peak-peak/10:
		return "DRAWDOWN_LIMIT", nil
	case losses:
		return "LOSS_STREAK", nil
	}
	return "", nil
}

func assessStrategy(d SecurityDetail, strategy string, prediction, reason sql.NullString, smart bool) (paper.Decision, bool, bool, string) {
	decision := paper.Assess(d.Report, d.Evidence, smart, time.Now().UTC())
	// The sampler records its own buys. AR-S2 always requires the causal model's BUY.
	strictAtScreen := paper.Assess(d.Report, d.Evidence, smart, d.Evidence.DecisionAt)
	sample := strategy == paper.SamplePolicy || (strategy == paper.CandidatePolicy && !strictAtScreen.InProfile())
	if sample {
		decision = paper.Decision{Reason: "ENTRY_GATE", Components: map[string]int{}}
		if paper.SampleProbe(d.Report, d.Evidence) && paper.SampleReady(d.Report, d.Evidence, time.Now()) {
			decision.Reason = "QUALIFIED"
		}
	}
	momentumTrial := strategy == paper.CandidatePolicy && prediction.String == "BUY" && reason.String == "PAPER_MOMENTUM_TRIAL"
	if strategy == paper.CandidatePolicy && decision.InProfile() {
		_, strict := screeningProbe(d.Evidence, d.Report.Mint)
		switch {
		case d.Report.Features["maxImpactBps"] > shield.MaxEntryImpactBps:
			decision.Reason = "PRICE_IMPACT"
		case !strict:
			decision.Reason = "ENTRY_GATE"
		case prediction.String == "BUY" && paper.EarlyPool(d.Evidence):
			if reason.String == "EARLY_MOMENTUM" {
				decision.Reason = "QUALIFIED"
			} else {
				decision.Reason = "EARLY_POOL_SUPPORT"
			}
		case momentumTrial:
			if d.Evidence.Pair.PriceChange["h1"] > 0 && d.Report.Features["netVolumeFlow1h"] > 0 {
				_, ok := paper.MomentumEntryQuotes(d.Evidence.Quotes[0], d.Evidence.Quotes[1], d.Report.Mint, paper.Notional, d.Evidence.DecisionAt, d.Evidence.Pair.PriceChange["m5"])
				if ok {
					decision.Reason = "QUALIFIED"
					break
				}
			}
			decision.Reason = "RISK_OR_EDGE"
		case prediction.String == "BUY" && (reason.String == "QUALIFIED" || reason.String == "PAPER_MODEL_TRIAL"):
			decision.Reason = "QUALIFIED"
		case (prediction.String == "WAIT" || prediction.String == "BLOCK") && reason.String != "" && reason.String != "QUALIFIED":
			decision.Reason = reason.String
		default:
			decision.Reason = "INVALID_PREDICTION"
		}
	}
	if d.Replay != "VERIFIED" {
		decision.Reason = "REPLAY_UNVERIFIED"
	}
	var signal string
	if sample {
		signal = paper.SampleSignal(d.Evidence)
	} else if d.Evidence.Trace != nil && len(d.Evidence.Trace.Transaction.Signatures) > 0 {
		signal = d.Evidence.Trace.Transaction.Signatures[0]
	}
	if signal == "" && decision.Reason == "QUALIFIED" {
		decision.Reason = "MISSING_SIGNAL"
	}
	return decision, sample, momentumTrial, signal
}
