-- +goose Up
ALTER TABLE wallet_trade_plans ADD COLUMN autonomous boolean NOT NULL DEFAULT false;
ALTER TABLE wallet_trade_plans ADD COLUMN worker_status text NOT NULL DEFAULT 'STOPPED';
ALTER TABLE wallet_trade_plans ADD COLUMN worker_checked_at timestamptz;

-- +goose Down
ALTER TABLE wallet_trade_plans DROP COLUMN worker_checked_at, DROP COLUMN worker_status, DROP COLUMN autonomous;
