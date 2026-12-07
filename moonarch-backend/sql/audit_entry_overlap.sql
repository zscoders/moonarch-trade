-- psql -v through_screen=N -f sql/audit_entry_overlap.sql
-- Frozen occurrence counts across archived rules. Missing metrics stay unknown.
WITH screens AS (
    SELECT discovery, report->>'verdict' AS verdict,
           (report#>>'{features,organicBuyPct1h}')::numeric AS organic_pct,
           (report#>>'{features,maxImpactBps}')::numeric AS impact_bps
    FROM token_security_snapshots WHERE id <= :'through_screen'::bigint
)
SELECT count(*) AS screens, count(DISTINCT discovery) AS pools,
       count(*) FILTER (WHERE organic_pct >= 60) AS organic_ok,
       count(DISTINCT discovery) FILTER (WHERE organic_pct >= 60) AS organic_pools,
       count(*) FILTER (WHERE impact_bps <= 50) AS impact_ok,
       count(*) FILTER (WHERE organic_pct >= 60 AND impact_bps <= 50) AS both_ok,
       round(min(impact_bps) FILTER (WHERE organic_pct >= 60), 2) AS lowest_impact_with_organic,
       round(max(organic_pct) FILTER (WHERE impact_bps <= 50), 2) AS highest_organic_with_impact,
       count(*) FILTER (WHERE verdict = 'PASS') AS shield_pass
FROM screens;
