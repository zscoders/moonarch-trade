-- +goose Up
CREATE TABLE local_approvals (
 id uuid PRIMARY KEY, policy_hash text NOT NULL, approval jsonb NOT NULL,
 created_at timestamptz NOT NULL DEFAULT now()
);
ALTER TABLE local_execution ADD COLUMN submit_observation text;
-- +goose Down
ALTER TABLE local_execution DROP COLUMN submit_observation;
DROP TABLE local_approvals;
