#!/usr/bin/env bash
# Publish the decisions and settled fills in the production simulation ledger.
set -euo pipefail
umask 077
export PATH="$PATH:/usr/local/bin:/usr/bin:/snap/bin"
root="$HOME/moonarch-foundation"
source_script=$(realpath "${BASH_SOURCE[0]}")
cd "$root"
mkdir -p -m 0700 logs
exec 9>logs/.trade-log.lock
flock -w 30 9
work=$(mktemp -d logs/.trade-log.XXXXXXXX)
trap 'rm -rf -- "$work"' EXIT

if [[ ${1:-} == --install && $# == 1 ]]; then
  install -m 0700 "$source_script" "$work/script"
  mv -fT "$work/script" "$root/trade-log.sh"
  if ! LC_ALL=C crontab -l > "$work/crontab" 2>"$work/cron-error"; then
    if ! grep -q '^no crontab for ' "$work/cron-error"; then
      cat "$work/cron-error" >&2
      exit 1
    fi
  fi
  schedule='* * * * * "$HOME/moonarch-foundation/trade-log.sh"'
  if ! grep -Fxq "$schedule" "$work/crontab"; then
    printf '\n%s\n' "$schedule" >> "$work/crontab"
    crontab "$work/crontab"
  fi
elif (( $# )); then
  echo 'Usage: trade-log.sh [--install]' >&2
  exit 1
fi

docker=(docker)
if ! docker info >/dev/null 2>&1; then
  docker=(sudo -n docker)
fi
# Keep the last good file during a database restart or interrupted deployment.
"${docker[@]}" compose exec -T db psql -XqAt -v ON_ERROR_STOP=1 -U moonarch -d moonarch > "$work/records" <<'SQL'
BEGIN ISOLATION LEVEL REPEATABLE READ READ ONLY;
SET LOCAL statement_timeout = '10s';
SET LOCAL TIME ZONE 'Asia/Jakarta';
WITH records AS (
  SELECT s.observed_at AS at, NULL::text AS mode, 'SCREEN' AS event, s.id::text AS id,
         jsonb_build_object('mint',s.mint,'pool',s.report->>'pool','symbol',s.report->>'symbol',
                            'verdict',s.report->>'verdict','sampleEligible',s.sample_eligible,
                            'screeningStage',CASE WHEN s.preflight_reason<>'' THEN 'EARLY_SKIP' ELSE 'FULL_SCREEN' END,
                            'skipReason',nullif(s.preflight_reason,''),'providerIssues',nullif(s.issues,'{}'::jsonb),
                            'impactBps',s.report#>'{features,maxImpactBps}',
                            'riskChecks',ARRAY(SELECT gate->>'code' FROM jsonb_array_elements(s.report->'gates') gate
                                               WHERE gate->>'status'='RISK'),
                            'unknownChecks',ARRAY(SELECT gate->>'code' FROM jsonb_array_elements(s.report->'gates') gate
                                                  WHERE gate->>'status'='UNKNOWN'),
                            'checks',ARRAY(SELECT gate->>'code' FROM jsonb_array_elements(s.report->'gates') gate
                                           WHERE gate->>'status' IN ('RISK','UNKNOWN'))) AS detail
  FROM (SELECT id,observed_at,mint,report,sample_eligible,preflight_reason,evidence->'issues' AS issues FROM token_security_snapshots
        WHERE observed_at >= now()-interval '24 hours' ORDER BY id DESC LIMIT 256) s
  UNION ALL
  SELECT c.created_at, e.mode, 'COMMAND', c.request_id::text,
         jsonb_build_object('action', c.command, 'strategy', nullif(c.strategy,'')) AS detail
  FROM paper_commands c JOIN paper_engine e USING (session_id)
  WHERE c.created_at >= now() - interval '24 hours'
  UNION ALL
  SELECT d.observed_at, e.mode, 'DECISION', d.screen_id::text,
         jsonb_build_object('action', d.action, 'reason', d.reason, 'strategy', d.policy,
                            'symbol', s.report->>'symbol', 'impactBps', s.report#>'{features,maxImpactBps}',
                            'modelProbeUsdc',CASE WHEN coalesce(fixed.prediction,native.prediction) IS NOT NULL THEN 1 END,
                            'modelScores',coalesce(fixed.prediction,native.prediction)
                              - ARRAY['at','mint','symbol','recordedAt','action','reason'])
  FROM paper_decisions d JOIN paper_engine e USING (session_id)
  JOIN token_security_snapshots s ON s.id=d.screen_id
  LEFT JOIN paper_checkpoint_predictions fixed ON fixed.screen_id=d.screen_id AND fixed.run_id=d.checkpoint_run
  LEFT JOIN research_predictions native ON native.screen_id=d.screen_id AND native.run_id=d.research_run
  WHERE d.observed_at >= now() - interval '24 hours'
  UNION ALL
  SELECT l.posted_at, e.mode, 'FILL', l.id::text,
         jsonb_build_object('side', l.side, 'symbol', p.symbol, 'position', p.id,
                            'feeUsdc', l.fee_cost / 1000000.0,
                            'netUsdc', CASE WHEN l.side='SELL' THEN l.realized / 1000000.0 END)
  FROM paper_ledger l JOIN paper_positions p ON p.id=l.position_id JOIN paper_engine e USING(session_id)
  WHERE l.posted_at >= now() - interval '24 hours'
  UNION ALL
  SELECT now(), e.mode, 'ENGINE', e.session_id::text,
         jsonb_build_object('state',e.state,'strategy',e.strategy,'fault',nullif(e.fault,''))
  FROM paper_engine e
)
SELECT jsonb_strip_nulls(jsonb_build_object('at',at,'mode',mode,'event',event,'id',id) || detail)
FROM records ORDER BY at,mode,event,id;
COMMIT;
SQL
test -s "$work/records"
mv -fT "$work/records" "$root/logs/moonarchtrade.logs"
