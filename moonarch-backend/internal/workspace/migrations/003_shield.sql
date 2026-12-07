-- +goose Up
CREATE INDEX market_discoveries ON market_events(sequence) WHERE kind = 'pool.discovered' AND source = 'discovery';
CREATE TABLE token_security_snapshots (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    discovery bigint NOT NULL REFERENCES market_events(sequence),
    previous_id bigint NOT NULL,
    mint text NOT NULL,
    rule_version text NOT NULL,
    observed_at timestamptz NOT NULL,
    evidence jsonb NOT NULL,
    report jsonb NOT NULL,
    UNIQUE(discovery, rule_version, previous_id)
);
CREATE INDEX security_by_pool ON token_security_snapshots(discovery, id DESC);
CREATE INDEX security_by_mint ON token_security_snapshots(mint, id DESC);
-- +goose Down
DROP TABLE token_security_snapshots;
DROP INDEX market_discoveries;
