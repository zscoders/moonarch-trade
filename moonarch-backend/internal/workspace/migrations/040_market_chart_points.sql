-- +goose Up
-- Keep the small price series separate from the large event payloads. The trigger
-- also maintains it when rolling back to an older API image.
CREATE TABLE market_chart_points (
    sequence bigint PRIMARY KEY REFERENCES market_events(sequence) ON DELETE CASCADE,
    at timestamptz NOT NULL,
    price text NOT NULL
);
CREATE INDEX market_chart_points_time ON market_chart_points(at DESC,sequence DESC) INCLUDE(price);

-- +goose StatementBegin
CREATE FUNCTION record_market_chart_point() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    INSERT INTO market_chart_points(sequence,at,price)
    SELECT NEW.sequence,NEW.event_time,NEW.payload->>'priceUsd'
    WHERE NEW.event_time >= now()-interval '25 hours';
    DELETE FROM market_chart_points WHERE at < now()-interval '25 hours';
    RETURN NEW;
END;
$$;
-- +goose StatementEnd
CREATE TRIGGER market_chart_point_insert AFTER INSERT ON market_events
FOR EACH ROW WHEN (NEW.source='dex' AND NEW.kind='pool.snapshot'
    AND NEW.event_time IS NOT NULL AND NEW.payload->>'priceUsd' IS NOT NULL)
EXECUTE FUNCTION record_market_chart_point();

INSERT INTO market_chart_points(sequence,at,price)
SELECT sequence,event_time,payload->>'priceUsd' FROM market_events
WHERE source='dex' AND kind='pool.snapshot' AND payload->>'priceUsd' IS NOT NULL
    AND event_time >= now()-interval '25 hours'
ON CONFLICT DO NOTHING;

-- +goose Down
DROP TRIGGER market_chart_point_insert ON market_events;
DROP FUNCTION record_market_chart_point();
DROP TABLE market_chart_points;
