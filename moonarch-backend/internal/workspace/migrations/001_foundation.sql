-- +goose Up
CREATE TABLE workspace_sessions (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    mode text NOT NULL UNIQUE CHECK (mode IN ('PAPER', 'SHADOW')),
    created_at timestamptz NOT NULL DEFAULT now(),
    active_usd numeric(20,2),
    reserve_usd numeric(20,2),
    fees_usd numeric(20,2),
    CHECK ((mode = 'PAPER' AND num_nonnulls(active_usd, reserve_usd, fees_usd) = 3
            AND active_usd >= 0 AND reserve_usd >= 0 AND fees_usd >= 0)
        OR (mode = 'SHADOW' AND num_nonnulls(active_usd, reserve_usd, fees_usd) = 0))
);
INSERT INTO workspace_sessions (mode, active_usd, reserve_usd, fees_usd)
VALUES ('PAPER', 8, 20, 2), ('SHADOW', NULL, NULL, NULL);

CREATE TABLE market_feed (
    id boolean PRIMARY KEY DEFAULT true CHECK (id),
    last_attempt timestamptz NOT NULL,
    succeeded boolean NOT NULL,
    snapshot jsonb
);

-- +goose Down
DROP TABLE market_feed;
DROP TABLE workspace_sessions;
