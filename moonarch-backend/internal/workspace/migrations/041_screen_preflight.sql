-- +goose Up
ALTER TABLE token_security_snapshots ADD COLUMN preflight_reason text NOT NULL DEFAULT '';
CREATE INDEX market_supported_discoveries ON market_events(sequence DESC)
WHERE source='discovery' AND kind='pool.discovered' AND payload->>'dexId' IN ('pumpswap','orca');

-- +goose Down
DROP INDEX market_supported_discoveries;
ALTER TABLE token_security_snapshots DROP COLUMN preflight_reason;
