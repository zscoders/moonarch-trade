-- +goose Up
CREATE VIEW paper_screen_model AS
SELECT s.id AS screen_id, model.id AS run_id
FROM token_security_snapshots s
CROSS JOIN LATERAL (
    SELECT r.id FROM research_runs r
    WHERE r.report#>>'{manifest,policy}'='AR-S2/micro-candidate-1'
      AND r.screen_through<s.id AND r.created_at<=s.observed_at
    ORDER BY r.screen_through DESC,r.quote_through DESC,r.created_at DESC,r.id DESC
    LIMIT 1
) model;

-- +goose Down
DROP VIEW paper_screen_model;
