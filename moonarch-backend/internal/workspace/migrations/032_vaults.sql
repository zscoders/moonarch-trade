-- +goose Up
CREATE TABLE trading_vaults (
  program text NOT NULL, owner_wallet text NOT NULL, google_subject text NOT NULL REFERENCES google_accounts,
  address text NOT NULL UNIQUE, next_check timestamptz NOT NULL DEFAULT now(),
  active boolean NOT NULL DEFAULT false, screen_id bigint, chain_sequence bigint NOT NULL DEFAULT 0,
  peak_net bigint NOT NULL DEFAULT 0, exit_reason text NOT NULL DEFAULT '', status text NOT NULL DEFAULT 'AWAITING_AUTHORIZATION',
  PRIMARY KEY(program,owner_wallet)
);
CREATE INDEX vault_due ON trading_vaults(program,next_check);
CREATE TABLE vault_orders (
  signature text PRIMARY KEY, vault text NOT NULL REFERENCES trading_vaults(address),
  sequence bigint NOT NULL, side text NOT NULL CHECK(side IN ('BUY','SELL')), mint text NOT NULL, reason text NOT NULL,
  screen_id bigint NOT NULL REFERENCES token_security_snapshots,
  amount bigint NOT NULL CHECK(amount>0), minimum_out bigint NOT NULL CHECK(minimum_out>0),
  wire bytea NOT NULL, last_height bigint NOT NULL, expires_at timestamptz NOT NULL,
  state text NOT NULL DEFAULT 'SIGNED' CHECK(state IN ('SIGNED','REPLACED','EXPIRED','FILLED','FAILED','MISMATCH')), checked_at timestamptz, received bigint, fee_lamports bigint, created_at timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX vault_one_pending ON vault_orders(vault) WHERE state='SIGNED';
CREATE INDEX vault_order_recovery ON vault_orders(checked_at NULLS FIRST) WHERE state='REPLACED';
CREATE INDEX vault_history ON vault_orders(vault,created_at DESC);
-- Earliest observed simultaneous reserve drawdown from the entry snapshot.
-- Both token amounts are required to distinguish LP outflow from repricing.
-- +goose StatementBegin
CREATE FUNCTION reserve_warning(entry_id bigint, as_of timestamptz) RETURNS timestamptz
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
-- +goose Down
DROP FUNCTION reserve_warning(bigint,timestamptz);
DROP TABLE vault_orders,trading_vaults;
