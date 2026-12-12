package workspace

// Allow the standalone experiment to request scans even when all V2 books
// are paused. Stop expanding the queue while Blitz has no entry capacity.
const blitzScanReady = `SELECT 1 FROM paper_engine pe JOIN paper_agent_v2 a USING(session_id)
 JOIN paper_capacity cap USING(session_id)
 WHERE pe.mode='PAPER_BLITZ_24H' AND pe.state='RUNNING' AND pe.fault=''
 AND a.started_at+interval '24 hours'>now() AND cap.slots=0 AND cap.next_entry>0 AND cap.equity IS NOT NULL
 AND (SELECT count(*) FROM paper_positions p WHERE p.session_id=pe.session_id
 AND p.opened_at>now()-interval '10 minutes')<5`

// The extra scanner only consumes recent market observations. Provider ranks
// are admission signals. The capture that follows still runs all AR-Shield checks.
const momentumPool = `WITH blitz AS MATERIALIZED (` + blitzScanReady + `), recent_pairs AS MATERIALIZED (
 SELECT s.discovery,s.evidence->'pair' pair FROM token_security_snapshots s
 WHERE s.observed_at BETWEEN now()-interval '5 minutes' AND now()
 AND (s.evidence->>'pairAt')::timestamptz BETWEEN now()-interval '5 minutes' AND s.observed_at+interval '1 microsecond'
 AND coalesce(s.evidence#>>'{issues,dex}','')=''
 AND s.evidence#>>'{pair,baseToken,address}'=s.mint AND s.evidence#>>'{pair,pairAddress}'=s.report->>'pool'
 AND NOT EXISTS(SELECT 1 FROM token_security_snapshots n WHERE n.discovery=s.discovery AND n.id>s.id)
 UNION ALL
 SELECT e.sequence,e.payload FROM market_events e WHERE e.source='discovery' AND e.kind='pool.discovered'
 AND e.observed_at BETWEEN now()-interval '5 minutes' AND now()
 AND NOT EXISTS(SELECT 1 FROM token_security_snapshots s WHERE s.discovery=e.sequence)
), movers AS (
 SELECT discovery FROM recent_pairs p CROSS JOIN LATERAL (SELECT
 coalesce(pair#>'{txns,m5,Buys}',pair#>'{txns,m5,buys}') buys,
 coalesce(pair#>'{txns,m5,Sells}',pair#>'{txns,m5,sells}') sells) f
 WHERE pair->>'chainId'='solana' AND jsonb_typeof(buys)='number' AND jsonb_typeof(sells)='number'
 AND buys>'0'::jsonb AND sells>='0'::jsonb AND jsonb_typeof(pair->'marketCap')='number'
 AND ((jsonb_typeof(pair#>'{priceChange,m5}')='number' AND pair#>'{priceChange,m5}'>'0'::jsonb
       AND (buys>sells OR EXISTS(SELECT 1 FROM blitz)))
      OR (EXISTS(SELECT 1 FROM blitz) AND buys>='2'::jsonb AND buys>sells))
 AND pair->'marketCap' BETWEEN '100000'::jsonb AND '50000000'::jsonb
 UNION
 SELECT c.discovery FROM discovery_cohorts c WHERE c.cohort IN ('jupiter_trending_5m','jupiter_trending_24h')
 AND c.last_flow_observation BETWEEN now()-interval '5 minutes' AND now()
 AND NOT EXISTS(SELECT 1 FROM token_security_snapshots s WHERE s.discovery=c.discovery AND s.observed_at>=c.last_flow_observation)
), last_paper AS (
 SELECT p.mint FROM paper_positions p JOIN paper_engine e USING(session_id)
 WHERE e.mode='PAPER' ORDER BY p.opened_at DESC,p.id DESC LIMIT 1
)
SELECT e.sequence,e.observed_at,e.payload,coalesce(p.id,0),p.observed_at,
 coalesce((p.evidence#>>'{chain,slot}')::bigint,0),
 coalesce(p.evidence#>>array['chain','values',e.payload#>>'{baseToken,address}','data','parsed','info','supply'],'')
FROM movers m JOIN market_events e ON e.sequence=m.discovery
LEFT JOIN LATERAL (SELECT s.id,s.observed_at,s.evidence FROM token_security_snapshots s
 WHERE s.discovery=m.discovery ORDER BY s.id DESC LIMIT 1) p ON true
LEFT JOIN LATERAL (SELECT s.observed_at FROM token_security_snapshots s WHERE s.mint=e.payload#>>'{baseToken,address}'
 ORDER BY s.id DESC LIMIT 1) checked ON true
WHERE e.payload->>'dexId' IN ('pumpswap','orca') AND e.payload#>>'{baseToken,address}' IS NOT NULL
 AND (checked.observed_at IS NULL OR checked.observed_at<now()-interval '60 seconds')
 AND NOT EXISTS(` + recentScreenRateLimit + `)
 AND (EXISTS(SELECT 1 FROM blitz) OR EXISTS(SELECT 1 FROM paper_engine pe JOIN paper_capacity cap USING(session_id)
             WHERE ((pe.mode='PAPER' AND pe.strategy=$1) OR pe.mode IN ` + agentModes + `)
             AND pe.state='RUNNING' AND pe.fault=''
             AND cap.slots=0 AND cap.next_entry>0 AND cap.equity IS NOT NULL)
      OR EXISTS(SELECT 1 FROM wallet_trade_plans w WHERE w.enabled AND w.strategy=$1
         AND NOT EXISTS(SELECT 1 FROM phantom_swaps b WHERE b.wallet=w.wallet AND
            (b.state IN ('OFFERED','SIGNED','UNCONFIRMED','MISMATCH') OR (b.side='BUY' AND b.state='FILLED'
             AND NOT EXISTS(SELECT 1 FROM phantom_swaps x WHERE x.parent=b.id AND x.state='FILLED'))))))
ORDER BY (e.payload#>>'{baseToken,address}' IS DISTINCT FROM (SELECT mint FROM last_paper)) DESC,
 checked.observed_at ASC NULLS FIRST,e.sequence DESC LIMIT 1 FOR NO KEY UPDATE OF e SKIP LOCKED`

// Discount committed supplemental snapshots from the original ID-based rotation.
const supplementalOffset = `coalesce((SELECT momentum_offset FROM token_security_snapshots
 WHERE momentum_scan OR queue_scan ORDER BY id DESC LIMIT 1),0)`
const rotationTurn = `SELECT (coalesce((SELECT max(id) FROM token_security_snapshots),0)-` + supplementalOffset + `)%8 AS slot`
