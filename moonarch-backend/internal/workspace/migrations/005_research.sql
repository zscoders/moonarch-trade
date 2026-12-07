-- +goose Up
CREATE TABLE research_exit_quotes (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    screen_id bigint NOT NULL REFERENCES token_security_snapshots(id),
    tick smallint NOT NULL CHECK (tick BETWEEN 1 AND 12),
    observed_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    quantity numeric(20,0) NOT NULL CHECK (quantity > 0),
    quote jsonb,
    issue text NOT NULL,
    UNIQUE (screen_id,tick),
    CHECK ((quote IS NULL) = (issue <> ''))
);
CREATE TABLE research_runs (
    id text PRIMARY KEY,
    screen_through bigint NOT NULL,
    quote_through bigint NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    report jsonb NOT NULL,
    artifact jsonb NOT NULL
);
CREATE INDEX research_runs_latest ON research_runs (screen_through DESC,quote_through DESC,created_at DESC);
-- +goose Down
DROP TABLE research_runs,research_exit_quotes;
