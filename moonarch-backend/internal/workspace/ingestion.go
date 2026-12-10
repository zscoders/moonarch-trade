package workspace

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"math/rand/v2"
	"slices"
	"time"

	"moonarch-backend/internal/market"
)

type checkpoint struct {
	Revision int64
	Cursor   market.Cursor
}

func (s Store) checkpoint(ctx context.Context, name string) (checkpoint, error) {
	var cp checkpoint
	var raw []byte
	err := s.DB.QueryRowContext(ctx, "SELECT revision,checkpoint FROM ingestion_sources WHERE source=$1", name).Scan(&cp.Revision, &raw)
	if err == nil {
		err = json.Unmarshal(raw, &cp.Cursor)
	}
	return cp, err
}

func recordSnapshot(ctx context.Context, tx *sql.Tx, at time.Time, snapshot *market.Snapshot) (bool, error) {
	var raw []byte
	if snapshot != nil {
		var err error
		raw, err = json.Marshal(snapshot)
		if err != nil {
			return false, err
		}
	}
	var changed bool
	err := tx.QueryRowContext(ctx, `SELECT $1::jsonb IS NOT NULL AND
		((SELECT snapshot - 'observedAt' FROM market_feed WHERE id) IS DISTINCT FROM ($1::jsonb - 'observedAt'))`, raw).Scan(&changed)
	if err != nil {
		return false, err
	}
	res, err := tx.ExecContext(ctx, `INSERT INTO market_feed(last_attempt,succeeded,snapshot) VALUES ($1,$2,$3)
		ON CONFLICT(id) DO UPDATE SET last_attempt=excluded.last_attempt,succeeded=excluded.succeeded,
		snapshot=COALESCE(excluded.snapshot,market_feed.snapshot) WHERE excluded.last_attempt >= market_feed.last_attempt`, at, snapshot != nil, raw)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return changed && n != 0, err
}

func (s Store) commit(ctx context.Context, name string, cp checkpoint, at time.Time, b market.Batch, readErr error) error {
	cursor := b.Cursor
	status := b.Status
	if status == "" {
		status = "OK"
	}
	if readErr != nil {
		// Discovery commits healthy listings even when another listing fails.
		// Its reader advances the PumpSwap page only after enriching that pair of pages.
		if name != "discovery" {
			cursor = cp.Cursor
		}
		if b.Status != "PARTIAL" {
			status = market.IssueCode(readErr)
		}
	}
	raw, err := json.Marshal(cursor)
	if err != nil {
		return err
	}
	// The live transaction and quote feeds publish their entire checkpoint and
	// ordered batch in a single PostgreSQL statement. The source-row lock
	// rechecks the revision if a second poller reaches this statement first.
	if name == "solana" || name == "jupiter" {
		events, err := marshalEvents(name, b.Events)
		if err != nil {
			return err
		}
		_, err = s.DB.ExecContext(ctx, `WITH guard AS MATERIALIZED (SELECT pg_advisory_xact_lock(64721,1)),
		 claimed AS MATERIALIZED (SELECT s.source FROM guard CROSS JOIN ingestion_sources s
		  WHERE s.source=$1 AND s.revision=$2 FOR UPDATE OF s),
		 added AS (INSERT INTO market_events(source,event_key,kind,observed_at,event_time,payload)
		  SELECT claimed.source,e->>'key',e->>'kind',$3,(e->>'eventTime')::timestamptz,e->'payload'
		  FROM claimed CROSS JOIN jsonb_array_elements($6::jsonb) WITH ORDINALITY input(e,ord)
		  ORDER BY ord ON CONFLICT(source,event_key) DO NOTHING RETURNING 1)
		 UPDATE ingestion_sources s SET last_attempt=$3,status=$4,checkpoint=$5,revision=s.revision+1,
		  event_count=s.event_count+(SELECT count(*) FROM added) FROM claimed WHERE s.source=claimed.source`,
			name, cp.Revision, at, status, raw, events)
		return err
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// Serialize the short journal writes so that a visible high-water sequence
	// cannot overtake an uncommitted event from another provider.
	if _, err = tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock(64721, 1)"); err != nil {
		return err
	}
	res, err := tx.ExecContext(ctx, `UPDATE ingestion_sources SET last_attempt=$1,status=$2,checkpoint=$3,
		revision=revision+1 WHERE source=$4 AND revision=$5`, at, status, raw, name, cp.Revision)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil || n == 0 {
		return err
	} // Another worker completed this revision first.
	if name == "dex" {
		changed, err := recordSnapshot(ctx, tx, at, b.Snapshot)
		if err != nil {
			return err
		}
		if !changed {
			b.Events = nil
		}
	}
	if len(b.Events) > 0 {
		events, err := marshalEvents(name, b.Events)
		if err != nil {
			return err
		}
		// Preserve provider order and first-seen payload when duplicate keys
		// occur within a batch. The journal and checkpoint commit together.
		res, err := tx.ExecContext(ctx, `INSERT INTO market_events(source,event_key,kind,observed_at,event_time,payload)
            SELECT $1,e->>'key',e->>'kind',$2,(e->>'eventTime')::timestamptz,e->'payload'
            FROM jsonb_array_elements($3::jsonb) WITH ORDINALITY AS batch(e,ord)
            ORDER BY ord ON CONFLICT(source,event_key) DO NOTHING`, name, at, events)
		if err != nil {
			return err
		}
		added, err := res.RowsAffected()
		if err != nil {
			return err
		}
		if name == "discovery" {
			_, err = tx.ExecContext(ctx, `INSERT INTO discovery_cohorts(discovery,cohort,first_seen_at,admission)
    SELECT m.sequence,coalesce(nullif(e->>'cohort',''),'latest_profiles'),$1,
           jsonb_build_object('pairCreatedAt',e#>'{payload,pairCreatedAt}','liquidityUsd',e#>'{payload,liquidity,usd}')
           || CASE WHEN e->>'cohort' IN ('paper_pumpswap','new_pumpswap','organic_flow','jupiter_trending_5m','jupiter_trending_24h','raydium_catalog','orca_catalog') THEN jsonb_build_object('marketCapUsd',e#>'{payload,marketCap}') ELSE '{}'::jsonb END
           || CASE WHEN e->>'cohort'='organic_flow' THEN coalesce(e->'organicAdmission','{}'::jsonb) ELSE '{}'::jsonb END
           || CASE WHEN e->>'cohort' IN ('jupiter_trending_5m','jupiter_trending_24h') THEN coalesce(e->'trendingAdmission','{}'::jsonb) ELSE '{}'::jsonb END
    FROM jsonb_array_elements($2::jsonb) WITH ORDINALITY AS input(e,ord)
    JOIN market_events m ON m.source='discovery' AND m.event_key=e->>'key'
    WHERE e->>'kind'='pool.discovered' AND m.kind='pool.discovered'
    ORDER BY ord ON CONFLICT DO NOTHING`, at, events)
			if err != nil {
				return err
			}
			// Keep immutable admission evidence and advance only the provider's
			// observation time. A repeat of the same listing cannot trigger a refresh.
			_, err = tx.ExecContext(ctx, `WITH seen AS (
    SELECT e->>'key' AS pool, e->>'cohort' AS cohort,
      max(CASE e->>'cohort'
          WHEN 'organic_flow' THEN (e#>>'{organicAdmission,statsAt}')::timestamptz
          WHEN 'jupiter_trending_24h' THEN least((e#>>'{trendingAdmission,statsAt}')::timestamptz,
                                                 (e#>>'{trendingAdmission,pairAt}')::timestamptz)
          ELSE (e#>>'{trendingAdmission,statsAt}')::timestamptz END) AS observed
    FROM jsonb_array_elements($1::jsonb) e WHERE e->>'cohort' IN ('organic_flow','jupiter_trending_5m','jupiter_trending_24h') GROUP BY 1,2
) UPDATE discovery_cohorts c SET last_flow_observation=seen.observed
  FROM seen JOIN market_events m ON m.source='discovery' AND m.event_key=seen.pool
  WHERE c.discovery=m.sequence AND c.cohort=seen.cohort
    AND seen.observed > coalesce(c.last_flow_observation,'-infinity'::timestamptz)`, events)
			if err != nil {
				return err
			}
		}
		if added > 0 {
			if _, err = tx.ExecContext(ctx, "UPDATE ingestion_sources SET event_count=event_count+$1 WHERE source=$2", added, name); err != nil {
				return err
			}
		}
	}
	return tx.Commit()
}

func marshalEvents(source string, events []market.Event) ([]byte, error) {
	if len(events) == 0 {
		return []byte("[]"), nil
	}
	var encoded []market.Event
	for i, e := range events {
		if len(e.Payload) == 0 {
			return nil, errors.New("market event missing payload")
		}
		// A Solana memo can contain NUL. PostgreSQL jsonb cannot represent
		// that character, but can store the original JSON text losslessly.
		if source == "solana" && bytes.Contains(e.Payload, []byte(`\u0000`)) {
			if !json.Valid(e.Payload) {
				return nil, errors.New("invalid Solana event payload")
			}
			if encoded == nil {
				encoded = slices.Clone(events)
			}
			raw, err := json.Marshal(string(e.Payload))
			if err != nil {
				return nil, err
			}
			encoded[i].Payload = raw
		}
	}
	if encoded != nil {
		return json.Marshal(encoded)
	}
	return json.Marshal(events)
}

func (s Store) pollOnce(ctx context.Context, source market.Source) (string, error) {
	readCtx, cancel := context.WithTimeout(ctx, 24*time.Second)
	defer cancel()
	cp, err := s.checkpoint(readCtx, source.Name)
	if err != nil {
		return "", err
	}
	var b market.Batch
	var readErr error
	if source.Name == "solana" {
		var hydrated market.Cursor
		hydrated, readErr = s.solanaCursor(readCtx, cp.Cursor)
		if readErr == nil {
			cp.Cursor = hydrated
		}
	}
	if readErr == nil {
		b, readErr = source.Read(readCtx, cp.Cursor)
	}
	received := time.Now().UTC()
	writeCtx, stop := context.WithTimeout(ctx, 8*time.Second)
	defer stop()
	if err := s.commit(writeCtx, source.Name, cp, received, b, readErr); err != nil {
		return "", err
	}
	return b.Status, readErr
}

func (s Store) Poll(ctx context.Context, source market.Source) {
	var failures int
	for ctx.Err() == nil {
		status, err := s.pollOnce(ctx, source)
		wait := source.Interval
		wake := source.Wake
		if (err != nil && status != "PARTIAL") || status == "HISTORY_GAP" {
			if ctx.Err() != nil {
				return
			}
			failures = min(failures+1, 4)
			wait = min(wait*time.Duration(1<<failures), 2*time.Minute)
			wait += time.Duration(rand.Int64N(int64(time.Second)))
			wake = nil
			slog.Warn("ingestion poll delayed", "source", source.Name, "status", status, "error", market.IssueCode(err))
		} else {
			failures = 0
			if status == "BACKFILL" {
				wait = time.Second
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		case <-wake:
			// Coalesce stream bursts. At most one HTTP page request per second.
			select {
			case <-ctx.Done():
				return
			case <-time.After(time.Second):
			}
		}
	}
}

type Recorded struct {
	Sequence   int64     `json:"sequence,string"`
	Source     string    `json:"source"`
	ObservedAt time.Time `json:"observedAt"`
	market.Event
}

type Page struct {
	SchemaVersion int        `json:"schemaVersion"`
	Through       int64      `json:"through,string"`
	Next          int64      `json:"next,string"`
	More          bool       `json:"more"`
	Events        []Recorded `json:"events"`
}

var ErrCursor = errors.New("invalid replay bounds")

func (s Store) Replay(ctx context.Context, source string, after int64, through *int64, limit int) (Page, error) {
	p := Page{SchemaVersion: 1, Events: []Recorded{}, Next: after}
	var high int64
	if err := s.DB.QueryRowContext(ctx, "SELECT COALESCE(max(sequence),0) FROM market_events").Scan(&high); err != nil {
		return p, err
	}
	p.Through = high
	if through != nil {
		p.Through = *through
	}
	if after < 0 || p.Through < after || p.Through > high || limit < 1 || limit > 100 {
		return p, ErrCursor
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT sequence,source,observed_at,event_key,kind,event_time,
		CASE WHEN source='solana' AND jsonb_typeof(payload)='string' THEN (payload #>> '{}')::json ELSE payload::json END
		FROM market_events
		WHERE sequence>$1 AND sequence<=$2 AND ($3='' OR source=$3)
		ORDER BY sequence LIMIT $4`, after, p.Through, source, limit+1)
	if err != nil {
		return p, err
	}
	defer rows.Close()
	for rows.Next() {
		if len(p.Events) == limit {
			p.More = true
			break
		}
		var e Recorded
		if err := rows.Scan(&e.Sequence, &e.Source, &e.ObservedAt, &e.Key, &e.Kind, &e.EventTime, &e.Payload); err != nil {
			return p, err
		}
		p.Events = append(p.Events, e)
		p.Next = e.Sequence
	}
	if !p.More {
		p.Next = p.Through
	}
	return p, rows.Err()
}

type SourceState struct {
	Name        string          `json:"source"`
	Status      string          `json:"status"`
	Count       int64           `json:"count"`
	LastAttempt *time.Time      `json:"lastAttempt"`
	Latest      json.RawMessage `json:"latest"`
}

func (s Store) Sources(ctx context.Context) ([]SourceState, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT s.source,s.status,s.event_count,s.last_attempt,
		(SELECT json_build_object('kind',e.kind,'key',e.event_key,'observedAt',e.observed_at,'payload',
		 CASE WHEN e.source='solana' AND jsonb_typeof(e.payload)='string' THEN (e.payload #>> '{}')::json ELSE (e.payload - 'raw')::json END)
		 FROM market_events e WHERE e.sequence=(SELECT max(latest.sequence) FROM market_events latest WHERE latest.source=s.source))
		FROM ingestion_sources s ORDER BY s.source`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []SourceState{}
	for rows.Next() {
		var v SourceState
		var latest []byte
		if err := rows.Scan(&v.Name, &v.Status, &v.Count, &v.LastAttempt, &latest); err != nil {
			return nil, err
		}
		v.Latest = latest
		if v.Status == "OK" && v.LastAttempt != nil && time.Since(*v.LastAttempt) > 2*time.Minute {
			v.Status = "STALE"
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// CatalogMintPage walks known target pools in stable mint order. Discovery
// values only schedule reads; entry always requires a fresh independent screen.
func (s Store) CatalogMintPage(ctx context.Context, after string) ([]string, error) {
	rows, err := s.DB.QueryContext(ctx, `WITH pairs AS (
 SELECT payload#>>'{baseToken,address}' mint,
 CASE WHEN jsonb_typeof(payload->'marketCap')='number' THEN (payload->>'marketCap')::numeric END cap,
 CASE WHEN jsonb_typeof(payload#>'{liquidity,usd}')='number' THEN (payload#>>'{liquidity,usd}')::numeric END depth
 FROM market_events WHERE source='discovery' AND kind='pool.discovered'
 AND payload->>'dexId' IN ('pumpswap','orca')
 ) SELECT DISTINCT mint FROM pairs WHERE mint>$1 AND cap BETWEEN 100000 AND 50000000
 AND depth>=least(100000,greatest(20000,ceil(cap/10))) ORDER BY mint LIMIT 30`, after)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var mints []string
	for rows.Next() {
		var mint string
		if err := rows.Scan(&mint); err != nil {
			return nil, err
		}
		mints = append(mints, mint)
	}
	return mints, rows.Err()
}
