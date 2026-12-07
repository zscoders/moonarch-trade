-- +goose Up
CREATE TABLE wallet_challenges (
 id uuid PRIMARY KEY, address text NOT NULL, origin text NOT NULL, message text NOT NULL,
 expires_at timestamptz NOT NULL, consumed boolean NOT NULL DEFAULT false
);
CREATE INDEX wallet_challenge_expiry ON wallet_challenges(expires_at);
CREATE TABLE wallet_logins (
 token_hash bytea PRIMARY KEY, address text NOT NULL, origin text NOT NULL, expires_at timestamptz NOT NULL
);
CREATE INDEX wallet_login_expiry ON wallet_logins(expires_at);
CREATE TABLE shadow_wallet (singleton boolean PRIMARY KEY CHECK(singleton), address text NOT NULL);
CREATE TABLE shadow_orders (
 id uuid PRIMARY KEY, created_at timestamptz NOT NULL DEFAULT now(), status text NOT NULL,
 reason text NOT NULL, request_id text NOT NULL DEFAULT '', message_hash text NOT NULL DEFAULT '',
 min_out text NOT NULL DEFAULT '', version text NOT NULL DEFAULT ''
);
CREATE TABLE local_execution (
 id uuid PRIMARY KEY, payer text NOT NULL, genesis text NOT NULL, policy_hash text NOT NULL,
 input_mint text NOT NULL, output_mint text NOT NULL, input_units bigint NOT NULL CHECK(input_units>0),
 min_output bigint NOT NULL CHECK(min_output>0), fee_cap bigint NOT NULL,
 state text NOT NULL CHECK(state IN ('SIGNED','UNKNOWN','RECONCILED','FAILED','MISMATCH')),
 request_id text NOT NULL UNIQUE, signature text NOT NULL UNIQUE, wire bytea NOT NULL,
 last_height bigint NOT NULL, created_at timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX local_execution_open ON local_execution(genesis,payer) WHERE state IN ('SIGNED','UNKNOWN','MISMATCH');
CREATE TABLE local_execution_receipts (
 intent uuid PRIMARY KEY REFERENCES local_execution(id), signature text NOT NULL UNIQUE,
 slot bigint NOT NULL, input_spent bigint NOT NULL, output_received bigint NOT NULL, fee_lamports bigint NOT NULL
);
-- +goose Down
DROP TABLE local_execution_receipts,local_execution,shadow_orders,shadow_wallet,wallet_logins,wallet_challenges;
