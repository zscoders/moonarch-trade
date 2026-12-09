package workspace

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"time"
)

type Account struct {
	Subject  string
	Email    string
	Operator bool
}

func (s Store) CreateOperatorSession(ctx context.Context, token, subject, email string, expires time.Time, authoritativeEmail bool) error {
	hash := sha256.Sum256([]byte(token))
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, `INSERT INTO google_accounts (google_subject,email) VALUES ($1,$2)
		ON CONFLICT (google_subject) DO UPDATE SET email=EXCLUDED.email`, subject, email); err != nil {
		return err
	}
	if authoritativeEmail {
		if _, err = tx.ExecContext(ctx, `UPDATE local_google_operator SET google_subject=$1,pending_email=NULL
			WHERE pending_email=$2 AND google_subject IS NULL`, subject, email); err != nil {
			return err
		}
	}
	if _, err = tx.ExecContext(ctx, "DELETE FROM operator_sessions WHERE expires_at <= now()"); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, "INSERT INTO operator_sessions (token_hash,google_subject,email,expires_at) VALUES ($1,$2,$3,$4)", hash[:], subject, email, expires); err != nil {
		return err
	}
	return tx.Commit()
}

func (s Store) OperatorSession(ctx context.Context, token string) (Account, error) {
	hash := sha256.Sum256([]byte(token))
	var account Account
	err := s.DB.QueryRowContext(ctx, `SELECT a.google_subject,a.email,EXISTS (
		SELECT 1 FROM local_google_operator o WHERE o.google_subject=a.google_subject)
		FROM operator_sessions s JOIN google_accounts a USING (google_subject)
		WHERE s.token_hash=$1 AND s.expires_at>now()`, hash[:]).Scan(&account.Subject, &account.Email, &account.Operator)
	if errors.Is(err, sql.ErrNoRows) {
		return Account{}, nil
	}
	return account, err
}

func (s Store) RevokeOperatorSession(ctx context.Context, token string) error {
	hash := sha256.Sum256([]byte(token))
	_, err := s.DB.ExecContext(ctx, "DELETE FROM operator_sessions WHERE token_hash=$1", hash[:])
	return err
}
