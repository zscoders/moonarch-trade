-- +goose Up
CREATE INDEX market_chart_history ON market_events(event_time DESC,sequence DESC)
WHERE source='dex' AND kind='pool.snapshot' AND payload->>'priceUsd' IS NOT NULL;

-- +goose Down
DROP INDEX market_chart_history;
