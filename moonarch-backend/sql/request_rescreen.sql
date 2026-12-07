-- Queue each discovery from a frozen interval for one fresh observation.
-- Pin after_screen once per run and reuse it on retry.
\set ON_ERROR_STOP on
BEGIN;
SELECT pg_advisory_xact_lock(64721,2);
\if :{?after_screen}
\else
SELECT max(id) AS after_screen FROM token_security_snapshots \gset
\endif
WITH requests AS (
 INSERT INTO research_rescreen_requests(discovery,after_screen)
 SELECT DISTINCT discovery,:'after_screen'::bigint FROM token_security_snapshots
 WHERE id BETWEEN :'baseline_from'::bigint AND :'baseline_through'::bigint
 ON CONFLICT(discovery) DO UPDATE SET after_screen=greatest(research_rescreen_requests.after_screen,excluded.after_screen)
 RETURNING after_screen
)
SELECT count(*) AS requested, min(after_screen) AS first_watermark, max(after_screen) AS last_watermark FROM requests;
COMMIT;
