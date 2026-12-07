-- psql -v after_screen=N -v through_screen=M -f sql/compare_discovery.sql
-- One observation per pool, frozen at (N, M]. Membership is as of its screen.
\if :{?rule_version}
\else
\set rule_version 'ar-shield/1'
\endif
WITH latest AS (
    SELECT DISTINCT ON (discovery) discovery, id, observed_at, report, evidence
    FROM token_security_snapshots
    WHERE rule_version = :'rule_version' AND id > :'after_screen'::bigint AND id <= :'through_screen'::bigint
    ORDER BY discovery, id DESC
), observations AS (
    SELECT s.id, c.cohort, s.report->>'verdict' AS verdict,
           (s.report#>>'{features,maxImpactBps}')::numeric AS shield_bps,
           s.report->'gates' @> '[{"code":"PRICE_IMPACT"}]' AS impact_block,
           s.evidence#>'{jupiterResponses,0}' AS buy, s.evidence#>'{jupiterResponses,1}' AS sell
    FROM latest s
    CROSS JOIN LATERAL (
        SELECT CASE WHEN bool_or(cohort='latest_profiles') AND bool_or(cohort='mature_liquid') THEN 'both'
                    WHEN bool_or(cohort='latest_profiles') THEN 'latest_profiles'
                    WHEN bool_or(cohort='mature_liquid') THEN 'mature_liquid'
                    WHEN bool_or(cohort='jupiter_trending_5m') AND bool_or(cohort IN ('organic_flow','paper_pumpswap')) THEN 'trending_and_other'
                    WHEN bool_or(cohort='jupiter_trending_5m') THEN 'trending_only'
                    WHEN bool_or(cohort='paper_pumpswap') AND bool_or(cohort='organic_flow') THEN 'paper_pumpswap_and_organic'
                    WHEN bool_or(cohort='paper_pumpswap') THEN 'paper_pumpswap_only'
                    WHEN bool_or(cohort='organic_flow') THEN 'organic_flow_only'
                    ELSE 'unassigned' END AS cohort
        FROM discovery_cohorts WHERE discovery=s.discovery AND first_seen_at<=s.observed_at
    ) c
), measured AS (
    SELECT *, CASE WHEN buy->>'direction'='quote.buy' AND sell->>'direction'='quote.reverse'
                   AND buy->>'amount'='1000000' AND buy->>'issue' IS NULL AND sell->>'issue' IS NULL
                   AND sell->>'parentRequestId'=buy#>>'{response,requestId}'
                   AND sell->>'amount'=buy#>>'{response,otherAmountThreshold}'
                   AND jsonb_typeof(buy#>'{response,priceImpact}')='number'
                   AND jsonb_typeof(sell#>'{response,priceImpact}')='number'
              THEN 100*greatest(abs((buy#>>'{response,priceImpact}')::numeric),
                                abs((sell#>>'{response,priceImpact}')::numeric)) END AS raw_bps
    FROM observations
)
SELECT g.cohort, count(m.id) AS pools,
       count(*) FILTER (WHERE buy ? 'response' AND sell ? 'response') AS two_bodies,
       count(raw_bps) AS raw_pairs, count(shield_bps) AS evaluated_impact,
       round(percentile_cont(0.5) WITHIN GROUP (ORDER BY raw_bps)::numeric,2) AS median_raw_bps,
       round(percentile_cont(0.5) WITHIN GROUP (ORDER BY shield_bps)::numeric,2) AS median_shield_bps,
       count(*) FILTER (WHERE shield_bps<=50) AS within_50,
       count(*) FILTER (WHERE impact_block) AS price_impact_blocks,
       count(*) FILTER (WHERE shield_bps IS NOT NULL AND (raw_bps IS NULL OR abs(shield_bps-raw_bps)>0.0000001)) AS unverified_impact,
       count(*) FILTER (WHERE verdict='PASS') AS full_pass
FROM (VALUES ('latest_profiles'),('mature_liquid'),('both'),('paper_pumpswap_only'),('paper_pumpswap_and_organic'),('organic_flow_only'),('trending_only'),('trending_and_other'),('unassigned')) AS g(cohort)
LEFT JOIN measured m USING (cohort)
GROUP BY g.cohort ORDER BY g.cohort;
