-- +goose Up
ALTER TABLE discovery_cohorts DROP CONSTRAINT discovery_cohorts_cohort_check;
ALTER TABLE discovery_cohorts ADD CONSTRAINT discovery_cohorts_cohort_check CHECK
 (cohort IN ('latest_profiles','mature_liquid','paper_pumpswap','organic_flow','jupiter_trending_5m','orca_catalog','raydium_catalog'));

-- +goose Down
-- Restoring the old constraint requires an archive without catalogue admissions.
ALTER TABLE discovery_cohorts DROP CONSTRAINT discovery_cohorts_cohort_check;
ALTER TABLE discovery_cohorts ADD CONSTRAINT discovery_cohorts_cohort_check CHECK
 (cohort IN ('latest_profiles','mature_liquid','paper_pumpswap','organic_flow','jupiter_trending_5m'));
