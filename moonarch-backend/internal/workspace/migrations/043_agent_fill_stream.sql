-- +goose Up
CREATE INDEX paper_reconciled_events ON paper_events(session_id,sequence DESC)
 WHERE kind IN ('BUY_RECONCILED','SELL_RECONCILED');

-- +goose Down
DROP INDEX paper_reconciled_events;
