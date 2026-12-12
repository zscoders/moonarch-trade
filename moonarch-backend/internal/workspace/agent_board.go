package workspace

import (
	"context"
	"database/sql"
	"encoding/json"
	"time"

	"moonarch-backend/internal/paper"
)

type AgentBoard struct {
	Blitz24        json.RawMessage `json:"blitz24"`
	Archive        json.RawMessage `json:"archive"`
	Full15m        int             `json:"full15m"`
	StartedAt      time.Time       `json:"startedAt"`
	CheckedAt      *time.Time      `json:"checkedAt"`
	LatestScreenAt *time.Time      `json:"latestScreenAt"`
	LatestToken    json.RawMessage `json:"latestToken"`
	Scans          []AgentScan     `json:"scans,omitempty"`
	Events         []AgentEvent    `json:"events,omitempty"`
	Screens15m     int             `json:"screens15m"`
	Tokens15m      int             `json:"tokens15m"`
	Eligible15m    int             `json:"eligible15m"`
	Evaluated      int64           `json:"evaluated"`
	Agents         []AgentBook     `json:"agents"`
}
type AgentBook struct {
	Evaluated int64      `json:"evaluated"`
	Qualified int64      `json:"qualified"`
	Threshold int        `json:"threshold"`
	CheckedAt *time.Time `json:"checkedAt"`

	Policy         string          `json:"policy"`
	ID             string          `json:"sessionId"`
	Version        int64           `json:"version,string"`
	State          string          `json:"state"`
	Fault          string          `json:"fault"`
	Healthy        bool            `json:"healthy"`
	Cash           int64           `json:"cash"`
	Reserve        int64           `json:"reserve"`
	FeeBalance     int64           `json:"feeBalance"`
	Equity         *int64          `json:"equity"`
	Net            int64           `json:"realized"`
	Fees           int64           `json:"fees"`
	Open           int             `json:"open"`
	Closed         int             `json:"closed"`
	Wins           int             `json:"wins"`
	MaxDrawdownPct float64         `json:"settledDrawdownPct"`
	Decisions      json.RawMessage `json:"decisions"`
	HourTrends     json.RawMessage `json:"hourTrends"`
	Positions      json.RawMessage `json:"positions"`
}

func (s Store) AgentBoard(ctx context.Context) (AgentBoard, error) {
	return s.ReadAgentBoard(ctx, false)
}

func (s Store) ReadAgentBoard(ctx context.Context, includeScans bool) (AgentBoard, error) {
	var a AgentBoard
	if includeScans {
		events, _, _, err := s.AgentEvents(ctx, AgentCursor{}, true)
		if err != nil {
			return a, err
		}
		a.Events = events
	}
	tx, err := s.DB.BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return a, err
	}
	defer tx.Rollback()
	if includeScans {
		a.Scans, _, _, err = agentScans(ctx, tx, 0, true)
		if err != nil {
			return a, err
		}
	}
	if err = tx.QueryRowContext(ctx, `SELECT count(*),count(DISTINCT mint),count(*) FILTER(WHERE sample_eligible),count(*) FILTER(WHERE preflight_reason='')
 FROM token_security_snapshots WHERE observed_at BETWEEN now()-interval '15 minutes' AND now()`).Scan(&a.Screens15m, &a.Tokens15m, &a.Eligible15m, &a.Full15m); err != nil {
		return a, err
	}
	if err = tx.QueryRowContext(ctx, `SELECT started_at,checked_at,evaluated,t.observed_at,
 coalesce(t.token,'null'::jsonb) FROM (SELECT min(started_at) started_at,CASE WHEN count(checked_at)=count(*) THEN min(checked_at) END checked_at,sum(evaluated) evaluated FROM paper_agent_v2 JOIN paper_engine USING(session_id) WHERE mode IN `+agentModes+`) progress LEFT JOIN LATERAL
 (SELECT observed_at,jsonb_build_object('mint',mint,'pool',report->>'pool','symbol',report->>'symbol') token
 FROM token_security_snapshots ORDER BY id DESC LIMIT 1) t ON true`).Scan(&a.StartedAt, &a.CheckedAt, &a.Evaluated, &a.LatestScreenAt, &a.LatestToken); err != nil {
		return a, err
	}
	if err = tx.QueryRowContext(ctx, `SELECT coalesce(jsonb_agg(jsonb_build_object(
 'policy',e.strategy,'closed',h.closed,'wins',h.wins,'realized',b.realized,'open',h.active,
 'evaluated',(SELECT count(*) FROM paper_decisions d WHERE d.session_id=e.session_id))
 ORDER BY b.realized DESC,e.strategy),'[]') FROM paper_engine e JOIN paper_balances b USING(session_id)
 CROSS JOIN LATERAL (SELECT count(*) FILTER (WHERE state='CLOSED') closed,count(*) FILTER (WHERE realized>0) wins,
 count(*) FILTER (WHERE state<>'CLOSED') active FROM paper_positions WHERE session_id=e.session_id) h
 WHERE e.mode IN `+archivedAgentModes).Scan(&a.Archive); err != nil {
		return a, err
	}
	if err = tx.QueryRowContext(ctx, blitz24Board).Scan(&a.Blitz24); err != nil {
		return a, err
	}
	// Drawdown uses settled positions including both fees. A stranded/open trade
	// remains visible even when there is no executable quote for total equity.
	rows, err := tx.QueryContext(ctx, `SELECT e.strategy,e.session_id,e.version,e.state,e.fault,
 coalesce(e.exit_heartbeat>now()-interval '12 seconds' AND e.last_audit>now()-interval '12 seconds',false),
 b.cash,b.reserve,b.fees,c.equity,b.realized,b.expenses,c.slots,h.closed,h.wins,h.dd,d.rows,p.rows,tr.rows,a.evaluated,a.qualified,a.checked_at
 FROM paper_engine e JOIN paper_agent_v2 a USING(session_id) JOIN paper_balances b USING(session_id) JOIN paper_capacity c USING(session_id)
 CROSS JOIN LATERAL (SELECT count(*) closed,count(*) FILTER(WHERE realized>0) wins,
 coalesce(max(100.0*(peak-nav)/peak),0)::float8 dd FROM (
 SELECT x.*,greatest(30000000,max(nav) OVER(ORDER BY closed_at,id)) peak FROM (
 SELECT id,closed_at,realized,30000000+sum(realized) OVER(ORDER BY closed_at,id) nav
 FROM paper_positions WHERE session_id=e.session_id AND state='CLOSED') x) y) h
 CROSS JOIN LATERAL (SELECT coalesce(jsonb_agg(v ORDER BY n DESC),'[]') rows FROM (
 SELECT t.id n,jsonb_build_object('screen',t.id::text,'mint',t.mint,'pool',t.report->>'pool','symbol',t.report->>'symbol','action',d.action,
 'reason',d.reason,'signalReason',d.signal_reason,'score',d.score,'components',d.components,'at',d.observed_at) v FROM
 (SELECT * FROM paper_decisions WHERE session_id=e.session_id ORDER BY observed_at DESC LIMIT 5) d
 JOIN token_security_snapshots t ON t.id=d.screen_id) recent) d
 CROSS JOIN LATERAL (SELECT coalesce(jsonb_agg(v ORDER BY n DESC),'[]') rows FROM (
 SELECT id n,jsonb_build_object('screen',screen_id::text,'pool',(SELECT report->>'pool' FROM token_security_snapshots WHERE id=screen_id),'mint',mint,'symbol',symbol,'state',state,
 'at',coalesce(closed_at,opened_at),'reason',coalesce(nullif(exit_reason,''),quote_issue),'net',realized) v
 FROM paper_positions WHERE session_id=e.session_id ORDER BY id DESC LIMIT 5) recent) p
 CROSS JOIN LATERAL (SELECT coalesce(jsonb_agg(to_jsonb(v) ORDER BY trend),'[]') rows FROM (
 SELECT CASE WHEN change IS NULL THEN 'unknown' WHEN change>0 THEN 'up' WHEN change<0 THEN 'down' ELSE 'flat' END trend,
 count(*) closed, count(*) FILTER(WHERE realized>0) wins,sum(realized) net FROM (
 SELECT p.realized,(s.evidence#>>'{pair,priceChange,h1}')::numeric change
 FROM paper_positions p JOIN token_security_snapshots s ON s.id=p.screen_id
 WHERE p.session_id=e.session_id AND p.state='CLOSED') history GROUP BY 1) v) tr
 WHERE e.mode IN `+agentModes+` ORDER BY b.realized DESC,e.strategy`)
	if err != nil {
		return a, err
	}
	defer rows.Close()
	for rows.Next() {
		var b AgentBook
		if err = rows.Scan(&b.Policy, &b.ID, &b.Version, &b.State, &b.Fault, &b.Healthy, &b.Cash, &b.Reserve, &b.FeeBalance, &b.Equity, &b.Net, &b.Fees, &b.Open, &b.Closed, &b.Wins, &b.MaxDrawdownPct, &b.Decisions, &b.Positions, &b.HourTrends, &b.Evaluated, &b.Qualified, &b.CheckedAt); err != nil {
			return a, err
		}
		b.Threshold = paper.AgentThreshold(b.Policy)
		a.Agents = append(a.Agents, b)
	}
	if err = rows.Err(); err != nil {
		return a, err
	}
	return a, tx.Commit()
}
