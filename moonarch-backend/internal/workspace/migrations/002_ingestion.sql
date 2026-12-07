-- +goose Up
CREATE TABLE ingestion_sources (
    source text PRIMARY KEY,
    status text NOT NULL DEFAULT 'STARTING',
    last_attempt timestamptz,
    checkpoint jsonb NOT NULL DEFAULT '{}',
    revision bigint NOT NULL DEFAULT 0,
    event_count bigint NOT NULL DEFAULT 0
);
INSERT INTO ingestion_sources(source) VALUES ('solana'),('dex'),('discovery'),('jupiter');

CREATE TABLE market_events (
    sequence bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    source text NOT NULL REFERENCES ingestion_sources(source),
    event_key text NOT NULL,
    kind text NOT NULL,
    observed_at timestamptz NOT NULL,
    event_time timestamptz,
    payload jsonb NOT NULL,
    UNIQUE (source, event_key)
);
CREATE INDEX market_events_source_sequence ON market_events (source, sequence DESC);

-- Preserve the one observation that can be recovered from a Phase 0 installation.
INSERT INTO market_events(source,event_key,kind,observed_at,event_time,payload)
SELECT 'dex','legacy/' || (snapshot->>'observedAt'),'pool.snapshot',last_attempt,
       (snapshot->>'observedAt')::timestamptz,snapshot || jsonb_build_object('pool','Czfq3xZZDmsdGdUyrNLtRhGc47cXcZtLG4crryfu44zE')
FROM market_feed WHERE snapshot IS NOT NULL;
UPDATE ingestion_sources SET event_count=(SELECT count(*) FROM market_events WHERE source='dex')
WHERE source='dex';

-- +goose Down
DROP TABLE market_events;
DROP TABLE ingestion_sources;
