package workspace

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"filippo.io/edwards25519"
	sol "github.com/gagliardetto/solana-go"
	"github.com/google/uuid"
)

var ErrIdentity = errors.New("invalid wallet identity")

type WalletChallenge struct {
	ID      string    `json:"id"`
	Message string    `json:"message"`
	Expires time.Time `json:"expiresAt"`
}

func WalletOrigin(origin string) bool {
	u, err := url.Parse(origin)
	if err != nil || u.User != nil || u.Host == "" || u.Scheme+"://"+u.Host != origin {
		return false
	}
	switch u.Hostname() {
	case "localhost", "127.0.0.1", "::1":
		return u.Scheme == "http" || u.Scheme == "https"
	}
	return u.Scheme == "https"
}

func (s Store) Challenge(ctx context.Context, subject, origin, address string) (WalletChallenge, error) {
	var c WalletChallenge
	pk, err := sol.PublicKeyFromBase58(address)
	point, pointErr := new(edwards25519.Point).SetBytes(pk[:])
	if subject == "" || err != nil || pointErr != nil || !bytes.Equal(point.Bytes(), pk[:]) || new(edwards25519.Point).MultByCofactor(point).Equal(edwards25519.NewIdentityPoint()) == 1 || !WalletOrigin(origin) {
		return c, ErrIdentity
	}
	u, _ := url.Parse(origin)
	now := time.Now().UTC().Truncate(time.Second)
	c.ID = uuid.NewString()
	c.Expires = now.Add(3 * time.Minute)
	c.Message = fmt.Sprintf("%s wants you to sign in with your Solana account:\n%s\n\nSign in to moonarch.trade. This authorizes wallet identification only.\n\nURI: %s/wallet\nVersion: 1\nChain ID: solana:mainnet\nNonce: %s\nIssued At: %s\nExpiration Time: %s", u.Host, address, origin, strings.ReplaceAll(c.ID, "-", ""), now.Format(time.RFC3339), c.Expires.Format(time.RFC3339))
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return c, err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, "DELETE FROM wallet_challenges WHERE expires_at <= now()"); err != nil {
		return c, err
	}
	if _, err = tx.ExecContext(ctx, "DELETE FROM wallet_logins WHERE expires_at <= now()"); err != nil {
		return c, err
	}
	_, err = tx.ExecContext(ctx, "INSERT INTO wallet_challenges(id,address,origin,message,expires_at,google_subject) VALUES($1,$2,$3,$4,$5,$6)", c.ID, address, origin, c.Message, c.Expires, subject)
	if err != nil {
		return c, err
	}
	return c, tx.Commit()
}

func (s Store) Login(ctx context.Context, subject, origin, id string, signature []byte) (string, error) {
	if _, err := uuid.Parse(id); err != nil || !WalletOrigin(origin) || len(signature) != ed25519.SignatureSize {
		return "", ErrIdentity
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	var address, message string
	err = tx.QueryRowContext(ctx, `UPDATE wallet_challenges SET consumed=true WHERE id=$1 AND origin=$2 AND google_subject=$3 AND NOT consumed AND expires_at>clock_timestamp() RETURNING address,message`, id, origin, subject).Scan(&address, &message)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrIdentity
	}
	if err != nil {
		return "", err
	}
	pk, err := sol.PublicKeyFromBase58(address)
	if err != nil || !ed25519.Verify(pk[:], []byte(message), signature) {
		return "", ErrIdentity
	}
	var secret [32]byte
	if _, err = rand.Read(secret[:]); err != nil {
		return "", err
	}
	token := hex.EncodeToString(secret[:])
	h := sha256.Sum256([]byte(token))
	_, err = tx.ExecContext(ctx, "INSERT INTO wallet_logins (token_hash,address,origin,expires_at,google_subject) VALUES($1,$2,$3,now()+interval '30 minutes',$4)", h[:], address, origin, subject)
	if err != nil {
		return "", err
	}
	return token, tx.Commit()
}

func (s Store) Identity(ctx context.Context, subject, origin, token string) (string, error) {
	if len(token) != 64 {
		return "", nil
	}
	h := sha256.Sum256([]byte(token))
	var address string
	err := s.DB.QueryRowContext(ctx, "SELECT address FROM wallet_logins WHERE token_hash=$1 AND origin=$2 AND google_subject=$3 AND expires_at>now()", h[:], origin, subject).Scan(&address)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return address, err
}
func (s Store) Logout(ctx context.Context, subject, origin, token string) error {
	h := sha256.Sum256([]byte(token))
	_, err := s.DB.ExecContext(ctx, "DELETE FROM wallet_logins WHERE token_hash=$1 AND origin=$2 AND google_subject=$3", h[:], origin, subject)
	return err
}
