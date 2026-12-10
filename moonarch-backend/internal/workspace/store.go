package workspace

import (
	"context"
	"database/sql"
	"embed"
	"encoding/json"
	"errors"
	"io/fs"
	"time"

	"github.com/pressly/goose/v3"
	"github.com/pressly/goose/v3/lock"
	"moonarch-backend/internal/market"
)

//go:embed migrations/*.sql
var migrations embed.FS

func migrationProvider(db *sql.DB) (*goose.Provider, error) {
	files, err := fs.Sub(migrations, "migrations")
	if err != nil {
		return nil, err
	}
	locker, err := lock.NewPostgresSessionLocker()
	if err != nil {
		return nil, err
	}
	return goose.NewProvider(goose.DialectPostgres, db, files, goose.WithSessionLocker(locker))
}

func MigrationsPending(ctx context.Context, db *sql.DB) (bool, error) {
	provider, err := migrationProvider(db)
	if err != nil {
		return false, err
	}
	return provider.HasPending(ctx)
}

func Migrate(ctx context.Context, db *sql.DB) error {
	provider, err := migrationProvider(db)
	if err != nil {
		return err
	}
	_, err = provider.Up(ctx)
	return err
}

type Session struct {
	ID              string    `json:"sessionId"`
	Mode            string    `json:"mode"`
	Status          string    `json:"status"`
	CreatedAt       time.Time `json:"createdAt"`
	Active          *string   `json:"activeUsd"`
	Reserve         *string   `json:"reserveUsd"`
	Fees            *string   `json:"feeReserveUsd"`
	EntryAllowed    bool      `json:"entryAllowed"`
	ExitAllowed     bool      `json:"exitAllowed"`
	AutoCompounding bool      `json:"autoCompounding"`
	SigningAllowed  bool      `json:"signingAllowed"`
}

type PricePoint struct {
	At    time.Time `json:"at"`
	Price string    `json:"price"`
}
type Feed struct {
	History       []PricePoint     `json:"history,omitempty"`
	Status        string           `json:"status"`
	LastAttempt   *time.Time       `json:"lastAttempt"`
	Snapshot      *market.Snapshot `json:"snapshot"`
	Pool          string           `json:"pool"`
	MaxAgeSeconds int              `json:"maxAgeSeconds"`
}

type Store struct{ DB *sql.DB }

func (s Store) Session(ctx context.Context, mode string) (Session, error) {
	var result Session
	err := s.DB.QueryRowContext(ctx, `SELECT id, mode, created_at, active_usd::text, reserve_usd::text, fees_usd::text
		FROM workspace_sessions WHERE mode = $1`, mode).Scan(&result.ID, &result.Mode, &result.CreatedAt, &result.Active, &result.Reserve, &result.Fees)
	result.Status = "STANDBY"
	if err == nil {
		result.AutoCompounding = true
		err = s.DB.QueryRowContext(ctx, `SELECT state,state='RUNNING' AND fault='' AND exit_heartbeat>now()-interval '12 seconds' AND last_audit>now()-interval '12 seconds'
  AND cap.next_entry>0 AND cap.equity IS NOT NULL,fault<>'LEDGER_MISMATCH' AND recovered_at IS NOT NULL FROM paper_engine JOIN paper_capacity cap USING(session_id) WHERE session_id=$1`, result.ID).Scan(&result.Status, &result.EntryAllowed, &result.ExitAllowed)
	}
	return result, err
}

func (s Store) LatestFeed(ctx context.Context) (Feed, error) {
	result := Feed{Status: "STARTING", Pool: market.Pool, MaxAgeSeconds: int(market.MaxAge.Seconds())}
	var succeeded bool
	var raw []byte
	err := s.DB.QueryRowContext(ctx, "SELECT last_attempt, succeeded, snapshot FROM market_feed WHERE id").Scan(&result.LastAttempt, &succeeded, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		return result, nil
	}
	if err != nil {
		return result, err
	}
	result.Status = "UNAVAILABLE"
	if raw == nil {
		return result, nil
	}
	if err := json.Unmarshal(raw, &result.Snapshot); err != nil {
		return result, err
	}
	result.Status = "STALE"
	if succeeded && time.Since(result.Snapshot.ObservedAt) <= market.MaxAge {
		result.Status = "CURRENT"
	}
	return result, nil
}

func (s Store) Feed(ctx context.Context) (Feed, error) {
	result, err := s.LatestFeed(ctx)
	if err != nil || result.Snapshot == nil {
		return result, err
	}
	// Select chart points using the narrow history index before loading JSON payloads.
	// Keep individual recent observations and compact older history.
	rows, err := s.DB.QueryContext(ctx, `WITH samples AS (
  SELECT event_time AS at,sequence,
    CASE WHEN event_time >= now()-interval '1 hour' THEN event_time
      ELSE date_bin('5 minutes',event_time,timestamptz '2000-01-01') END AS bucket
  FROM market_events WHERE source='dex' AND kind='pool.snapshot' AND event_time BETWEEN now()-interval '24 hours' AND now()
    AND payload->>'priceUsd' IS NOT NULL),
  points AS MATERIALIZED (SELECT DISTINCT ON (bucket) at,sequence FROM samples ORDER BY bucket,at DESC,sequence DESC)
  SELECT points.at,(SELECT e.payload->>'priceUsd' FROM market_events e WHERE e.sequence=points.sequence)
  FROM points ORDER BY points.at`)
	if err != nil {
		return result, err
	}
	defer rows.Close()
	for rows.Next() {
		var point PricePoint
		if err = rows.Scan(&point.At, &point.Price); err != nil {
			return result, err
		}
		result.History = append(result.History, point)
	}
	return result, rows.Err()
}
