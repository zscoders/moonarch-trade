-- +goose Up
ALTER TABLE token_security_snapshots ADD COLUMN momentum_scan boolean NOT NULL DEFAULT false,
    ADD COLUMN momentum_offset smallint CHECK(momentum_offset BETWEEN 0 AND 7);
CREATE INDEX security_momentum_latest ON token_security_snapshots(id DESC) WHERE momentum_scan;
CREATE INDEX market_discovery_time ON market_events(observed_at DESC)
    WHERE source='discovery' AND kind='pool.discovered';

-- +goose Down
DROP INDEX market_discovery_time,security_momentum_latest;
ALTER TABLE token_security_snapshots DROP COLUMN momentum_offset,DROP COLUMN momentum_scan;
