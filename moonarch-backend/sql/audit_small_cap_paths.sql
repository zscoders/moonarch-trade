-- Frozen descriptive paths of DEX market-cap observations. No trade or fill is implied.
-- psql -v through_screen=6494 [-v show_pools=true] -f sql/audit_small_cap_paths.sql
\if :{?show_pools}
\else
\set show_pools false
\endif
WITH archived AS MATERIALIZED (
    SELECT id, discovery, mint, observed_at, report->>'symbol' AS symbol,
           report->>'pool' AS pool, report->>'verdict' AS verdict,
           (report#>>'{features,maxImpactBps}')::numeric AS impact_bps,
           (report#>>'{features,organicBuyPct1h}')::numeric AS organic_pct,
           evidence->'pair' AS pair, (evidence->>'pairAt')::timestamptz AS pair_at,
           evidence#>>'{issues,dex}' AS dex_issue
    FROM token_security_snapshots WHERE id <= :'through_screen'::bigint
), marks AS MATERIALIZED (
    SELECT id, discovery, mint, symbol, observed_at, pair_at, verdict, impact_bps, organic_pct,
           (pair->>'marketCap')::numeric AS cap, (pair#>>'{liquidity,USD}')::numeric AS liquidity,
           (pair#>>'{priceChange,m5}')::numeric AS change_m5,
           (pair#>>'{txns,m5,Buys}')::numeric AS buys_m5,
           (pair#>>'{txns,m5,Sells}')::numeric AS sells_m5
    FROM archived
    WHERE dex_issue IS NULL AND pair->>'chainId' = 'solana' AND pair->>'pairAddress' = pool
      AND pair#>>'{baseToken,address}' = mint AND (pair->>'marketCap')::numeric > 0
      AND pair_at BETWEEN observed_at - interval '90 seconds' AND observed_at
), band AS (
    SELECT * FROM marks WHERE cap >= 100000 AND cap < 200000
), observations AS (
    SELECT 'first_in_band' AS arm, b.* FROM band b
    UNION ALL
    SELECT 'first_momentum' AS arm, b.* FROM band b
    WHERE change_m5 > 0 AND buys_m5 > sells_m5 AND sells_m5 >= 0
), anchors AS (
    SELECT DISTINCT ON (arm, discovery) * FROM observations ORDER BY arm, discovery, observed_at, id
), paths AS (
    SELECT a.*, h.minutes, a.observed_at + h.minutes * interval '1 minute' <= cutoff.at AS elapsed,
           f.samples, f.peak, f.first_3x_at, f.first_300k_at
    FROM anchors a CROSS JOIN (VALUES (3), (90)) AS h(minutes)
    CROSS JOIN (SELECT max(observed_at) AS at FROM archived) cutoff
    CROSS JOIN LATERAL (
        SELECT count(DISTINCT m.pair_at) AS samples, max(m.cap) AS peak,
               min(m.observed_at) FILTER (WHERE m.cap >= 3 * a.cap) AS first_3x_at,
               min(m.observed_at) FILTER (WHERE m.cap >= 300000) AS first_300k_at
        FROM marks m
        WHERE m.discovery = a.discovery AND m.mint = a.mint AND m.id > a.id
          AND m.pair_at > a.observed_at AND m.observed_at > a.observed_at
          AND m.observed_at <= a.observed_at + h.minutes * interval '1 minute'
    ) f
)
\if :show_pools
SELECT arm, minutes, discovery, mint, symbol, id AS first_screen, observed_at, cap AS first_cap,
       liquidity AS entry_liquidity, round(impact_bps, 2) AS impact_bps,
       round(organic_pct, 2) AS organic_buy_pct, verdict, elapsed, samples, peak,
       round(peak / cap, 2) AS peak_multiple, first_3x_at, first_300k_at
FROM paths ORDER BY arm, minutes, id;
\else
SELECT arm, minutes, count(*) AS pools,
       count(*) FILTER (WHERE NOT elapsed) AS right_censored,
       count(*) FILTER (WHERE elapsed AND samples > 0) AS with_later_mark,
       count(*) FILTER (WHERE elapsed AND samples = 0) AS without_later_mark,
       count(*) FILTER (WHERE elapsed AND peak >= 2 * cap) AS observed_2x,
       count(*) FILTER (WHERE elapsed AND first_3x_at IS NOT NULL) AS observed_3x,
       count(*) FILTER (WHERE elapsed AND peak >= 5 * cap) AS observed_5x,
       count(*) FILTER (WHERE elapsed AND peak >= 10 * cap) AS observed_10x,
       count(*) FILTER (WHERE elapsed AND first_300k_at IS NOT NULL) AS observed_300k,
       round(max(peak / cap) FILTER (WHERE elapsed), 2) AS largest_observed_multiple,
       count(*) FILTER (WHERE verdict = 'PASS') AS shield_pass
FROM paths GROUP BY arm, minutes ORDER BY arm, minutes;
\endif
