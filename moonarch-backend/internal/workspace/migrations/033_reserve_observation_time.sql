-- +goose Up
-- JSON evidence timestamps round to PostgreSQL microseconds together. The binary
-- pgx snapshot timestamp can truncate a fraction that rounds up in the JSON.
-- Evaluate freshness on the evidence clock, retaining both as-of cutoffs.
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION reserve_warning(entry_id bigint, as_of timestamptz) RETURNS timestamptz
LANGUAGE sql STABLE AS $$
 SELECT greatest(n.observed_at, captured.decision_at) FROM token_security_snapshots e JOIN token_security_snapshots n
 ON n.discovery=e.discovery AND n.mint=e.mint AND n.id>e.id
 CROSS JOIN LATERAL (SELECT (n.evidence->>'pairAt')::timestamptz AS pair_at,
                            (n.evidence->>'decisionAt')::timestamptz AS decision_at) AS captured
 WHERE e.id=entry_id AND n.observed_at<=as_of AND captured.decision_at<=as_of
 AND n.evidence#>>'{pair,pairAddress}'=e.report->>'pool'
 AND n.evidence#>>'{pair,baseToken,address}'=e.evidence#>>'{pair,baseToken,address}'
 AND n.evidence#>>'{pair,quoteToken,address}'=e.evidence#>>'{pair,quoteToken,address}'
 AND coalesce(n.evidence#>>'{issues,dex}','')=''
 AND captured.pair_at > (e.evidence->>'pairAt')::timestamptz
 AND captured.pair_at BETWEEN captured.decision_at-interval '90 seconds' AND captured.decision_at
 AND (e.evidence#>>'{pair,liquidity,Base}')::numeric>0 AND (e.evidence#>>'{pair,liquidity,Quote}')::numeric>0
 AND (n.evidence#>>'{pair,liquidity,Base}')::numeric BETWEEN 0 AND 0.85*(e.evidence#>>'{pair,liquidity,Base}')::numeric
 AND (n.evidence#>>'{pair,liquidity,Quote}')::numeric BETWEEN 0 AND 0.85*(e.evidence#>>'{pair,liquidity,Quote}')::numeric
 ORDER BY n.id LIMIT 1
$$;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION reserve_warning(entry_id bigint, as_of timestamptz) RETURNS timestamptz
LANGUAGE sql STABLE AS $$
 SELECT n.observed_at FROM token_security_snapshots e JOIN token_security_snapshots n
 ON n.discovery=e.discovery AND n.mint=e.mint AND n.id>e.id
 WHERE e.id=entry_id AND n.observed_at<=as_of
 AND n.evidence#>>'{pair,pairAddress}'=e.report->>'pool'
 AND n.evidence#>>'{pair,baseToken,address}'=e.evidence#>>'{pair,baseToken,address}'
 AND n.evidence#>>'{pair,quoteToken,address}'=e.evidence#>>'{pair,quoteToken,address}'
 AND coalesce(n.evidence#>>'{issues,dex}','')=''
 AND (n.evidence->>'pairAt')::timestamptz > (e.evidence->>'pairAt')::timestamptz
 AND (n.evidence->>'pairAt')::timestamptz BETWEEN n.observed_at-interval '90 seconds' AND n.observed_at
 AND (e.evidence#>>'{pair,liquidity,Base}')::numeric>0 AND (e.evidence#>>'{pair,liquidity,Quote}')::numeric>0
 AND (n.evidence#>>'{pair,liquidity,Base}')::numeric BETWEEN 0 AND 0.85*(e.evidence#>>'{pair,liquidity,Base}')::numeric
 AND (n.evidence#>>'{pair,liquidity,Quote}')::numeric BETWEEN 0 AND 0.85*(e.evidence#>>'{pair,liquidity,Quote}')::numeric
 ORDER BY n.id LIMIT 1
$$;
-- +goose StatementEnd
