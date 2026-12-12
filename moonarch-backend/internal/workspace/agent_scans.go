package workspace

import (
	"context"
	"database/sql"
	"encoding/json"
	"strconv"
	"time"

	"moonarch-backend/internal/paper"
)

// One shared screen precedes the five policy decisions. Include rejected pools
// without manufacturing five WAIT decisions or sending holder evidence to the UI.
type AgentScan struct {
	Full     bool      `json:"full"`
	ID       string    `json:"id"`
	At       time.Time `json:"at"`
	Mint     string    `json:"mint"`
	Pool     string    `json:"pool"`
	Symbol   string    `json:"symbol"`
	DEX      string    `json:"dex"`
	Eligible bool      `json:"eligible"`
	Reason   string    `json:"reason"`
	Trades5m int64     `json:"trades5m"`
}

func scanReason(r ScreeningObservation, quoteIssue string) string {
	switch {
	case r.SampleEligible:
		return ""
	case r.PreflightReason != "":
		return r.PreflightReason
	case quoteIssue != "":
		return "QUOTE_" + quoteIssue
	case r.MarketCapUSD != nil && !paper.InMarketCapRange(r.MarketCapUSD):
		return "OUTSIDE_MARKET_CAP"
	case r.Buys5m != nil && *r.Buys5m == 0:
		return "NO_RECENT_BUYS"
	}
	for _, g := range r.Gates {
		if g.Status == "RISK" && g.Code != "LOW_ORGANIC_BUYS" && g.Code != "PRICE_IMPACT" {
			return g.Code
		}
	}
	return "SCREEN_INELIGIBLE"
}

const scanPage = 48

func agentScans(ctx context.Context, db interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}, after int64, initial bool) ([]AgentScan, int64, bool, error) {
	order := "ASC"
	if initial {
		order = "DESC"
	}
	rows, err := db.QueryContext(ctx, `SELECT id,observed_at,report,sample_eligible,preflight_reason,
 evidence->'pair',evidence->'pairAt',coalesce(evidence#>>'{issues,dex}',''),coalesce(evidence#>>'{issues,quotes}','')
 FROM token_security_snapshots WHERE id>$1 ORDER BY id `+order+` LIMIT $2`, after, scanPage)
	if err != nil {
		return nil, after, false, err
	}
	defer rows.Close()
	scans := make([]AgentScan, 0)
	for rows.Next() {
		var r ScreeningObservation
		var id int64
		var at time.Time
		var report, pair, pairAt []byte
		var dexIssue, quoteIssue string
		if err := rows.Scan(&id, &at, &report, &r.SampleEligible, &r.PreflightReason, &pair, &pairAt, &dexIssue, &quoteIssue); err != nil {
			return nil, after, false, err
		}
		if err := json.Unmarshal(report, &r); err != nil {
			return nil, after, false, err
		}
		scan := AgentScan{Full: r.PreflightReason == "", ID: strconv.FormatInt(id, 10), At: at, Mint: r.Mint, Pool: r.Pool, Symbol: r.Symbol, DEX: r.DEX, Eligible: r.SampleEligible}
		if r.readMarket(pair, pairAt, dexIssue) == nil && r.Buys5m != nil && r.Sells5m != nil && *r.Buys5m >= 0 && *r.Sells5m >= 0 {
			scan.Trades5m = *r.Buys5m + *r.Sells5m
		}
		scan.Reason = scanReason(r, quoteIssue)
		scans = append(scans, scan)
		after = max(after, id)
	}
	return scans, after, !initial && len(scans) == scanPage, rows.Err()
}

func (s Store) AgentScans(ctx context.Context, after int64, initial bool) ([]AgentScan, int64, bool, error) {
	return agentScans(ctx, s.DB, after, initial)
}
