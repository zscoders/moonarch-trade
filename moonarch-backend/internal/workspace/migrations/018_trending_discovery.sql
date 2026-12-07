-- +goose Up
ALTER TABLE discovery_cohorts DROP CONSTRAINT discovery_cohorts_cohort_check;
ALTER TABLE discovery_cohorts ADD CONSTRAINT discovery_cohorts_cohort_check
    CHECK (cohort IN ('latest_profiles', 'mature_liquid', 'paper_pumpswap', 'organic_flow', 'jupiter_trending_5m'));

-- +goose Down
DELETE FROM discovery_cohorts WHERE cohort = 'jupiter_trending_5m';
ALTER TABLE discovery_cohorts DROP CONSTRAINT discovery_cohorts_cohort_check;
ALTER TABLE discovery_cohorts ADD CONSTRAINT discovery_cohorts_cohort_check
    CHECK (cohort IN ('latest_profiles', 'mature_liquid', 'paper_pumpswap', 'organic_flow'));
