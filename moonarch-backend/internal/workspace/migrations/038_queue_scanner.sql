-- +goose Up
ALTER TABLE token_security_snapshots ADD COLUMN queue_scan boolean NOT NULL DEFAULT false;
CREATE INDEX security_supplemental_latest ON token_security_snapshots(id DESC) WHERE momentum_scan OR queue_scan;

-- +goose Down
DROP INDEX security_supplemental_latest;
ALTER TABLE token_security_snapshots DROP COLUMN queue_scan;
