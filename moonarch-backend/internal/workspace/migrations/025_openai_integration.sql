-- +goose Up
CREATE TABLE ai_integration (
    singleton boolean PRIMARY KEY DEFAULT true CHECK (singleton),
    revision bigint NOT NULL DEFAULT 1,
    encrypted_key bytea,
    model text NOT NULL DEFAULT 'gpt-5.4-mini',
    enabled boolean NOT NULL DEFAULT false,
    tested_at timestamptz,
    CHECK (NOT enabled OR encrypted_key IS NOT NULL)
);
INSERT INTO ai_integration DEFAULT VALUES;

CREATE TABLE ai_reviews (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    revision bigint NOT NULL,
    model text NOT NULL,
    session_id uuid REFERENCES paper_engine(session_id),
    screen_id bigint REFERENCES token_security_snapshots(id),
    strategy text,
    features jsonb,
    created_at timestamptz NOT NULL DEFAULT now(),
    started_at timestamptz,
    result text NOT NULL DEFAULT '',
    reserved_nusd bigint NOT NULL DEFAULT 0,
    spent_nusd bigint,
    UNIQUE(session_id, screen_id, strategy, revision)
);
CREATE INDEX ai_review_queue ON ai_reviews(id) WHERE started_at IS NULL AND result='';
CREATE INDEX ai_review_usage ON ai_reviews(started_at) WHERE started_at IS NOT NULL;

ALTER TABLE paper_decisions ADD COLUMN ai_model text;

-- +goose Down
ALTER TABLE paper_decisions DROP COLUMN ai_model;
DROP TABLE ai_reviews, ai_integration;
