-- +goose Up
-- One shared quota for the API replicas and the research observer.
CREATE TABLE jupiter_budget (
 singleton boolean PRIMARY KEY DEFAULT true CHECK (singleton),
 next_at timestamptz NOT NULL DEFAULT '-infinity',
 retry_at timestamptz NOT NULL DEFAULT '-infinity'
);
INSERT INTO jupiter_budget DEFAULT VALUES;

-- +goose Down
DROP TABLE jupiter_budget;
