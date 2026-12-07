-- +goose Up
ALTER TABLE paper_engine ADD COLUMN strategy text NOT NULL DEFAULT 'AR-S1/micro-1'
    CHECK (strategy IN ('AR-S1/micro-1', 'AR-S2/micro-candidate-1'));
ALTER TABLE paper_commands ADD COLUMN strategy text NOT NULL DEFAULT '';
ALTER TABLE paper_decisions ADD COLUMN research_run text REFERENCES research_runs(id);

CREATE VIEW paper_strategy_positions AS
SELECT p.id, p.state, p.closed_at, p.payload || jsonb_build_object(
    'policy',coalesce(d.policy,'AR-S1/micro-1'), 'researchRun',d.research_run
) AS payload
FROM paper_position_rows p LEFT JOIN paper_decisions d ON d.screen_id=p.screen_id;

-- +goose Down
DROP VIEW paper_strategy_positions;
ALTER TABLE paper_decisions DROP COLUMN research_run;
ALTER TABLE paper_commands DROP COLUMN strategy;
ALTER TABLE paper_engine DROP COLUMN strategy;
