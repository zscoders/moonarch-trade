-- +goose Up
CREATE TABLE google_accounts (
    google_subject text PRIMARY KEY,
    email text NOT NULL,
    registered_at timestamptz NOT NULL DEFAULT now()
);
INSERT INTO google_accounts (google_subject,email)
SELECT DISTINCT ON (google_subject) google_subject,email FROM operator_sessions
ORDER BY google_subject,expires_at DESC;

-- An existing local operator keeps the same Google subject. A VPS operator can
-- reserve the management role for a verified Gmail or Workspace identity.
ALTER TABLE local_google_operator ALTER COLUMN google_subject DROP NOT NULL,
    ADD COLUMN pending_email text,
    ADD CHECK ((google_subject IS NULL) <> (pending_email IS NULL));

-- Earlier wallet proofs have no account owner and must be signed again.
ALTER TABLE wallet_challenges ADD COLUMN google_subject text REFERENCES google_accounts;
ALTER TABLE wallet_logins ADD COLUMN google_subject text REFERENCES google_accounts;

-- +goose Down
ALTER TABLE wallet_logins DROP COLUMN google_subject;
ALTER TABLE wallet_challenges DROP COLUMN google_subject;
DELETE FROM local_google_operator WHERE google_subject IS NULL;
ALTER TABLE local_google_operator DROP COLUMN pending_email, ALTER COLUMN google_subject SET NOT NULL;
DROP TABLE google_accounts;
