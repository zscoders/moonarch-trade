-- Audit the first replacement per discovery at fixed screen and quote watermarks.
-- Run after 195s from the newest selected screen. research-export additionally
-- validates each Minimum and the entry quantity in the strategy projection.
WITH targets AS (
 SELECT DISTINCT ON(s.discovery) s.discovery,
 (SELECT string_agg(c.cohort,'+' ORDER BY c.cohort) FROM discovery_cohorts c
  WHERE c.discovery=s.discovery AND c.first_seen_at<=s.observed_at) AS cohort
 FROM token_security_snapshots s WHERE id BETWEEN :'baseline_from'::bigint AND :'baseline_through'::bigint
 ORDER BY s.discovery,s.id
), picked AS (
 SELECT t.*,p.id,p.observed_at,p.evidence#>>'{quotes,0,order,OtherAmountThreshold}' AS quantity
 FROM targets t LEFT JOIN LATERAL (
 SELECT id,observed_at,evidence FROM token_security_snapshots WHERE discovery=t.discovery
 AND id>:'after_screen'::bigint AND id<=:'screen_through'::bigint ORDER BY id LIMIT 1) p ON true
), paths AS (
 SELECT p.cohort,p.discovery,p.id,p.observed_at,count(q.id) AS stored,
 count(q.id) FILTER(WHERE q.issue<>'') AS issues,
 count(q.id) FILTER(WHERE q.issue='' AND q.quantity::text=p.quantity AND
 q.observed_at>=p.observed_at+k*interval '15 seconds' AND
 q.observed_at<p.observed_at+(k+1)*interval '15 seconds') AS in_window
 FROM picked p CROSS JOIN generate_series(1,12) k
 LEFT JOIN research_exit_quotes q ON q.screen_id=p.id AND q.tick=k AND q.id<=:'quote_through'::bigint
 GROUP BY p.cohort,p.discovery,p.id,p.observed_at,p.quantity
)
SELECT cohort,count(*) AS pools,count(id) AS screened,
 count(*) FILTER(WHERE observed_at+interval '195 seconds'<=now()) AS closed,
 sum(stored) AS archived,sum(12-stored) FILTER(WHERE id IS NOT NULL) AS absent,
 sum(issues) AS issues,sum(in_window) AS in_window,count(*) FILTER(WHERE in_window=12) AS full_paths
FROM paths GROUP BY cohort ORDER BY cohort;
