-- +goose Up
ALTER TABLE discovery_cohorts DROP CONSTRAINT discovery_cohorts_cohort_check,
  ADD CHECK (cohort IN ('latest_profiles','mature_liquid','paper_pumpswap','organic_flow',
    'jupiter_trending_5m','jupiter_trending_24h','orca_catalog','raydium_catalog','new_pumpswap'));
CREATE INDEX discovery_new_pumpswap ON discovery_cohorts(first_seen_at, discovery) WHERE cohort='new_pumpswap';

-- +goose Down
DROP INDEX discovery_new_pumpswap;
DELETE FROM discovery_cohorts WHERE cohort='new_pumpswap';
ALTER TABLE discovery_cohorts DROP CONSTRAINT discovery_cohorts_cohort_check,
  ADD CHECK (cohort IN ('latest_profiles','mature_liquid','paper_pumpswap','organic_flow',
    'jupiter_trending_5m','jupiter_trending_24h','orca_catalog','raydium_catalog'));
