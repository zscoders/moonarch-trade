package workspace

import (
	"context"
	"database/sql"
	"encoding/json"
	"time"

	"moonarch-backend/internal/paper"
	"moonarch-backend/internal/shield"
)

// GrowthResearchCandidate selects only from completed screens available at the
// call's timestamp. WATCH uses the same pair validation and ranking as the UI.
func GrowthResearchCandidate(ctx context.Context, conn *sql.Conn, now time.Time) (ScreeningObservation, string, error) {
	var best ScreeningObservation
	var source string
	rows, err := conn.QueryContext(ctx, `SELECT s.id,s.report,s.evidence->'pair',s.evidence->'pairAt',
 coalesce(s.evidence#>>'{issues,dex}','') FROM token_security_snapshots s
 WHERE s.observed_at BETWEEN $1::timestamptz-interval '5 minutes' AND $1 AND s.rule_version=$2
 AND NOT EXISTS(SELECT 1 FROM token_security_snapshots n WHERE n.discovery=s.discovery AND n.id>s.id)
 AND NOT EXISTS(SELECT 1 FROM research_growth_entries g WHERE g.screen_id=s.id)
 ORDER BY s.id DESC`, now, shield.Version)
	if err != nil {
		return best, "", err
	}
	defer rows.Close()
	for rows.Next() {
		var r ScreeningObservation
		var id int64
		var report, pair, pairAt []byte
		var issue string
		if err = rows.Scan(&id, &report, &pair, &pairAt, &issue); err != nil {
			return best, "", err
		}
		if err = json.Unmarshal(report, &r); err != nil {
			return best, "", err
		}
		r.Snapshot = id
		if err = r.readMarket(pair, pairAt, issue); err != nil {
			return best, "", err
		}
		if r.Verdict == "PASS" && r.MarketCapUSD != nil && r.PairAt != nil && paper.Fresh(*r.PairAt, now, 90*time.Second) && paper.Fresh(r.AsOf, now, 90*time.Second) {
			return r, "PASS", nil
		}
		if !r.watchable(now) {
			continue
		}
		if source == "" || screeningRanksBefore(r, best) {
			best, source = r, "WATCH"
		}
	}
	return best, source, rows.Err()
}
