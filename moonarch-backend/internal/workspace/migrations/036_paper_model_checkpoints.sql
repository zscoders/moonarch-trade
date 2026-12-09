-- +goose Up
-- Source screen and quote IDs in the manifest belong to the training database.
CREATE TABLE paper_model_checkpoints (
    run_id text PRIMARY KEY,
    artifact_sha256 text NOT NULL,
    manifest jsonb NOT NULL,
    artifact jsonb NOT NULL
);
CREATE TABLE paper_model_activations (
    activated_at timestamptz PRIMARY KEY DEFAULT clock_timestamp(),
    run_id text NOT NULL REFERENCES paper_model_checkpoints
);
CREATE VIEW paper_screen_checkpoint AS
SELECT s.id AS screen_id, a.run_id
FROM token_security_snapshots s
CROSS JOIN LATERAL (
    SELECT run_id FROM paper_model_activations WHERE activated_at<=s.observed_at
    ORDER BY activated_at DESC LIMIT 1
) a;
CREATE TABLE paper_checkpoint_predictions (
    run_id text NOT NULL REFERENCES paper_model_checkpoints,
    screen_id bigint NOT NULL REFERENCES token_security_snapshots,
    prediction jsonb NOT NULL,
    PRIMARY KEY (run_id,screen_id)
);
ALTER TABLE paper_decisions ADD COLUMN checkpoint_run text REFERENCES paper_model_checkpoints,
    ADD CHECK (research_run IS NULL OR checkpoint_run IS NULL);

CREATE OR REPLACE VIEW paper_strategy_positions AS
SELECT p.id,p.state,p.closed_at,p.payload || jsonb_build_object(
    'policy',coalesce(d.policy,'AR-S1/micro-1'),'researchRun',coalesce(d.checkpoint_run,d.research_run),
    'entryNotional',pos.entry_notional::text,'exitProfile',pos.exit_profile
) AS payload, pos.session_id
FROM paper_position_rows p JOIN paper_positions pos USING(id)
LEFT JOIN paper_decisions d ON d.session_id=pos.session_id AND d.screen_id=p.screen_id;

-- +goose Down
CREATE OR REPLACE VIEW paper_strategy_positions AS
SELECT p.id,p.state,p.closed_at,p.payload || jsonb_build_object(
    'policy',coalesce(d.policy,'AR-S1/micro-1'),'researchRun',d.research_run,
    'entryNotional',pos.entry_notional::text,'exitProfile',pos.exit_profile
) AS payload, pos.session_id
FROM paper_position_rows p JOIN paper_positions pos USING(id)
LEFT JOIN paper_decisions d ON d.session_id=pos.session_id AND d.screen_id=p.screen_id;
ALTER TABLE paper_decisions DROP COLUMN checkpoint_run;
DROP VIEW paper_screen_checkpoint;
DROP TABLE paper_checkpoint_predictions,paper_model_activations,paper_model_checkpoints;
