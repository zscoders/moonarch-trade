-- +goose Up
ALTER TABLE wallet_trade_plans DROP CONSTRAINT wallet_trade_plans_budget_usdc_check;
ALTER TABLE wallet_trade_plans ADD CONSTRAINT wallet_trade_plans_budget_usdc_check
 CHECK (budget_usdc BETWEEN 1000000 AND 50000000 AND (autonomous OR budget_usdc>=20000000));

-- +goose Down
ALTER TABLE wallet_trade_plans DROP CONSTRAINT wallet_trade_plans_budget_usdc_check;
UPDATE wallet_trade_plans SET budget_usdc=20000000 WHERE budget_usdc<20000000;
ALTER TABLE wallet_trade_plans ADD CONSTRAINT wallet_trade_plans_budget_usdc_check CHECK (budget_usdc BETWEEN 20000000 AND 50000000);
