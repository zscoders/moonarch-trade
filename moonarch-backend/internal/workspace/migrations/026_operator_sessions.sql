-- +goose Up
CREATE TABLE operator_sessions (
    token_hash bytea PRIMARY KEY,
    google_subject text NOT NULL,
    email text NOT NULL,
    expires_at timestamptz NOT NULL
);
CREATE INDEX operator_sessions_expiry ON operator_sessions(expires_at);

-- +goose Down
DROP TABLE operator_sessions;
