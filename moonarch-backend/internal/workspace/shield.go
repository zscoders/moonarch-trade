package workspace

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"sync"
	"time"

	"moonarch-backend/internal/paper"
	"moonarch-backend/internal/shield"
)

type SecurityReader interface {
	Capture(context.Context, shield.Candidate) shield.Evidence
}

// Legacy discovery validated identifiers before archiving the provider payload.
// Keep malformed optional metrics on an individual blocked record.
func decodeDiscovery(c *shield.Candidate, raw []byte) {
	if json.Unmarshal(raw, &c.Pair) == nil {
		return
	}
	var identity struct {
		ChainID, DexID, PairAddress string
		BaseToken, QuoteToken       shield.Token
	}
	_ = json.Unmarshal(raw, &identity)
	c.Invalid = true
	c.Pair = shield.Pair{ChainID: identity.ChainID, DexID: identity.DexID, PairAddress: identity.PairAddress, BaseToken: identity.BaseToken, QuoteToken: identity.QuoteToken}
}

// Work is selected from the Phase 1 archive. Competing readers may overlap;
// the previous snapshot ID makes committing the same refresh idempotent.
func (s Store) screenOne(ctx context.Context, reader SecurityReader) (bool, error) {
	return s.screenNext(ctx, reader, rotationScan)
}
func (s Store) screenNext(ctx context.Context, reader SecurityReader, lane scanLane) (bool, error) {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	var c shield.Candidate
	var raw []byte
	var prev int64
	var oldSlot uint64
	var oldSupply string
	var oldTime sql.NullTime
	// One turn in eight can revisit the strongest recent executable range.
	// The observer validated each sell quote at receipt. Compare only a complete
	// path for the original quantity, using the latest screen of that pool.
	const volatileScreen = `SELECT s.id FROM research_exit_inputs i
 JOIN token_security_snapshots s ON s.id=i.screen_id
 JOIN research_exit_quotes q ON q.screen_id=i.screen_id AND q.quantity=i.quantity::numeric AND q.issue=''
 WHERE (SELECT slot FROM turn)=4
 AND EXISTS(SELECT 1 FROM paper_engine WHERE state='RUNNING' AND strategy=$9)
 AND i.observed_at BETWEEN now()-interval '30 minutes' AND now()-interval '5 minutes'
 AND s.rule_version=$1 AND (s.sample_eligible OR s.report->>'verdict'='PASS')
 AND (s.report#>>'{features,maxImpactBps}')::numeric BETWEEN 0 AND $7
 AND NOT EXISTS(SELECT 1 FROM token_security_snapshots n WHERE n.discovery=s.discovery AND n.id>s.id)
 AND q.observed_at>=i.observed_at+interval '15 seconds'*q.tick
 AND q.observed_at<i.observed_at+interval '15 seconds'*(q.tick+1)
 GROUP BY s.id HAVING count(*)=12 AND min((q.quote#>>'{order,OtherAmountThreshold}')::numeric)>$8
 AND (max((q.quote#>>'{order,OtherAmountThreshold}')::numeric)-min((q.quote#>>'{order,OtherAmountThreshold}')::numeric))
       > greatest(0,(s.report#>>'{features,roundTripCostBps}')::numeric)*100+2000
 ORDER BY max((q.quote#>>'{order,OtherAmountThreshold}')::numeric)-min((q.quote#>>'{order,OtherAmountThreshold}')::numeric) DESC,
 s.observed_at DESC,s.id DESC LIMIT 1`
	const screenCost = paper.Notional + paper.Fee
	const stopProceeds = screenCost + paper.Fee - (screenCost+49)/50
	// On the existing candidate turn, refresh recently eligible pools in age order.
	// Retain one retry after a miss. All decisions still use the new capture.
	var row *sql.Row
	if lane != rotationScan {
		var claimed bool
		if err := tx.QueryRowContext(ctx, "SELECT pg_try_advisory_xact_lock(64721,$1)", int(lane)).Scan(&claimed); err != nil || !claimed {
			return false, err
		}
	}
	switch lane {
	case freshScan, backlogScan:
		var limited bool
		if err := tx.QueryRowContext(ctx, "SELECT EXISTS("+recentScreenRateLimit+")").Scan(&limited); err != nil || limited {
			return false, err
		}
		if lane == freshScan {
			row = tx.QueryRowContext(ctx, firstScreenPool+freshScreenOrder)
		} else {
			row = tx.QueryRowContext(ctx, firstScreenPool+supportedBacklogOrder)
		}
	case momentumScan:
		row = tx.QueryRowContext(ctx, momentumPool, paper.CandidatePolicy)
	case rotationScan:
		row = tx.QueryRowContext(ctx, `WITH turn AS MATERIALIZED (`+rotationTurn+`),
 recent_paper_candidates AS MATERIALIZED (
 SELECT discovery,max(id) AS last_candidate FROM token_security_snapshots
 WHERE (SELECT slot FROM turn)=6 AND rule_version=$1 AND (sample_eligible OR report->>'verdict'='PASS')
 AND observed_at BETWEEN now()-interval '1 hour' AND now()
 AND (EXISTS(`+blitzScanReady+`) OR EXISTS(SELECT 1 FROM paper_engine WHERE ((mode='PAPER' AND strategy=$9) OR mode IN `+agentModes+`)
            AND state='RUNNING' AND fault=''))
 GROUP BY discovery
 ),
 live_pools AS MATERIALIZED (
 SELECT p.discovery FROM phantom_swaps b JOIN token_security_snapshots p ON p.id=b.screen_id
 WHERE b.side='BUY' AND b.state IN ('SIGNED','FILLED') AND NOT EXISTS(SELECT 1 FROM phantom_swaps x WHERE x.parent=b.id AND x.state='FILLED')
 UNION SELECT p.discovery FROM trading_vaults v JOIN token_security_snapshots p ON p.id=v.screen_id WHERE v.active
 UNION SELECT p.discovery FROM vault_orders o JOIN token_security_snapshots p ON p.id=o.screen_id
 WHERE o.side='BUY' AND o.state='SIGNED'
 ), held_pools AS MATERIALIZED (
 SELECT discovery FROM live_pools UNION SELECT discovery FROM paper_positions WHERE state IN ('OPEN','STRANDED')
 )
 SELECT e.sequence,e.observed_at,e.payload,coalesce(p.id,0),p.observed_at,coalesce((p.evidence#>>'{chain,slot}')::bigint,0),
 coalesce(p.evidence#>>array['chain','values',e.payload#>>'{baseToken,address}','data','parsed','info','supply'],'')
 FROM market_events e CROSS JOIN turn LEFT JOIN research_rescreen_requests req ON req.discovery=e.sequence
 LEFT JOIN discovery_cohorts launch ON launch.discovery=e.sequence AND launch.cohort='new_pumpswap'
   AND launch.first_seen_at>=now()-interval '30 minutes'
   AND (launch.admission->>'pairCreatedAt')::bigint BETWEEN extract(epoch FROM now()-interval '30 minutes')*1000 AND extract(epoch FROM now())*1000
 LEFT JOIN LATERAL (
    SELECT max(last_flow_observation) AS last_flow_observation,
           max(last_flow_observation) FILTER (WHERE cohort IN ('jupiter_trending_5m','jupiter_trending_24h')) AS last_trend
    FROM discovery_cohorts
    WHERE discovery=e.sequence AND cohort IN ('organic_flow','jupiter_trending_5m','jupiter_trending_24h')
 ) flow ON true
 LEFT JOIN LATERAL (SELECT id,previous_id,observed_at,evidence,rule_version,report,sample_eligible FROM token_security_snapshots WHERE discovery=e.sequence AND rule_version IN ($1,$2,$3,$4,$5,$6,$11) ORDER BY id DESC LIMIT 1) p ON true
 LEFT JOIN recent_paper_candidates recent ON recent.discovery=e.sequence AND recent.last_candidate IN (p.id,p.previous_id)
 WHERE e.kind='pool.discovered' AND e.source='discovery' AND (p.id IS NULL OR p.rule_version<>$1 OR p.id<=req.after_screen OR p.observed_at<now()-interval '5 minutes'
 OR (recent.discovery IS NOT NULL AND p.observed_at<now()-interval '60 seconds')
 OR (turn.slot=0 AND launch.discovery IS NOT NULL AND p.observed_at<now()-interval '2 minutes')
 OR (turn.slot IN (0,2) AND e.payload->>'dexId' IN ('pumpswap','orca')
     AND p.observed_at<now()-interval '60 seconds' AND flow.last_trend>p.observed_at
     AND flow.last_trend BETWEEN now()-interval '5 minutes' AND now())
 OR (turn.slot<>0 AND e.sequence IN (SELECT discovery FROM held_pools) AND p.observed_at<now()-interval '10 seconds')
 OR (p.observed_at<now()-interval '60 seconds' AND EXISTS(SELECT 1 FROM paper_positions pos
     WHERE pos.discovery=e.sequence AND pos.state='OPEN' AND pos.exit_profile=$10)))
 ORDER BY (turn.slot=0 AND e.sequence NOT IN (SELECT discovery FROM held_pools)) DESC,
 (turn.slot<>0 AND e.sequence IN (SELECT discovery FROM held_pools)) DESC,
 CASE WHEN e.sequence IN (SELECT discovery FROM held_pools) THEN p.observed_at END ASC NULLS LAST,
 (e.sequence IN (SELECT discovery FROM live_pools)) DESC,
 (req.discovery IS NOT NULL AND coalesce(p.id,0)<=req.after_screen) DESC,
 (p.id=(`+volatileScreen+`)) IS TRUE DESC,
 (turn.slot%2=0 AND p.id IS NULL AND launch.discovery IS NOT NULL AND
  (launch.admission->>'pairCreatedAt')::bigint >= extract(epoch FROM now()-interval '2 minutes')*1000) IS TRUE DESC,
 (turn.slot=0 AND launch.discovery IS NOT NULL) DESC,
 (recent.discovery IS NOT NULL) DESC,
 CASE WHEN recent.discovery IS NOT NULL THEN p.observed_at END ASC NULLS LAST,
 (turn.slot=6 AND
    (p.sample_eligible OR (p.report->'gates' @> '[{"code":"LP_BURNED"}]' AND
     p.report->'gates' @> '[{"code":"MINT_CHECKED"}]' AND p.report->'gates' @> '[{"code":"DEPTH_CHECKED"}]'
     AND (p.report#>>'{features,maxImpactBps}')::numeric<=100
     AND NOT EXISTS(SELECT 1 FROM jsonb_array_elements(p.report->'gates') g
       WHERE g->>'status'='RISK' AND g->>'code' NOT IN ('LOW_ORGANIC_BUYS','PRICE_IMPACT'))))) IS TRUE DESC,
 (CASE WHEN jsonb_typeof(e.payload->'marketCap')='number' THEN
  CASE turn.slot
   WHEN 1 THEN (e.payload->>'marketCap')::numeric>=100000 AND (e.payload->>'marketCap')::numeric<1000000
   WHEN 5 THEN (e.payload->>'marketCap')::numeric>=100000 AND (e.payload->>'marketCap')::numeric<1000000
   WHEN 3 THEN (e.payload->>'marketCap')::numeric BETWEEN 1000000 AND 50000000
   ELSE false END ELSE false END) DESC,
 (turn.slot IN (0,2,4) AND flow.last_flow_observation IS NOT NULL
  AND flow.last_flow_observation > coalesce(p.observed_at,'-infinity'::timestamptz)
  AND flow.last_flow_observation BETWEEN now()-interval '5 minutes' AND now()) DESC,
 (turn.slot IN (0,2) AND e.payload->>'dexId' IN ('pumpswap','orca') AND flow.last_trend
  BETWEEN now()-interval '5 minutes' AND now() AND flow.last_trend>coalesce(p.observed_at,'-infinity'::timestamptz)) IS TRUE DESC,
 (turn.slot%2=1 AND e.payload->>'dexId' IN ('pumpswap','orca')) DESC,
 (turn.slot IN (5,7) AND p.id IS NOT NULL) DESC,
 p.observed_at NULLS FIRST,e.sequence LIMIT 1 FOR NO KEY UPDATE OF e SKIP LOCKED`, shield.Version, shield.LegacyVersion, shield.WhirlpoolVersion, shield.PositionLockVersion, shield.FeeOffsetVersion, shield.CapBandVersion, shield.MaxEntryImpactBps, stopProceeds, paper.CandidatePolicy, exitAdaptiveProfile, shield.FundedDepthVersion)
	}
	err = row.Scan(&c.Sequence, &c.ObservedAt, &raw, &prev, &oldTime, &oldSlot, &oldSupply)
	if lane == freshScan && errors.Is(err, sql.ErrNoRows) {
		err = tx.QueryRowContext(ctx, firstScreenPool+supportedBacklogOrder).Scan(&c.Sequence, &c.ObservedAt, &raw, &prev, &oldTime, &oldSlot, &oldSupply)
	}
	if (lane == freshScan || lane == backlogScan) && errors.Is(err, sql.ErrNoRows) {
		err = tx.QueryRowContext(ctx, firstScreenPool+backlogScreenOrder).Scan(&c.Sequence, &c.ObservedAt, &raw, &prev, &oldTime, &oldSlot, &oldSupply)
	}
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	decodeDiscovery(&c, raw)
	if c.Pair.BaseToken.Address != "" {
		var claimed bool
		if err := tx.QueryRowContext(ctx, "SELECT pg_try_advisory_xact_lock(64723,hashtext($1))", c.Pair.BaseToken.Address).Scan(&claimed); err != nil || !claimed {
			return false, err
		}
	}
	if lane == freshScan || lane == backlogScan {
		// The selection can overlap a commit between its snapshot and row lock.
		var alreadyScreened bool
		if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM token_security_snapshots WHERE discovery=$1)", c.Sequence).Scan(&alreadyScreened); err != nil || alreadyScreened {
			return false, err
		}
	}
	if c.Invalid {
		return true, persistScreen(ctx, tx, c, shield.Evidence{DecisionAt: time.Now().UTC()}, prev, lane)
	}
	readCtx, cancel := context.WithTimeout(ctx, 28*time.Second)
	evidence := reader.Capture(readCtx, c)
	cancel()
	if p, ok := shield.DecodePool(evidence.Chain.Values[c.Pair.PairAddress]); ok && (p.FeeOffset != 0 || p.Boost > 0) && c.Pair.QuoteToken.Address == shield.WrappedSOL {
		ref, err := s.nativeReference(ctx, evidence.DecisionAt)
		if err != nil {
			return false, err
		}
		evidence.NativeReference = ref
	}
	if oldTime.Valid && oldSupply != "" {
		evidence.Prior = &shield.PriorSupply{Snapshot: prev, Slot: oldSlot, AsOf: oldTime.Time, Amount: oldSupply}
	}
	if ctx.Err() != nil {
		return false, ctx.Err()
	}
	return true, persistScreen(ctx, tx, c, evidence, prev, lane)
}
func (s Store) Screen(ctx context.Context, reader SecurityReader, interval time.Duration, queueWorkers int) {
	var workers sync.WaitGroup
	workers.Go(func() { s.screenLoop(ctx, reader, max(10*time.Second, interval), momentumScan) })
	for _, lane := range []scanLane{freshScan, backlogScan}[:queueWorkers] {
		workers.Go(func() { s.screenLoop(ctx, reader, interval, lane) })
	}
	s.screenLoop(ctx, reader, interval, rotationScan)
	workers.Wait()
}
func (s Store) screenLoop(ctx context.Context, reader SecurityReader, interval time.Duration, lane scanLane) {
	for ctx.Err() == nil {
		worked, err := s.screenNext(ctx, reader, lane)
		delay := interval
		if err != nil && ctx.Err() == nil {
			slog.Warn("security worker retrying", "lane", lane, "error", err)
			delay = 15 * time.Second
		}
		if !worked {
			delay = 15 * time.Second
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(delay):
		}
	}
}
func (s Store) saveScreen(ctx context.Context, c shield.Candidate, e shield.Evidence, prev int64) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	return persistScreen(ctx, tx, c, e, prev, rotationScan)
}
func persistScreen(ctx context.Context, tx *sql.Tx, c shield.Candidate, e shield.Evidence, prev int64, lane scanLane) error {
	report := shield.Evaluate(c, e)
	evidence, err := json.Marshal(e)
	if err != nil {
		return err
	}
	raw, err := json.Marshal(report)
	if err != nil {
		return err
	}
	// Keep published snapshot watermarks in commit order across API replicas.
	if _, err = tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock(64721,2)"); err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO token_security_snapshots(discovery,previous_id,mint,rule_version,observed_at,evidence,report,sample_eligible,momentum_scan,queue_scan,momentum_offset,preflight_reason)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,CASE WHEN $9 OR $10 THEN (`+supplementalOffset+`+1)%8 END,$11) ON CONFLICT(discovery,rule_version,previous_id) DO NOTHING`, c.Sequence, prev, report.Mint, shield.Version, e.DecisionAt, evidence, raw, paper.SampleProbe(report, e), lane == momentumScan, lane == freshScan || lane == backlogScan, e.Issues["preflight"])
	if err != nil {
		return err
	}
	return tx.Commit()
}

type SecurityPage struct {
	DiscoveryThrough int64 `json:"discoveryThrough,string"`
	Counts           struct {
		Scanning   int `json:"scanning"`
		Candidates int `json:"candidates"`
		Rejected   int `json:"rejected"`
	} `json:"counts"`
	Pending []shield.Candidate `json:"pending,omitempty"`
	Recent  []shield.Report    `json:"recent,omitempty"`
	Through int64              `json:"through,string"`
	Next    int64              `json:"next,string"`
	More    bool               `json:"more"`
	Tokens  []shield.Report    `json:"tokens"`
}

func (s Store) Tokens(ctx context.Context, after int64, through, discoveryThrough *int64, limit int, verdict string) (SecurityPage, error) {
	p := SecurityPage{Tokens: []shield.Report{}, Next: after}
	if err := s.DB.QueryRowContext(ctx, `SELECT (SELECT coalesce(max(id),0) FROM token_security_snapshots),(SELECT coalesce(max(sequence),0) FROM market_events WHERE source='discovery' AND kind='pool.discovered')`).Scan(&p.Through, &p.DiscoveryThrough); err != nil {
		return p, err
	}
	if through != nil {
		if *through < 0 || *through > p.Through {
			return p, ErrCursor
		}
		p.Through = *through
	}
	if discoveryThrough != nil {
		if *discoveryThrough < 0 || *discoveryThrough > p.DiscoveryThrough {
			return p, ErrCursor
		}
		p.DiscoveryThrough = *discoveryThrough
	}
	const latest = `WITH latest AS (SELECT DISTINCT ON(discovery) discovery,id,report FROM token_security_snapshots
 WHERE id<=$1 AND discovery<=$2 ORDER BY discovery,id DESC) `
	err := s.DB.QueryRowContext(ctx, latest+`SELECT
 (SELECT count(*) FROM market_events WHERE source='discovery' AND kind='pool.discovered' AND sequence<=$2)-count(*),
 count(*) FILTER (WHERE report->>'verdict'='PASS'),count(*) FILTER (WHERE report->>'verdict'='BLOCK') FROM latest`, p.Through, p.DiscoveryThrough).Scan(&p.Counts.Scanning, &p.Counts.Candidates, &p.Counts.Rejected)
	if err != nil {
		return p, err
	}
	var recent []byte
	err = s.DB.QueryRowContext(ctx, latest+`SELECT coalesce(jsonb_agg(report || jsonb_build_object('snapshot',id::text) ORDER BY id DESC),'[]') FROM (SELECT id,report FROM latest ORDER BY id DESC LIMIT 4) r`, p.Through, p.DiscoveryThrough).Scan(&recent)
	if err != nil {
		return p, err
	}
	if err = json.Unmarshal(recent, &p.Recent); err != nil {
		return p, err
	}
	if verdict == "PENDING" {
		rows, err := s.DB.QueryContext(ctx, latest+`SELECT sequence,observed_at,payload FROM market_events e
   WHERE source='discovery' AND kind='pool.discovered' AND sequence>$3 AND sequence<=$2 AND NOT EXISTS(SELECT 1 FROM latest WHERE discovery=e.sequence)
   ORDER BY sequence LIMIT $4`, p.Through, p.DiscoveryThrough, after, limit+1)
		if err != nil {
			return p, err
		}
		defer rows.Close()
		for rows.Next() {
			if len(p.Pending) == limit {
				p.More = true
				break
			}
			var c shield.Candidate
			var raw []byte
			if err = rows.Scan(&c.Sequence, &c.ObservedAt, &raw); err != nil {
				return p, err
			}
			decodeDiscovery(&c, raw)
			p.Pending = append(p.Pending, c)
			p.Next = c.Sequence
		}
		return p, rows.Err()
	}
	rows, err := s.DB.QueryContext(ctx, latest+`SELECT id,report FROM latest WHERE discovery>$3 AND ($4='' OR report->>'verdict'=$4) ORDER BY discovery LIMIT $5`, p.Through, p.DiscoveryThrough, after, verdict, limit+1)
	if err != nil {
		return p, err
	}
	defer rows.Close()
	for rows.Next() {
		if len(p.Tokens) == limit {
			p.More = true
			break
		}
		var id int64
		var raw []byte
		var r shield.Report
		if err := rows.Scan(&id, &raw); err != nil {
			return p, err
		}
		if err := json.Unmarshal(raw, &r); err != nil {
			return p, err
		}
		r.Snapshot = id
		p.Tokens = append(p.Tokens, r)
		p.Next = r.Sequence
	}
	return p, rows.Err()
}

type SecurityDetail struct {
	Replay    string           `json:"replay"`
	Report    shield.Report    `json:"report"`
	Discovery shield.Candidate `json:"discovery"`
	Evidence  shield.Evidence  `json:"evidence"`
}

func (s Store) Token(ctx context.Context, mint string, id int64) (SecurityDetail, error) {
	return readToken(ctx, s.DB, mint, id)
}

func readToken(ctx context.Context, db interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, mint string, id int64) (SecurityDetail, error) {
	var d SecurityDetail
	var rawPair, rawEvidence, rawReport []byte
	err := db.QueryRowContext(ctx, `SELECT p.id,e.sequence,e.observed_at,e.payload,p.evidence,p.report FROM token_security_snapshots p
 JOIN market_events e ON e.sequence=p.discovery WHERE p.mint=$1 AND ($2::bigint=0 OR p.id=$2) ORDER BY p.id DESC LIMIT 1`,
		mint, id).Scan(&id, &d.Discovery.Sequence, &d.Discovery.ObservedAt, &rawPair, &rawEvidence, &rawReport)
	if err != nil {
		return d, err
	}
	decodeDiscovery(&d.Discovery, rawPair)
	if err = json.Unmarshal(rawEvidence, &d.Evidence); err != nil {
		return d, err
	}
	if err = json.Unmarshal(rawReport, &d.Report); err != nil {
		return d, err
	}
	d.Replay = "ARCHIVED_RULE"
	if shield.SupportsVersion(d.Report.RuleVersion) {
		d.Replay = "MISMATCH"
		if shield.VerifyReport(d.Report, d.Discovery, d.Evidence) {
			d.Replay = "VERIFIED"
		}
	}
	d.Report.Snapshot = id
	return d, nil
}

// KnownHolderAccounts uses the latest enumerated inventory as an address index.
// The mint and at most 99 candidate accounts fit in one atomic RPC bank read.
func (s Store) KnownHolderAccounts(ctx context.Context, mint string) (int64, []string, error) {
	rows, err := s.DB.QueryContext(ctx, `WITH seed AS (
 SELECT id,evidence#>'{holders,rows}' AS holders FROM token_security_snapshots
 WHERE mint=$1 AND rule_version IN ($2,$3,$4,$5,$6,$7,$8) AND evidence#>>'{holders,mode}'='complete'
 AND evidence#>>'{holders,seedSnapshot}' IS NULL ORDER BY id DESC LIMIT 1
)
SELECT id,h->>'Address' FROM seed CROSS JOIN LATERAL jsonb_array_elements(holders) h
ORDER BY (h->>'Amount')::numeric DESC,h->>'Address' LIMIT 99`, mint, shield.Version, shield.LegacyVersion, shield.WhirlpoolVersion, shield.PositionLockVersion, shield.FeeOffsetVersion, shield.CapBandVersion, shield.FundedDepthVersion)
	if err != nil {
		return 0, nil, err
	}
	defer rows.Close()
	var seed int64
	var keys []string
	for rows.Next() {
		var key string
		if err := rows.Scan(&seed, &key); err != nil {
			return 0, nil, err
		}
		keys = append(keys, key)
	}
	return seed, keys, rows.Err()
}
