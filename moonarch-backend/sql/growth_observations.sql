-- psql -XAt -v ON_ERROR_STOP=1 [-v entry_through=N -v tick_through=M -v as_of=ISO_TIME] [-v detail=on]
-- The first NDJSON record summarizes coverage. With detail=on each remaining
-- record contains a sized quote pair and its elapsed 15-second observations.
BEGIN ISOLATION LEVEL REPEATABLE READ READ ONLY;
\if :{?entry_through}
\else
SELECT coalesce(max(id),0) AS entry_through FROM research_growth_entries \gset
\endif
\if :{?tick_through}
\else
SELECT coalesce(max(id),0) AS tick_through FROM research_growth_ticks \gset
\endif
\if :{?as_of}
\else
SELECT now() AS as_of \gset
\endif
\if :{?detail}
\else
\set detail off
\endif
WITH e AS MATERIALIZED (
 SELECT * FROM research_growth_entries
 WHERE id<=:'entry_through'::bigint AND observed_at<=:'as_of'::timestamptz
), paths AS (
 SELECT e.id,
   count(*) FILTER (WHERE w.closed) AS elapsed,
   count(*) FILTER (WHERE q.id IS NULL AND w.closed) AS missing,
   count(*) FILTER (WHERE q.id IS NOT NULL AND q.issue<>'') AS issues,
   count(*) FILTER (WHERE q.id IS NOT NULL AND q.issue='' AND q.quantity=e.quantity) AS valid,
   CASE WHEN :'detail'::boolean THEN jsonb_agg(jsonb_build_object(
     'tick',w.k,'at',q.observed_at,'quantity',q.quantity::text,'quote',q.quote,
     'issue',coalesce(q.issue,'MISSING')) ORDER BY w.k)
     FILTER (WHERE w.closed OR q.id IS NOT NULL) END AS path
 FROM e CROSS JOIN LATERAL (
   SELECT k,e.observed_at+make_interval(secs=>15*(k+1))<=:'as_of'::timestamptz AS closed
   FROM generate_series(1,360) k
   WHERE e.issue='' AND e.observed_at+make_interval(secs=>15*k)<=:'as_of'::timestamptz
 ) w LEFT JOIN research_growth_ticks q ON q.entry_id=e.id AND q.tick=w.k
       AND q.id<=:'tick_through'::bigint AND q.observed_at<=:'as_of'::timestamptz
 GROUP BY e.id
), records AS (
 SELECT 0::bigint AS ord,jsonb_build_object('schema','growth-quotes/1','asOf',:'as_of'::timestamptz,
  'entryThrough',:'entry_through'::bigint,'tickThrough',:'tick_through'::bigint,'tickSeconds',15,'horizonSeconds',5400,
  'entryAttempts',count(*),'watchAttempts',count(*) FILTER (WHERE source='WATCH'),
  'shieldPass',count(*) FILTER (WHERE shield_verdict='PASS'),
  'matchedSizedPairs',count(*) FILTER (WHERE issue=''),'validSizedEntryPairs',count(*) FILTER (WHERE entry_valid),
  'passWithValidSizedPair',count(*) FILTER (WHERE shield_verdict='PASS' AND entry_valid),
  'elapsedWindows',coalesce(sum(elapsed),0),'validTicks',coalesce(sum(valid),0),
  'missingTicks',coalesce(sum(missing),0),'tickIssues',coalesce(sum(issues),0),
  'fullPaths',count(*) FILTER (WHERE valid=360),
  'passValidFullPaths',count(*) FILTER (WHERE valid=360 AND entry_valid AND shield_verdict='PASS')) AS record
 FROM e LEFT JOIN paths USING(id)
 UNION ALL
 SELECT e.id,jsonb_build_object('id',e.id::text,'screen',e.screen_id::text,'source',e.source,'shield',e.shield_verdict,
  'selectedAt',e.selected_at,'at',e.observed_at,'mint',e.mint,'notional',e.notional::text,'settled',e.settled::text,
  'freeCash',e.free_cash::text,'quantity',e.quantity::text,'buy',e.buy_quote,'reverse',e.reverse_quote,
  'entryValid',e.entry_valid,'issue',e.issue,'path',coalesce(p.path,'[]'::jsonb))
 FROM e LEFT JOIN paths p USING(id) WHERE :'detail'::boolean
)
SELECT record FROM records ORDER BY ord;
COMMIT;
