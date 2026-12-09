-- +goose Up
CREATE TABLE wallet_trade_plans (
    google_subject text NOT NULL REFERENCES google_accounts,
    wallet text NOT NULL,
    strategy text NOT NULL CHECK (strategy IN ('AR-S1/micro-1','AR-S2/micro-candidate-1','AR-Sample/1')),
    budget_usdc bigint NOT NULL CHECK (budget_usdc BETWEEN 20000000 AND 50000000),
    enabled boolean NOT NULL DEFAULT false,
    revision bigint NOT NULL DEFAULT 1,
    PRIMARY KEY (google_subject, wallet),
    UNIQUE (wallet)
);

CREATE TABLE phantom_swaps (
    id uuid PRIMARY KEY,
    google_subject text NOT NULL,
    wallet text NOT NULL,
    revision bigint NOT NULL,
    strategy text NOT NULL,
    screen_id bigint NOT NULL REFERENCES token_security_snapshots,
    signal text NOT NULL,
    side text NOT NULL CHECK (side IN ('BUY','SELL')),
    parent uuid REFERENCES phantom_swaps,
    mint text NOT NULL,
    reason text NOT NULL,
    input_units bigint NOT NULL CHECK (input_units>0),
    minimum_out bigint NOT NULL CHECK (minimum_out>0),
    wire bytea NOT NULL,
    last_height bigint NOT NULL,
    state text NOT NULL DEFAULT 'OFFERED' CHECK (state IN ('OFFERED','SIGNED','FILLED','FAILED','CANCELLED','UNCONFIRMED','MISMATCH')),
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    expires_at timestamptz NOT NULL,
    signature text UNIQUE,
    received bigint,
    fee_lamports bigint,
    filled_at timestamptz,
    checked_at timestamptz,
    peak_net bigint NOT NULL DEFAULT 0,
    FOREIGN KEY (google_subject,wallet) REFERENCES wallet_trade_plans,
    CHECK ((side='SELL')=(parent IS NOT NULL))
);
CREATE UNIQUE INDEX phantom_unresolved ON phantom_swaps(wallet) WHERE state IN ('SIGNED','OFFERED','UNCONFIRMED','MISMATCH');
CREATE UNIQUE INDEX phantom_buy_signal ON phantom_swaps(wallet,signal) WHERE side='BUY' AND state<>'CANCELLED';
CREATE UNIQUE INDEX phantom_full_sale ON phantom_swaps(parent) WHERE state='FILLED' AND side='SELL';
CREATE INDEX phantom_wallet_history ON phantom_swaps(wallet,created_at DESC);

-- +goose Down
DROP TABLE phantom_swaps;
DROP TABLE wallet_trade_plans;
