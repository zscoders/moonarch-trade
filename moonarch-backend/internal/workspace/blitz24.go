package workspace

import (
	"context"
	"database/sql"
)

// Read before quoting, then recheck under the engine lock. Count committed
// entry intents, including a pending fill, in the trailing ten minutes.
func blitzTicket(ctx context.Context, db interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, id string) (int64, string, error) {
	var size int64
	var expired, limited bool
	err := db.QueryRowContext(ctx, `SELECT c.next_entry,a.started_at+interval '24 hours'<=clock_timestamp(),
 (SELECT count(*) FROM paper_positions p WHERE p.session_id=a.session_id
 AND p.opened_at>clock_timestamp()-interval '10 minutes')>=5
 FROM paper_agent_v2 a JOIN paper_capacity c USING(session_id)
 WHERE a.session_id=$1 AND c.strategy='AR-Blitz/24h-1'`, id).Scan(&size, &expired, &limited)
	if err != nil {
		return 0, "", err
	}
	switch {
	case expired:
		return 0, "EXPERIMENT_ENDED", nil
	case limited:
		return 0, "ENTRY_LIMIT_10M", nil
	case size <= 0:
		return 0, "POSITION_OR_CAPITAL_LIMIT", nil
	}
	return size, "", nil
}

// Keep the 24-hour result separate from both the five-way comparison and
// the archived books. The last position may settle after the entry cutoff.
const blitz24Board = `WITH run AS (
 SELECT a.*,a.started_at+interval '24 hours' AS ends_at,e.state,e.version,e.fault,
 coalesce(e.exit_heartbeat>now()-interval '12 seconds' AND e.last_audit>now()-interval '12 seconds'
 AND a.checked_at>now()-interval '20 seconds',false) healthy
 FROM paper_agent_v2 a JOIN paper_engine e USING(session_id) WHERE mode='PAPER_BLITZ_24H'
), trades AS (
 SELECT p.id,p.screen_id,p.opened_at,p.closed_at,p.symbol,p.entry_notional,p.state,
 p.exit_reason,p.quote_issue,p.realized FROM paper_positions p JOIN run USING(session_id)
), curve AS (
 SELECT id,closed_at,30000000+sum(realized) OVER(ORDER BY closed_at,id) balance
 FROM trades WHERE state='CLOSED'
)
SELECT jsonb_build_object(
 'sessionId',r.session_id,'version',r.version::text,'state',r.state,'fault',r.fault,'healthy',r.healthy,
 'startedAt',r.started_at,'endsAt',r.ends_at,'ended',now()>=r.ends_at,
 'evaluated',r.evaluated,'signals',r.qualified,'settled',c.settled,'equity',c.equity,
 'nextEntry',CASE WHEN now()<r.ends_at THEN c.next_entry ELSE 0 END,
 'realized',b.realized,'fees',b.expenses,'open',c.slots,
 'entries10m',(SELECT count(*) FROM trades WHERE opened_at>now()-interval '10 minutes'),
 'closed',(SELECT count(*) FROM curve),
 'wins',(SELECT count(*) FROM trades WHERE realized>0),
 'targets',(SELECT count(*) FROM trades WHERE exit_reason='TAKE_PROFIT' AND state='CLOSED'),
 'curve',coalesce((SELECT jsonb_agg(balance ORDER BY closed_at,id) FROM curve),'[]'),
 'lastDecision',(SELECT jsonb_build_object('symbol',s.report->>'symbol','action',d.action,
 'reason',d.reason,'score',d.score,'at',d.observed_at) FROM paper_decisions d
 JOIN token_security_snapshots s ON s.id=d.screen_id WHERE d.session_id=r.session_id ORDER BY d.observed_at DESC LIMIT 1),
 'trades',coalesce((SELECT jsonb_agg(jsonb_build_object('id',id::text,'symbol',symbol,'openedAt',opened_at,
 'closedAt',closed_at,'size',entry_notional,'state',state,'net',realized,
 'reason',coalesce(nullif(exit_reason,''),quote_issue)) ORDER BY id DESC)
 FROM (SELECT * FROM trades ORDER BY id DESC LIMIT 10) t),'[]')
) FROM run r JOIN paper_capacity c USING(session_id) JOIN paper_balances b USING(session_id)`
