package workspace

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/sha256"
	"database/sql"
	"errors"
	"net/http"
	"strings"
	"time"

	"moonarch-backend/internal/openai"
)

var ErrAIConfig = errors.New("invalid OpenAI settings")
var ErrAIBudget = errors.New("AI budget reached")

type AISettings struct {
	Configured bool       `json:"configured"`
	Model      string     `json:"model"`
	Models     []string   `json:"models"`
	Enabled    bool       `json:"enabled"`
	Revision   int64      `json:"revision"`
	TestedAt   *time.Time `json:"testedAt"`
}

type AIIntegration struct {
	Store
	vault  cipher.AEAD
	client *http.Client
}

func NewAIIntegration(s Store, control string) *AIIntegration {
	a := &AIIntegration{Store: s, client: openai.Client}
	if len(control) >= 32 {
		// The persistent server capability is independent of the database backup.
		key, err := hkdf.Key(sha256.New, []byte(control), nil, "moonarch/openai-key/v1", 32)
		if err != nil {
			panic(err)
		}
		block, err := aes.NewCipher(key)
		if err != nil {
			panic(err)
		}
		a.vault, err = cipher.NewGCMWithRandomNonce(block)
		if err != nil {
			panic(err)
		}
	}
	return a
}

func (s Store) AISettings(ctx context.Context) (AISettings, error) {
	settings := AISettings{Models: openai.Models()}
	err := s.DB.QueryRowContext(ctx, `SELECT encrypted_key IS NOT NULL,model,enabled,revision,tested_at FROM ai_integration WHERE singleton`).
		Scan(&settings.Configured, &settings.Model, &settings.Enabled, &settings.Revision, &settings.TestedAt)
	return settings, err
}

func (a *AIIntegration) Save(ctx context.Context, revision int64, key, model string, enabled bool) error {
	key = strings.TrimSpace(key)
	if _, ok := openai.Lookup(model); !ok || a.vault == nil || len(key) > 1024 || strings.IndexFunc(key, func(r rune) bool { return r < 33 || r > 126 }) >= 0 {
		return ErrAIConfig
	}
	var encrypted []byte
	if key != "" {
		encrypted = a.vault.Seal(nil, nil, []byte(key), nil)
	}
	var configured bool
	var current int64
	tx, err := a.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	err = tx.QueryRowContext(ctx, "SELECT revision,encrypted_key IS NOT NULL FROM ai_integration WHERE singleton FOR UPDATE").Scan(&current, &configured)
	if err != nil {
		return err
	}
	if revision != current {
		return ErrConflict
	}
	if !configured && encrypted == nil {
		return ErrAIConfig
	}
	_, err = tx.ExecContext(ctx, `UPDATE ai_integration SET encrypted_key=coalesce($1,encrypted_key),model=$2,enabled=$3,
		tested_at=CASE WHEN $1::bytea IS NULL AND model=$2 THEN tested_at END,revision=revision+1 WHERE singleton`, encrypted, model, enabled)
	if err != nil {
		return err
	}
	return tx.Commit()
}

const monthStart = "(date_trunc('month', now() AT TIME ZONE 'UTC') AT TIME ZONE 'UTC')"
const dayStart = "(date_trunc('day', now() AT TIME ZONE 'UTC') AT TIME ZONE 'UTC')"
const dailyBudgetNUSD int64 = 200_000_000
const monthlyBudgetNUSD int64 = 5_000_000_000

type reviewJob struct {
	id, revision  int64
	model         string
	key, features []byte
}

// Claim and reserve under the same settings-row lock in every API instance.
// A crashed or timed-out request keeps its reservation and is never resubmitted.
func (a *AIIntegration) claim(ctx context.Context, testRevision int64) (*reviewJob, error) {
	tx, err := a.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var j reviewJob
	var encrypted []byte
	var enabled bool
	err = tx.QueryRowContext(ctx, `SELECT revision,model,enabled,encrypted_key FROM ai_integration WHERE singleton FOR UPDATE`).Scan(&j.revision, &j.model, &enabled, &encrypted)
	if err != nil {
		return nil, err
	}
	test := testRevision != 0
	if test {
		if j.revision != testRevision {
			return nil, ErrConflict
		}
		if len(encrypted) == 0 {
			return nil, ErrAIConfig
		}
	} else {
		if !enabled {
			return nil, nil
		}
		err = tx.QueryRowContext(ctx, `SELECT r.id,r.features FROM ai_reviews r
			JOIN paper_engine e ON e.session_id=r.session_id AND e.strategy=r.strategy
			JOIN token_security_snapshots s ON s.id=r.screen_id
			WHERE r.revision=$1 AND r.result='' AND r.started_at IS NULL AND e.state='RUNNING' AND e.fault=''
			AND r.created_at>now()-interval '15 seconds' AND s.observed_at>now()-interval '90 seconds'
			AND NOT EXISTS(SELECT 1 FROM token_security_snapshots n WHERE n.discovery=s.discovery AND n.id>s.id)
			ORDER BY r.id LIMIT 1`, j.revision).Scan(&j.id, &j.features)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
	}
	var daily, monthly, count int64
	err = tx.QueryRowContext(ctx, `SELECT coalesce(sum(coalesce(spent_nusd,reserved_nusd)) FILTER(WHERE started_at>=`+dayStart+`),0),
		coalesce(sum(coalesce(spent_nusd,reserved_nusd)),0),count(*) FILTER(WHERE started_at>=`+dayStart+`)
		FROM ai_reviews WHERE started_at>=`+monthStart).Scan(&daily, &monthly, &count)
	if err != nil {
		return nil, err
	}
	model, ok := openai.Lookup(j.model)
	if !ok || a.vault == nil {
		return nil, ErrAIConfig
	}
	reserve := model.Reservation()
	if daily+reserve > dailyBudgetNUSD || monthly+reserve > monthlyBudgetNUSD || count >= 500 {
		if test {
			return nil, ErrAIBudget
		}
		_, err = tx.ExecContext(ctx, "UPDATE ai_reviews SET result='BUDGET_REACHED' WHERE id=$1", j.id)
		if err != nil {
			return nil, err
		}
		return nil, tx.Commit()
	}
	j.key, err = a.vault.Open(nil, nil, encrypted, nil)
	if err != nil {
		return nil, ErrAIConfig
	}
	if test {
		err = tx.QueryRowContext(ctx, `INSERT INTO ai_reviews(revision,model,reserved_nusd,started_at) VALUES($1,$2,$3,now()) RETURNING id`, j.revision, j.model, reserve).Scan(&j.id)
	} else {
		_, err = tx.ExecContext(ctx, "UPDATE ai_reviews SET reserved_nusd=$1,started_at=now() WHERE id=$2", reserve, j.id)
	}
	if err != nil {
		return nil, err
	}
	return &j, tx.Commit()
}

func (a *AIIntegration) review(ctx context.Context, testRevision int64) (string, error) {
	j, err := a.claim(ctx, testRevision)
	if err != nil || j == nil {
		return "", err
	}
	result := openai.Review(ctx, a.client, string(j.key), j.model, j.features)
	// Finish accounting even when the requesting browser disconnects.
	finish, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
	defer cancel()
	tx, err := a.DB.BeginTx(finish, nil)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(finish, "UPDATE ai_reviews SET result=$1,spent_nusd=$2 WHERE id=$3", result.Code, result.Cost, j.id); err != nil {
		return "", err
	}
	if testRevision != 0 {
		res, err := tx.ExecContext(finish, `UPDATE ai_integration SET tested_at=CASE WHEN $1='PASS' THEN now() END WHERE singleton AND revision=$2`, result.Code, j.revision)
		if err != nil {
			return "", err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return "", err
		}
		if n == 0 {
			if err = tx.Commit(); err != nil {
				return "", err
			}
			return "", ErrConflict
		}
	}
	return result.Code, tx.Commit()
}

func (a *AIIntegration) Test(ctx context.Context, revision int64) (string, error) {
	if revision < 1 {
		return "", ErrAIConfig
	}
	return a.review(ctx, revision)
}

const AIReviewTimeout = openai.ReviewTimeout + 4*time.Second

func (a *AIIntegration) Run(ctx context.Context) {
	workerWithTimeout(ctx, time.Second, AIReviewTimeout, "openai-review", func(ctx context.Context) error {
		_, err := a.review(ctx, 0)
		return err
	})
}
