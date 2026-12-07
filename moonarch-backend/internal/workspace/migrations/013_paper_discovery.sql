-- +goose Up
ALTER TABLE discovery_cohorts DROP CONSTRAINT discovery_cohorts_cohort_check;
ALTER TABLE discovery_cohorts ADD CONSTRAINT discovery_cohorts_cohort_check
    CHECK (cohort IN ('latest_profiles', 'mature_liquid', 'paper_pumpswap'));

-- +goose Down
DELETE FROM discovery_cohorts WHERE cohort = 'paper_pumpswap';
ALTER TABLE discovery_cohorts DROP CONSTRAINT discovery_cohorts_cohort_check;
ALTER TABLE discovery_cohorts ADD CONSTRAINT discovery_cohorts_cohort_check
    CHECK (cohort IN ('latest_profiles', 'mature_liquid'));
