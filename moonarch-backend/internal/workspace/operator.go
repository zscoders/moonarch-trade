package workspace

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"time"
)

var ErrLocalOperatorMismatch = errors.New("local operator already enrolled")

func (s Store) CreateOperatorSession(ctx context.Context, token, subject, email string, expires time.Time, enrollLocal bool) error {
	hash := sha256.Sum256([]byte(token))
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if enrollLocal {
		// Competing first logins serialize on the singleton key. Only the pinned
		// subject can create a session, including after logout or restart.
		result, err := tx.ExecContext(ctx, `INSERT INTO local_google_operator (google_subject) VALUES ($1)
			ON CONFLICT (singleton) DO UPDATE SET google_subject = EXCLUDED.google_subject
			WHERE local_google_operator.google_subject = EXCLUDED.google_subject`, subject)
		if err != nil {
			return err
		}
		n, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if n == 0 {
			return ErrLocalOperatorMismatch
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

func (s Store) OperatorSession(ctx context.Context, token, allowedEmail string) (string, error) {
	hash := sha256.Sum256([]byte(token))
	var email string
	err := s.DB.QueryRowContext(ctx, `SELECT s.email FROM operator_sessions s
		WHERE s.token_hash=$1 AND s.expires_at>now()
		AND (s.email=$2 OR ($2='' AND EXISTS (
		    SELECT 1 FROM local_google_operator o WHERE o.google_subject=s.google_subject)))`, hash[:], allowedEmail).Scan(&email)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return email, err
}

func (s Store) RevokeOperatorSession(ctx context.Context, token string) error {
	hash := sha256.Sum256([]byte(token))
	_, err := s.DB.ExecContext(ctx, "DELETE FROM operator_sessions WHERE token_hash=$1", hash[:])
	return err
}
