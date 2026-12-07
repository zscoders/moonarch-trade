package workspace

import (
	"context"
	"database/sql"
	"encoding/json"
	"slices"
	"sort"
	"time"

	"moonarch-backend/internal/paper"
	"moonarch-backend/internal/shield"
)

type ScreeningObservation struct {
	SampleEligible bool          `json:"sampleEligible"`
	Snapshot       int64         `json:"snapshot,string"`
	Mint           string        `json:"mint"`
	Pool           string        `json:"pool"`
	Symbol         string        `json:"symbol"`
	DEX            string        `json:"dex"`
	AsOf           time.Time     `json:"asOf"`
	Verdict        string        `json:"verdict"`
	Gates          []shield.Gate `json:"gates"`
	PairAt         *time.Time    `json:"pairAt"`
	MarketCapUSD   *float64      `json:"marketCapUsd"`
	Change5mPct    *float64      `json:"change5mPct"`
	Change1hPct    *float64      `json:"change1hPct"`
	Buys5m         *int64        `json:"buys5m"`
	Sells5m        *int64        `json:"sells5m"`
}

type DiscoveredPool struct {
	Sequence int64     `json:"sequence,string"`
	Symbol   string    `json:"symbol"`
	Pool     string    `json:"pool"`
	Dex      string    `json:"dex"`
	At       time.Time `json:"at"`
}

type ScannerCursor struct {
	Screen    int64
	Discovery int64
}

func (s Store) ScannerCursor(ctx context.Context) (ScannerCursor, error) {
	var c ScannerCursor
	err := s.DB.QueryRowContext(ctx, `SELECT coalesce((SELECT max(id) FROM token_security_snapshots),0),
 coalesce((SELECT max(sequence) FROM market_events WHERE source='discovery' AND kind='pool.discovered'),0)`).Scan(&c.Screen, &c.Discovery)
	return c, err
}

type ScreeningActivity struct {
	Discoveries      []DiscoveredPool `json:"discoveries"`
	DiscoveryThrough int64            `json:"discoveryThrough,string"`
	AsOf             time.Time        `json:"asOf"`
	Through          int64            `json:"through,string"`
	Screens15m       int              `json:"screens15m"`
	Pools15m         int              `json:"pools15m"`
	Counts           struct {
		Discovered int `json:"discovered"`
		SmallCap   int `json:"smallCap"`
		MidCap     int `json:"midCap"`
		Scanning   int `json:"scanning"`
		Candidates int `json:"candidates"`
		Rejected   int `json:"rejected"`
	} `json:"counts"`
	Recent    []ScreeningObservation `json:"recent"`
	Watchlist []ScreeningObservation `json:"watchlist"`
}

// ScreeningActivity reads immutable screens shared by both workspaces. A
// rescreen appears in Recent even if its pool's verdict stays the same.
func (s Store) ScreeningActivity(ctx context.Context) (ScreeningActivity, error) {
	result := ScreeningActivity{Discoveries: []DiscoveredPool{}, Recent: []ScreeningObservation{}, Watchlist: []ScreeningObservation{}}
	tx, err := s.DB.BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return result, err
	}
	defer tx.Rollback()
	err = tx.QueryRowContext(ctx, `WITH volume AS (
  SELECT count(*) AS screens,count(DISTINCT discovery) AS pools FROM token_security_snapshots
  WHERE observed_at BETWEEN now()-interval '15 minutes' AND now()
), counts AS (
  SELECT count(*),
         count(*) FILTER (WHERE m.payload->'marketCap' >= '100000'::jsonb AND m.payload->'marketCap' < '1000000'::jsonb AND jsonb_typeof(m.payload->'marketCap')='number'),
         count(*) FILTER (WHERE m.payload->'marketCap' BETWEEN '1000000'::jsonb AND '50000000'::jsonb AND jsonb_typeof(m.payload->'marketCap')='number'),
         count(*) FILTER(WHERE t.verdict IS NULL),count(*) FILTER(WHERE t.verdict='PASS'),
         count(*) FILTER(WHERE t.verdict='BLOCK')
  FROM market_events m LEFT JOIN LATERAL (
    SELECT s.report->>'verdict' AS verdict FROM token_security_snapshots s
    WHERE s.discovery=m.sequence ORDER BY s.id DESC LIMIT 1
  ) t ON true WHERE m.source='discovery' AND m.kind='pool.discovered'
)
SELECT now(),coalesce((SELECT max(id) FROM token_security_snapshots),0),volume.*,counts.*
FROM volume CROSS JOIN counts`).Scan(&result.AsOf, &result.Through, &result.Screens15m, &result.Pools15m,
		&result.Counts.Discovered, &result.Counts.SmallCap, &result.Counts.MidCap, &result.Counts.Scanning, &result.Counts.Candidates, &result.Counts.Rejected)
	if err != nil {
		return result, err
	}

	discovered, err := tx.QueryContext(ctx, `SELECT sequence,event_key,coalesce(payload#>>'{baseToken,symbol}',''),coalesce(payload->>'dexId',''),observed_at
 FROM market_events WHERE source='discovery' AND kind='pool.discovered' ORDER BY sequence DESC LIMIT 4`)
	if err != nil {
		return result, err
	}
	defer discovered.Close()
	for discovered.Next() {
		var pool DiscoveredPool
		if err := discovered.Scan(&pool.Sequence, &pool.Pool, &pool.Symbol, &pool.Dex, &pool.At); err != nil {
			return result, err
		}
		result.Discoveries = append(result.Discoveries, pool)
	}
	if err := discovered.Err(); err != nil {
		return result, err
	}
	discovered.Close()
	if len(result.Discoveries) > 0 {
		result.DiscoveryThrough = result.Discoveries[0].Sequence
	}

	// Bound evidence reads by event count (activity) or indexed observation time
	// (the entire fresh watch universe). Fetch the pair fields, never the holder graph.
	rows, err := tx.QueryContext(ctx, `WITH recent AS (
  SELECT id FROM token_security_snapshots ORDER BY id DESC LIMIT 12
), fresh AS (
  SELECT s.id FROM token_security_snapshots s
  WHERE s.observed_at BETWEEN now()-interval '5 minutes' AND now()
    AND NOT EXISTS (SELECT 1 FROM token_security_snapshots newer WHERE newer.discovery=s.discovery AND newer.id>s.id)
), chosen AS (
  SELECT id, bool_or(recent) AS recent, bool_or(fresh) AS fresh FROM (
    SELECT id,true AS recent,false AS fresh FROM recent UNION ALL SELECT id,false,true FROM fresh
  ) u GROUP BY id
)
SELECT s.id,s.report,s.evidence->'pair',s.evidence->'pairAt',
       coalesce(s.evidence#>>'{issues,dex}',''),s.sample_eligible,c.recent,c.fresh
FROM chosen c JOIN token_security_snapshots s ON s.id=c.id ORDER BY s.id DESC`)
	if err != nil {
		return result, err
	}
	defer rows.Close()
	for rows.Next() {
		var row ScreeningObservation
		var id int64
		var report, pair, pairAt []byte
		var issue string
		var recent, fresh bool
		if err = rows.Scan(&id, &report, &pair, &pairAt, &issue, &row.SampleEligible, &recent, &fresh); err != nil {
			return result, err
		}
		if err = json.Unmarshal(report, &row); err != nil {
			return result, err
		}
		row.Snapshot = id
		if err = row.readMarket(pair, pairAt, issue); err != nil {
			return result, err
		}
		if recent {
			result.Recent = append(result.Recent, row)
		}
		if fresh && row.watchable(result.AsOf) {
			result.Watchlist = append(result.Watchlist, row)
		}
	}
	if err = rows.Err(); err != nil {
		return result, err
	}
	rows.Close()
	sort.Slice(result.Watchlist, func(i, j int) bool {
		return screeningRanksBefore(result.Watchlist[i], result.Watchlist[j])
	})
	result.Watchlist = result.Watchlist[:min(len(result.Watchlist), 8)]
	return result, tx.Commit()
}

func (r *ScreeningObservation) readMarket(raw, rawPairAt []byte, issue string) error {
	// Both timestamps come from the archived JSON. Casting just the pair time to
	// timestamptz can round it past the report's nanosecond-precision AsOf.
	var at time.Time
	if len(rawPairAt) > 0 {
		if err := json.Unmarshal(rawPairAt, &at); err != nil {
			return err
		}
	}
	if at.IsZero() {
		return nil
	}
	r.PairAt = &at
	invalid := slices.ContainsFunc(r.Gates, func(g shield.Gate) bool {
		return g.Code == "DISCOVERY_INVALID" || g.Code == "PAIR_MISMATCH"
	})
	if invalid || issue != "" || len(raw) == 0 || !paper.Fresh(at, r.AsOf, 90*time.Second) {
		return nil
	}
	var p shield.Pair
	if err := json.Unmarshal(raw, &p); err != nil {
		return err
	}
	if p.ChainID != "solana" || p.BaseToken.Address != r.Mint || p.DexID != r.DEX || p.PairAddress != r.Pool {
		return nil
	}
	r.MarketCapUSD = p.MarketCap
	if v, ok := p.PriceChange["m5"]; ok {
		r.Change5mPct = &v
	}
	if v, ok := p.PriceChange["h1"]; ok {
		r.Change1hPct = &v
	}
	r.Buys5m, r.Sells5m = p.Txns["m5"].Buys, p.Txns["m5"].Sells
	return nil
}

func (r ScreeningObservation) watchable(now time.Time) bool {
	return r.PairAt != nil && paper.Fresh(*r.PairAt, now, 5*time.Minute) &&
		r.MarketCapUSD != nil && *r.MarketCapUSD >= 100_000 && *r.MarketCapUSD <= 50_000_000 &&
		r.Change5mPct != nil && *r.Change5mPct > 0 && r.Buys5m != nil && r.Sells5m != nil &&
		*r.Sells5m >= 0 && *r.Buys5m > *r.Sells5m
}

func screeningRanksBefore(a, b ScreeningObservation) bool {
	if *a.Change5mPct != *b.Change5mPct {
		return *a.Change5mPct > *b.Change5mPct
	}
	if !a.PairAt.Equal(*b.PairAt) {
		return a.PairAt.After(*b.PairAt)
	}
	return a.Snapshot > b.Snapshot
}
