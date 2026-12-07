-- +goose Up
CREATE TABLE discovery_cohorts (
    discovery bigint NOT NULL REFERENCES market_events(sequence),
    cohort text NOT NULL CHECK (cohort IN ('latest_profiles', 'mature_liquid')),
    first_seen_at timestamptz NOT NULL,
    admission jsonb NOT NULL,
    PRIMARY KEY (discovery, cohort)
);

-- The sole discovery source before this migration was latest Solana profiles.
INSERT INTO discovery_cohorts (discovery, cohort, first_seen_at, admission)
SELECT sequence, 'latest_profiles', observed_at,
       jsonb_build_object('pairCreatedAt',payload->'pairCreatedAt','liquidityUsd',payload#>'{liquidity,usd}')
FROM market_events WHERE source='discovery' AND kind='pool.discovered';

-- +goose Down
DROP TABLE discovery_cohorts;
