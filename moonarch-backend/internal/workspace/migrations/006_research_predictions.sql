-- +goose Up
CREATE TABLE research_predictions (
    run_id text NOT NULL REFERENCES research_runs(id),
    screen_id bigint NOT NULL REFERENCES token_security_snapshots(id),
    prediction jsonb NOT NULL,
    PRIMARY KEY(run_id,screen_id)
);
-- +goose Down
DROP TABLE research_predictions;
