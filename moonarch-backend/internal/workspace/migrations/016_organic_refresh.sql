-- +goose Up
ALTER TABLE discovery_cohorts ADD COLUMN last_flow_observation timestamptz;
UPDATE discovery_cohorts
SET last_flow_observation = (admission->>'statsAt')::timestamptz
WHERE cohort = 'organic_flow';

-- +goose Down
ALTER TABLE discovery_cohorts DROP COLUMN last_flow_observation;
