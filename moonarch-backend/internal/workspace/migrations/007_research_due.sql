-- +goose Up
CREATE INDEX security_observation_time ON token_security_snapshots(observed_at,id);
-- +goose Down
DROP INDEX security_observation_time;
