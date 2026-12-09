-- +goose Up
ALTER TABLE discovery_cohorts DROP CONSTRAINT discovery_cohorts_cohort_check,
  ADD CHECK (cohort IN ('latest_profiles','mature_liquid','paper_pumpswap','organic_flow',
                        'jupiter_trending_5m','jupiter_trending_24h','orca_catalog','raydium_catalog'));

-- +goose Down
ALTER TABLE discovery_cohorts DROP CONSTRAINT discovery_cohorts_cohort_check,
  ADD CHECK (cohort IN ('latest_profiles','mature_liquid','paper_pumpswap','organic_flow',
                        'jupiter_trending_5m','orca_catalog','raydium_catalog'));
