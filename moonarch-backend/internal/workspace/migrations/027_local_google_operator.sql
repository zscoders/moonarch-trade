-- +goose Up
CREATE TABLE local_google_operator (
    singleton boolean PRIMARY KEY DEFAULT true CHECK (singleton),
    google_subject text NOT NULL
);

-- +goose Down
DROP TABLE local_google_operator;
