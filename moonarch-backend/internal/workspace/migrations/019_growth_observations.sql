-- +goose Up
CREATE TABLE research_growth_entries (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    screen_id bigint NOT NULL UNIQUE REFERENCES token_security_snapshots(id),
    selected_at timestamptz NOT NULL,
    observed_at timestamptz NOT NULL,
    settled bigint NOT NULL,
    free_cash bigint NOT NULL,
    mint text NOT NULL,
    notional bigint NOT NULL CHECK (notional > 0),
    quantity numeric(20,0) CHECK (quantity > 0),
    source text NOT NULL CHECK (source IN ('PASS','WATCH')),
    shield_verdict text NOT NULL CHECK (shield_verdict IN ('PASS','BLOCK')),
    buy_quote jsonb,
    reverse_quote jsonb,
    entry_valid boolean NOT NULL,
    issue text NOT NULL,
    CHECK (issue <> '' OR (buy_quote IS NOT NULL AND reverse_quote IS NOT NULL AND quantity IS NOT NULL)),
    CHECK (NOT entry_valid OR issue='')
);
CREATE INDEX growth_paths_by_time ON research_growth_entries(observed_at DESC) WHERE issue='';
CREATE TABLE research_growth_ticks (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    entry_id bigint NOT NULL REFERENCES research_growth_entries(id),
    tick integer NOT NULL CHECK (tick BETWEEN 1 AND 360),
    quantity numeric(20,0) NOT NULL CHECK (quantity>0),
    observed_at timestamptz NOT NULL,
    quote jsonb,
    issue text NOT NULL,
    UNIQUE(entry_id,tick),
    CHECK (issue<>'' OR quote IS NOT NULL)
);
-- +goose Down
DROP TABLE research_growth_ticks;
DROP TABLE research_growth_entries;
