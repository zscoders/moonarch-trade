package workspace

type scanLane int

// Supplemental lanes each have one transaction-scoped claim across API replicas.
const (
	rotationScan scanLane = 0
	momentumScan scanLane = 37
	freshScan    scanLane = 38
	backlogScan  scanLane = 39
)

// Jupiter flow/quote throttling has its own shared, provider-timed backoff.
// Continue to pause supplemental scans on RPC or DEX throttling.
const recentScreenRateLimit = `SELECT 1 FROM jupiter_budget WHERE retry_at>now()
 UNION ALL SELECT 1 FROM token_security_snapshots
 WHERE observed_at >= now()-interval '1 minute'
 AND ((evidence->'issues') - 'flow' - 'quotes') @? '$.* ? (@ == "RATE_LIMITED")'`

// Both orders are backed by discovery indexes. Skip a claimed pool while its
// worker is collecting evidence. Already screened pools belong to the rotation.
const firstScreenPool = `SELECT e.sequence,e.observed_at,e.payload,0,NULL::timestamptz,0,'' FROM market_events e
 WHERE e.source='discovery' AND e.kind='pool.discovered'
 AND NOT EXISTS(SELECT 1 FROM token_security_snapshots s WHERE s.discovery=e.sequence)
 AND NOT EXISTS(SELECT 1 FROM pg_locks l WHERE l.locktype='advisory' AND l.granted
   AND l.database=(SELECT oid FROM pg_database WHERE datname=current_database())
   AND l.classid=64723 AND l.objsubid=2 AND l.objid=hashtext(e.payload#>>'{baseToken,address}')::oid) `

const backlogScreenOrder = `ORDER BY e.sequence LIMIT 1 FOR NO KEY UPDATE OF e SKIP LOCKED`

// Every eighth supplemental turn falls through to the oldest unseen pool,
// even when new supported listings arrive continuously.
const supportedBacklogOrder = `AND e.payload->>'dexId' IN ('pumpswap','orca')
 AND (` + supplementalOffset + `) <> 7
 ORDER BY e.sequence DESC LIMIT 1 FOR NO KEY UPDATE OF e SKIP LOCKED`
const freshScreenOrder = `AND e.observed_at BETWEEN now()-interval '5 minutes' AND now()
 AND e.payload->>'dexId' IN ('pumpswap','orca')
 ORDER BY e.observed_at,e.sequence LIMIT 1 FOR NO KEY UPDATE OF e SKIP LOCKED`
