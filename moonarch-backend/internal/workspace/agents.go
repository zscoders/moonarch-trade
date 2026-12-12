package workspace

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strconv"
	"sync"
	"time"

	"moonarch-backend/internal/market"
	"moonarch-backend/internal/paper"
	"moonarch-backend/internal/shield"
)

const archivedAgentModes = "('PAPER_BLITZ','PAPER_SAGE','PAPER_HYPE','PAPER_HEX','PAPER_GHOST')"

const agentModes = "('PAPER_V2_BLITZ','PAPER_V2_SAGE','PAPER_V2_HYPE','PAPER_V2_HEX','PAPER_V2_GHOST')"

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

// Keep V1 positions on their original ledger and exit profile until settled.
func (s Store) RetiredAgentExits(ctx context.Context) ([]Simulator, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT session_id FROM paper_engine e WHERE mode IN `+archivedAgentModes+`
 AND EXISTS(SELECT 1 FROM paper_positions p WHERE p.session_id=e.session_id AND p.state<>'CLOSED')`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var sims []Simulator
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			return nil, err
		}
		sims = append(sims, Simulator{s, id})
	}
	return sims, rows.Err()
}

func RunAgentEntries(ctx context.Context, agents []Simulator, q Quoter) {
	var wg sync.WaitGroup
	quotes := &agentQuotes{q: q}
	for _, sim := range agents {
		wg.Go(func() {
			worker(ctx, 500*time.Millisecond, "agent entries", func(tick context.Context) error { return sim.agentEntry(tick, quotes) })
		})
	}
	wg.Wait()
}

// Coalesce identical notional requests for a screen without sharing the
// decisions or holding any account lock over the network.
type agentQuotes struct {
	q     Quoter
	cache sync.Map
}
type roundTrip struct {
	buy, sell shield.Quote
	issue     string
}

func (a *agentQuotes) pair(ctx context.Context, id int64, d SecurityDetail, size int64, retry bool) roundTrip {
	mint := d.Report.Mint
	key := [2]int64{id, size}
	amount := strconv.FormatInt(size, 10)
	if ev := d.Evidence; ev.ReverseAtMinimum && len(ev.Quotes) == 2 && ev.Quotes[1].Parent == ev.Quotes[0].Order.RequestID {
		b, r := ev.Quotes[0], ev.Quotes[1]
		if _, ok := paper.SizedEntryQuotes(b, r, mint, size, time.Now()); ok {
			return roundTrip{b, r, ""}
		}
	}
	once := func() roundTrip {
		b, err := a.q.PaperQuote(ctx, shield.USDC, mint, amount)
		if err != nil {
			return roundTrip{issue: "BUY_" + market.IssueCode(err)}
		}
		qty, ok := paper.Minimum(b, shield.USDC, mint, amount, time.Now())
		if !ok {
			return roundTrip{issue: "BUY_QUOTE_INVALID"}
		}
		sell, err := a.q.PaperQuote(ctx, mint, shield.USDC, qty)
		if err != nil {
			return roundTrip{issue: "REVERSE_" + market.IssueCode(err)}
		}
		sell.Parent = b.Order.RequestID
		return roundTrip{b, sell, ""}
	}
	fetch := sync.OnceValue(func() roundTrip {
		result := once()
		// The transport enforces Jupiter's shared cooldown. On a failed reverse
		// start a new pair so the original buy cannot age into a fill.
		if retry && ctx.Err() == nil && (result.issue == "BUY_RATE_LIMITED" || result.issue == "REVERSE_RATE_LIMITED") {
			return once()
		}
		return result
	})
	f, loaded := a.cache.LoadOrStore(key, fetch)
	if !loaded {
		defer time.AfterFunc(2*time.Second, func() { a.cache.Delete(key) })
	}
	return f.(func() roundTrip)()
}

// Every V2 book consumes fresh full screens, including those excluded from
// the legacy sampler. Preflight skips are already on the shared scan tape.
func (s Simulator) agentEntry(ctx context.Context, quotes *agentQuotes) error {
	var last, id int64
	var mint, policy string
	var trending, available bool
	err := s.DB.QueryRowContext(ctx, `SELECT a.last_screen,e.strategy,s.id,s.mint,
 NOT EXISTS(SELECT 1 FROM paper_positions p WHERE p.session_id=e.session_id AND p.state<>'CLOSED'),
 EXISTS(SELECT 1 FROM discovery_cohorts c WHERE c.discovery=s.discovery
 AND c.cohort IN ('jupiter_trending_5m','jupiter_trending_24h') AND c.first_seen_at<=s.observed_at
 AND c.last_flow_observation BETWEEN s.observed_at-interval '5 minutes' AND s.observed_at)
 FROM paper_agent_v2 a JOIN paper_engine e USING(session_id) CROSS JOIN LATERAL (
 SELECT id,mint,discovery,observed_at FROM token_security_snapshots t
 WHERE t.id>a.last_screen AND t.rule_version=$2 AND t.preflight_reason=''
 AND t.observed_at BETWEEN greatest(a.started_at,now()-interval '90 seconds') AND now()
 AND NOT EXISTS(SELECT 1 FROM token_security_snapshots n WHERE n.discovery=t.discovery AND n.id>t.id)
 ORDER BY t.id LIMIT 1) s
 WHERE a.session_id=$1 AND (e.strategy<>$3 OR a.started_at+interval '24 hours'>now()) AND e.state='RUNNING' AND e.fault=''`, s.SessionID, shield.Version, paper.Blitz24).Scan(&last, &policy, &id, &mint, &available, &trending)
	if errors.Is(err, sql.ErrNoRows) {
		_, err = s.DB.ExecContext(ctx, `UPDATE paper_agent_v2 SET checked_at=clock_timestamp() WHERE session_id=$1
 AND (checked_at IS NULL OR checked_at<now()-interval '5 seconds')`, s.SessionID)
		return err
	}
	if err != nil {
		return err
	}
	d, err := s.Token(ctx, mint, id)
	if err != nil {
		return err
	}
	decision := paper.AgentDecision(policy, d.Report, d.Evidence, trending)
	qualified := decision.Reason == "QUALIFIED"
	now := time.Now()
	issue := agentScreenIssue(d, mint, now)
	requote := false
	size := paper.Notional
	profile := "micro/1"
	if policy == paper.Blitz24 {
		profile = exitBlitz24Profile
		switch issue {
		case "QUOTE_RATE_LIMITED", "ROUND_TRIP_COST", "PRICE_IMPACT":
			if qualified && paper.BlitzRequoteReady(d.Report, d.Evidence, now) {
				issue = ""
				requote = true
			}
		}
		if qualified && available && issue == "" {
			size, issue, err = blitzTicket(ctx, s.DB, s.SessionID)
			if err != nil {
				return err
			}
		}
	}
	var pair roundTrip
	if qualified && available && issue == "" {
		pair = quotes.pair(ctx, id, d, size, policy == paper.Blitz24)
	}
	return s.paperWrite(ctx, func(tx *sql.Tx, e engineRow) error {
		if e.State != "RUNNING" || e.Fault != "" || e.Strategy != policy {
			return nil
		}
		// Concurrent replicas can read the same screen. Only one can advance
		// this book, in the transaction which records its decision and intent.
		res, err := tx.ExecContext(ctx, `UPDATE paper_agent_v2 SET last_screen=$2,evaluated=evaluated+1,
  qualified=qualified+CASE WHEN $4 THEN 1 ELSE 0 END,checked_at=clock_timestamp()
  WHERE session_id=$1 AND last_screen=$3`, e.ID, id, last, qualified)
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil || n == 0 {
			return err
		}
		action, reason := "WATCHING", decision.Reason
		var pos int64
		if issue != "" {
			action, reason = "REJECTED", issue
		} else if qualified {
			action = "REJECTED"
			signal := paper.SampleSignal(d.Evidence)
			if requote && signal == "" {
				signal = pair.buy.Order.RequestID
				if len(d.Evidence.Quotes) == 1 {
					signal = d.Evidence.Quotes[0].Order.RequestID
				}
			}
			reason, err = agentAccountGate(ctx, tx, e.ID, d.Discovery.Sequence, signal, size)
			if err != nil {
				return err
			}
			if reason == "" && !available {
				reason = "POSITION_OR_CAPITAL_LIMIT"
			}
			if reason == "" {
				reason = pair.issue
			}
			if reason == "" && policy == paper.Blitz24 {
				var current int64
				current, reason, err = blitzTicket(ctx, tx, e.ID)
				if err != nil {
					return err
				}
				if reason == "" && current != size {
					reason = "SIZE_CHANGED"
				}
			}
			if reason == "" {
				if _, err = tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock(64721,2)"); err != nil {
					return err
				}
				var superseded bool
				if err = tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM token_security_snapshots WHERE discovery=$1 AND id>$2)", d.Discovery.Sequence, id).Scan(&superseded); err != nil {
					return err
				}
				now := time.Now().UTC()
				qty, ok := paper.SizedEntryQuotes(pair.buy, pair.sell, mint, size, now)
				_, covered := paper.MomentumEntryQuotes(pair.buy, pair.sell, mint, size, now, d.Evidence.Pair.PriceChange["m5"])
				switch {
				case superseded:
					reason = "SCREEN_SUPERSEDED"
				case !paper.SampleReady(d.Report, d.Evidence, now) && !(requote && paper.BlitzRequoteReady(d.Report, d.Evidence, now)):
					reason = "SCREEN_STALE"
				case !ok:
					reason = "STALE_OR_UNECONOMIC_QUOTE"
				case (policy == paper.Blitz || paper.EarlyPool(d.Evidence)) && !covered:
					reason = "MOMENTUM_BELOW_FRESH_COST"
				default:
					buy, err := json.Marshal(pair.buy)
					if err != nil {
						return err
					}
					sell, err := json.Marshal(pair.sell)
					if err != nil {
						return err
					}
					err = tx.QueryRowContext(ctx, `INSERT INTO paper_positions(session_id,screen_id,discovery,mint,symbol,state,quantity,entry_quote,entry_probe,entry_notional,simulation_screen,exit_profile)
     SELECT $1,$2,$3,$4,$5,'BUY_PENDING',$6,$7,$8,$9,true,$10
     WHERE $10::text<>'blitz-24h/1' OR EXISTS(SELECT 1 FROM paper_agent_v2
       WHERE session_id=$1 AND started_at+interval '24 hours'>clock_timestamp()) RETURNING id`, e.ID, id, d.Discovery.Sequence, mint, d.Report.Symbol, qty, buy, sell, size, profile).Scan(&pos)
					// The snapshot lock may have been held across the cutoff.
					if errors.Is(err, sql.ErrNoRows) {
						reason = "EXPERIMENT_ENDED"
					} else if err != nil {
						return err
					} else {
						action, reason = "BUY", "QUALIFIED"
					}
				}
			}
		}
		components, err := json.Marshal(decision.Components)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO paper_decisions(session_id,screen_id,policy,action,reason,score,components,signal_reason)
   VALUES($1,$2,$3,$4,$5,$6,$7,$8)`, e.ID, id, policy, action, reason, decision.Score, components, decision.Reason)
		if err != nil {
			return err
		}
		if pos != 0 {
			return event(ctx, tx, e, "BUY_DECISION", pos)
		}
		return nil
	})
}

func agentScreenIssue(d SecurityDetail, mint string, now time.Time) string {
	ev := d.Evidence
	switch {
	case d.Replay != "VERIFIED" || d.Report.Mint != mint:
		return "SCREEN_UNVERIFIED"
	case ev.Issues["dex"] != "":
		return "DEX_" + ev.Issues["dex"]
	case !paper.InMarketCapRange(ev.Pair.MarketCap):
		return "OUTSIDE_MARKET_CAP"
	case ev.Issues["quotes"] != "":
		return "QUOTE_" + ev.Issues["quotes"]
	}
	if code := shield.SimulationIssue(d.Report); code != "" {
		return code
	}
	switch {
	case ev.Pair.Txns["m5"].Buys != nil && *ev.Pair.Txns["m5"].Buys == 0:
		return "NO_RECENT_BUYS"
	case !paper.SampleReady(d.Report, ev, now):
		return "MARKET_NOT_READY"
	case len(ev.Quotes) != 2 || ev.Quotes[1].Parent != ev.Quotes[0].Order.RequestID || paper.SampleSignal(ev) == "":
		return "INVALID_QUOTE_PAIR"
	case paper.EarlyPool(ev) && !paper.SampleProbe(d.Report, ev):
		return "EARLY_POOL_GATE"
	}
	return ""
}

func agentAccountGate(ctx context.Context, tx *sql.Tx, id string, discovery int64, signal string, size int64) (string, error) {
	var running, ready, room, used bool
	err := tx.QueryRowContext(ctx, `SELECT e.state='RUNNING',coalesce(e.fault='' AND e.recovered_at IS NOT NULL AND
 e.exit_heartbeat>clock_timestamp()-interval '12 seconds' AND e.last_audit>clock_timestamp()-interval '12 seconds',false),
 cap.next_entry=$4 AND cap.equity IS NOT NULL,
 EXISTS(SELECT 1 FROM paper_positions p JOIN token_security_snapshots t ON p.screen_id=t.id
 WHERE p.session_id=$1 AND p.discovery=$2 AND coalesce(t.evidence#>>'{quotes,0,order,RequestID}',p.entry_quote#>>'{order,RequestID}')=$3)
 FROM paper_engine e JOIN paper_capacity cap USING(session_id) WHERE session_id=$1`, id, discovery, signal, size).Scan(&running, &ready, &room, &used)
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
