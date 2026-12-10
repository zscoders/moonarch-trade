package workspace

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"net/url"
	"os"
	"strconv"
	"testing"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
	"moonarch-backend/internal/market"
)

// Each run uses its own schema even when multiple test jobs share a test database.
func testSchema(t *testing.T) (context.Context, func() *sql.DB) {
	t.Helper()
	dsn := os.Getenv("MOONARCH_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("set MOONARCH_TEST_DATABASE_URL to run PostgreSQL integration tests")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	root, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { root.Close() })
	buf := make([]byte, 8)
	if _, err = rand.Read(buf); err != nil {
		t.Fatal(err)
	}
	schema := "foundation_test_" + hex.EncodeToString(buf)
	if _, err = root.ExecContext(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := root.Exec("DROP SCHEMA " + schema + " CASCADE"); err != nil {
			t.Error(err)
		}
	})
	u, err := url.Parse(dsn)
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	open := func() *sql.DB {
		db, err := sql.Open("pgx", u.String())
		if err != nil {
			t.Fatal(err)
		}
		if err := Migrate(ctx, db); err != nil {
			db.Close()
			t.Fatal(err)
		}
		return db
	}
	return ctx, open
}

func TestFoundationRecovery(t *testing.T) {
	ctx, open := testSchema(t)
	db := open()
	s := Store{db}
	paper, err := s.Session(ctx, "PAPER")
	if err != nil {
		t.Fatal(err)
	}
	shadow, err := s.Session(ctx, "SHADOW")
	if err != nil {
		t.Fatal(err)
	}
	if paper.ID == shadow.ID || paper.SigningAllowed || shadow.SigningAllowed || shadow.Active == nil || *shadow.Active != "8.00" || paper.Active == nil || *paper.Active != "8.00" {
		t.Fatal("session isolation failed")
	}
	if _, err = db.ExecContext(ctx, "INSERT INTO workspace_sessions(mode) VALUES ('LIVE')"); err == nil {
		t.Fatal("LIVE mode persisted")
	}
	at := time.Now().UTC().Truncate(time.Millisecond)
	read := func(want string) Feed {
		feed, err := s.Feed(ctx)
		if err != nil || feed.Status != want {
			t.Fatalf("feed: %v %v, want %s", feed, err, want)
		}
		return feed
	}
	record := func(ctx context.Context, at time.Time, snap *market.Snapshot) error {
		cp, err := s.checkpoint(ctx, "dex")
		if err != nil {
			return err
		}
		b := market.Batch{Snapshot: snap}
		if snap != nil {
			raw, _ := json.Marshal(snap)
			b.Events = []market.Event{{Key: at.String(), Kind: "pool.snapshot", Payload: raw}}
		}
		var readErr error
		if snap == nil {
			readErr = market.Issue("UNAVAILABLE")
		}
		return s.commit(ctx, "dex", cp, at, b, readErr)
	}
	read("STARTING")
	if err = record(ctx, at, nil); err != nil {
		t.Fatal(err)
	}
	read("UNAVAILABLE")
	if err = record(ctx, at.Add(time.Second), &market.Snapshot{PriceUSD: "12.34", ObservedAt: at}); err != nil {
		t.Fatal(err)
	}
	read("CURRENT")
	if err = record(ctx, at, nil); err != nil {
		t.Fatal(err)
	}
	read("CURRENT")
	if err = record(ctx, at.Add(2*time.Second), nil); err != nil {
		t.Fatal(err)
	}
	db.Close()
	db = open()
	defer db.Close()
	s.DB = db
	got, err := s.Session(ctx, "PAPER")
	if err != nil || got.ID != paper.ID {
		t.Fatal("session did not survive reopening")
	}
	if snap := read("STALE").Snapshot; snap == nil || snap.PriceUSD != "12.34" {
		t.Fatal("last good snapshot lost")
	}
	if err = record(ctx, at.Add(3*time.Second), &market.Snapshot{PriceUSD: "12.34", ObservedAt: at.Add(-market.MaxAge - time.Second)}); err != nil {
		t.Fatal(err)
	}
	read("STALE")
}

func TestSolanaMemoSurvivesCheckpointAndReplay(t *testing.T) {
	ctx, open := testSchema(t)
	db := open()
	defer db.Close()
	store := Store{db}
	batch := market.Batch{Cursor: market.Cursor{Head: "latest"}, Events: []market.Event{
		{Kind: "pool.transaction", Key: "ordinary", Payload: json.RawMessage(`{"transaction":{"memo":"ordinary"}}`)},
		{Kind: "pool.transaction", Key: "escaped", Payload: json.RawMessage(`{"transaction":{"memo":"literal \\u0000"}}`)},
		{Kind: "pool.transaction", Key: "latest", Payload: json.RawMessage(`{"transaction":{"memo":"a\u0000b"}}`)},
	}}
	for range 2 {
		cp, err := store.checkpoint(ctx, "solana")
		if err != nil {
			t.Fatal(err)
		}
		if err := store.commit(ctx, "solana", cp, time.Now(), batch, nil); err != nil {
			t.Fatal(err)
		}
	}
	cp, err := store.checkpoint(ctx, "solana")
	if err != nil || cp.Cursor != batch.Cursor {
		t.Fatalf("checkpoint did not advance: %v", err)
	}
	page, err := store.Replay(ctx, "solana", 0, nil, 3)
	if err != nil || len(page.Events) != 3 {
		t.Fatalf("replay: %v, count %d", err, len(page.Events))
	}
	var tx struct{ Transaction struct{ Memo string } }
	for i, want := range []string{"ordinary", `literal \u0000`, "a\x00b"} {
		if json.Unmarshal(page.Events[i].Payload, &tx) != nil || tx.Transaction.Memo != want {
			t.Fatalf("incorrect memo at event %d", i)
		}
	}
	sources, err := store.Sources(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range sources {
		if s.Name != "solana" {
			continue
		}
		var latest struct {
			Payload struct{ Transaction struct{ Memo string } }
		}
		if s.Count != 3 || json.Unmarshal(s.Latest, &latest) != nil || latest.Payload.Transaction.Memo != "a\x00b" {
			t.Fatal("latest observation or deduplication failed")
		}
		return
	}
	t.Fatal("missing Solana source")
}

func TestDurableReplayAndIdempotency(t *testing.T) {
	ctx, open := testSchema(t)
	db := open()
	store := Store{db}
	at := time.Now().UTC()
	put := func(name string, cp checkpoint, b market.Batch) {
		t.Helper()
		if err := store.commit(ctx, name, cp, at, b, nil); err != nil {
			t.Fatal(err)
		}
	}
	cp := func(name string) checkpoint {
		t.Helper()
		c, e := store.checkpoint(ctx, name)
		if e != nil {
			t.Fatal(e)
		}
		return c
	}
	ev := func(key string) market.Event {
		return market.Event{Kind: "pool.transaction", Key: key, Payload: json.RawMessage(`{"slot":5}`)}
	}
	b := market.Batch{Cursor: market.Cursor{Head: "old", Target: "target", Before: "boundary"}, Events: []market.Event{ev("one"), ev("one"), ev("two")}, Status: "BACKFILL"}
	original := cp("solana")
	errs := make(chan error, 2)
	for range 2 {
		go func() { errs <- store.commit(ctx, "solana", original, at, b, nil) }()
	}
	for range 2 {
		if err := <-errs; err != nil {
			t.Fatal(err)
		}
	}
	put("solana", cp("solana"), b)
	put("jupiter", cp("jupiter"), market.Batch{Events: []market.Event{ev("one")}})
	frozen, err := store.Replay(ctx, "", 0, nil, 1)
	if err != nil || len(frozen.Events) != 1 || !frozen.More || frozen.Events[0].Key != "one" {
		t.Fatal(frozen, err)
	}
	db.Close()
	db = open()
	defer db.Close()
	store.DB = db
	saved := cp("solana")
	if saved.Cursor != b.Cursor {
		t.Fatal("lost backfill cursor")
	}
	bad := market.Batch{Cursor: market.Cursor{Head: "skipped"}, Events: []market.Event{ev("uncommitted"), {Key: "invalid", Kind: "bad", Payload: json.RawMessage("invalid")}}}
	if err := store.commit(ctx, "solana", saved, at, bad, nil); err == nil || cp("solana") != saved {
		t.Fatal("failed write advanced checkpoint")
	}
	put("solana", saved, market.Batch{Cursor: market.Cursor{Head: "target"}, Events: []market.Event{ev("three")}})
	rest, err := store.Replay(ctx, "", frozen.Next, &frozen.Through, 100)
	if err != nil || rest.More || len(rest.Events) != 2 || rest.Events[0].Key != "two" || rest.Events[1].Source != "jupiter" {
		t.Fatal("snapshot shifted", rest, err)
	}
	again, err := store.Replay(ctx, "", 0, &frozen.Through, 100)
	if err != nil || len(again.Events) != 3 || again.Events[0].Sequence != frozen.Events[0].Sequence {
		t.Fatal("unstable replay", err)
	}
	all, err := store.Replay(ctx, "solana", 0, nil, 100)
	if err != nil || len(all.Events) != 3 || all.Events[2].Key != "three" {
		t.Fatal("dedupe/filter/rollback failure", all, err)
	}
	states, err := store.Sources(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range states {
		if s.Name == "solana" && s.Count != 3 {
			t.Fatal("duplicate affected counts", s)
		}
	}
}

func TestDiscoveryCohortsShareOneImmutablePool(t *testing.T) {
	ctx, open := testSchema(t)
	db := open()
	defer db.Close()
	store := Store{db}
	at := time.Now().UTC().Truncate(time.Microsecond)
	write := func(at time.Time, events ...market.Event) {
		t.Helper()
		cp, err := store.checkpoint(ctx, "discovery")
		if err != nil {
			t.Fatal(err)
		}
		if err = store.commit(ctx, "discovery", cp, at, market.Batch{Events: events}, nil); err != nil {
			t.Fatal(err)
		}
	}
	pool := market.Event{Key: "pool", Kind: "pool.discovered", Payload: json.RawMessage(`{"liquidity":{"usd":1}}`)}
	write(at, pool)
	pool.Cohort = "mature_liquid"
	pool.Payload = json.RawMessage(`{"liquidity":{"usd":1000001}}`)
	write(at.Add(time.Minute), pool, pool)
	pool.Payload = json.RawMessage(`{"liquidity":{"usd":9999999}}`)
	write(at.Add(2*time.Minute), pool)
	pool.Cohort = "paper_pumpswap"
	pool.Payload = json.RawMessage(`{"marketCap":250000,"liquidity":{"usd":150000}}`)
	write(at.Add(3*time.Minute), pool, pool)
	pool.Cohort = "organic_flow"
	pool.Organic = &market.OrganicAdmission{StatsAt: at, BuyVolume: 100, BuyOrganicVolume: 60}
	write(at.Add(4*time.Minute), pool, pool)
	pool.Organic.BuyOrganicVolume = 80
	pool.Organic.StatsAt = at.Add(5 * time.Minute)
	write(at.Add(5*time.Minute), pool)
	pool.Organic.StatsAt = at
	write(at.Add(6*time.Minute), pool)
	pool.Cohort = "jupiter_trending_5m"
	pool.Organic = nil
	pool.Trending = &market.TrendingAdmission{Rank: 9, StatsAt: at.Add(7 * time.Minute), PairAt: at.Add(7 * time.Minute), MarketCap: 106000, PriceChange: 8.5, Buys: 12, Sells: 6}
	write(at.Add(7*time.Minute), pool, pool)
	pool.Trending.Rank = 1
	pool.Trending.StatsAt = at.Add(8 * time.Minute)
	write(at.Add(8*time.Minute), pool)
	var pools, cohorts, profiles, mature, paper, organic, trending int
	var admission time.Time
	err := db.QueryRowContext(ctx, `SELECT count(distinct m.sequence),count(*),
 count(*) FILTER(WHERE c.cohort='latest_profiles' AND c.admission->>'liquidityUsd'='1'),
 count(*) FILTER(WHERE c.cohort='mature_liquid' AND c.admission->>'liquidityUsd'='1000001'),
 count(*) FILTER(WHERE c.cohort='paper_pumpswap' AND c.admission->>'marketCapUsd'='250000'),
 count(*) FILTER(WHERE c.cohort='organic_flow' AND c.admission->>'buyOrganicVolume1h'='60' AND c.admission->>'buyVolume1h'='100'
  AND c.last_flow_observation=c.first_seen_at+interval '1 minute'),
 count(*) FILTER(WHERE c.cohort='jupiter_trending_5m' AND c.admission->>'trendingRank'='9' AND c.admission->>'jupiterChange5mPct'='8.5'
  AND (c.admission->>'statsAt')::timestamptz=c.first_seen_at AND c.last_flow_observation=c.first_seen_at+interval '1 minute'),
 max(first_seen_at) FROM market_events m JOIN discovery_cohorts c ON c.discovery=m.sequence
 WHERE m.event_key='pool' AND m.payload#>>'{liquidity,usd}'='1'`).Scan(&pools, &cohorts, &profiles, &mature, &paper, &organic, &trending, &admission)
	if err != nil || pools != 1 || cohorts != 5 || profiles != 1 || mature != 1 || paper != 1 || organic != 1 || trending != 1 || !admission.Equal(at.Add(7*time.Minute)) {
		t.Fatalf("memberships: %d %d %d %d %d %d %d %v, %v", pools, cohorts, profiles, mature, paper, organic, trending, admission, err)
	}
}

func TestMarketChartKeepsRecentObservations(t *testing.T) {
	ctx, open := testSchema(t)
	db := open()
	defer db.Close()
	s := Store{db}
	provider, err := migrationProvider(db)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := provider.DownTo(ctx, 39); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(5 * time.Minute)
	old := now.Add(-2 * time.Hour)
	recent := now.Add(-10 * time.Minute)
	for i, sample := range []struct {
		at    time.Time
		price string
	}{
		{now.Add(-25 * time.Hour), "1"},
		{old, "2"}, {old.Add(time.Second), "3"},
		{recent, "4"}, {recent.Add(time.Second), "5"}, {recent.Add(time.Second), "6"},
		{now.Add(24 * time.Hour), "7"},
	} {
		if _, err := db.ExecContext(ctx, `INSERT INTO market_events(source,event_key,kind,observed_at,event_time,payload)
		VALUES ('dex',$1,'pool.snapshot',$2,$2,jsonb_build_object('priceUsd',$3::text))`, strconv.Itoa(i), sample.at, sample.price); err != nil {
			t.Fatal(err)
		}
	}
	// A newer observation without a price must not displace a valid bucket point.
	if _, err := db.ExecContext(ctx, `INSERT INTO market_events(source,event_key,kind,observed_at,event_time,payload)
	VALUES ('dex','missing-price','pool.snapshot',$1,$1,'{}'),
	('dex','null-price','pool.snapshot',$1,$1,'{"priceUsd":null}')`, old.Add(2*time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO market_feed(last_attempt,succeeded,snapshot)
	VALUES ($1,true,jsonb_build_object('priceUsd','6','observedAt',$1::timestamptz))`, recent.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	// Upgrading must backfill the same prices, including duplicate-time ordering.
	if err := Migrate(ctx, db); err != nil {
		t.Fatal(err)
	}
	feed, err := s.Feed(ctx)
	if err != nil || len(feed.History) != 3 || feed.History[0].Price != "3" || feed.History[1].Price != "4" || feed.History[2].Price != "6" {
		t.Fatalf("unexpected chart history %+v: %v", feed.History, err)
	}
	update, err := s.LatestFeed(ctx)
	if err != nil || update.Snapshot == nil || update.Snapshot.PriceUSD != "6" || len(update.History) != 0 {
		t.Fatalf("unexpected stream snapshot %+v: %v", update, err)
	}
	// Older API images still write the journal. Their writes must keep the chart current.
	for _, price := range []string{"8", "999"} {
		if _, err := db.ExecContext(ctx, `INSERT INTO market_events(source,event_key,kind,observed_at,event_time,payload)
		VALUES ('dex','after-upgrade','pool.snapshot',$1,$1,jsonb_build_object('priceUsd',$2::text))
		ON CONFLICT(source,event_key) DO NOTHING`, recent.Add(2*time.Second), price); err != nil {
			t.Fatal(err)
		}
	}
	// A busy or locked event journal must not block a chart read.
	journal, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer journal.Rollback()
	if _, err := journal.ExecContext(ctx, "LOCK TABLE market_events IN ACCESS EXCLUSIVE MODE"); err != nil {
		t.Fatal(err)
	}
	bounded, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	feed, err = s.Feed(bounded)
	if err != nil || len(feed.History) != 4 || feed.History[3].Price != "8" {
		t.Fatalf("chart depends on journal or lost first-seen price: %+v, %v", feed.History, err)
	}
}

func TestPaperWatchdogAllowsExitWorkerStartup(t *testing.T) {
	ctx, open := testSchema(t)
	db := open()
	defer db.Close()
	s := Store{db}
	engine := paperSimulator(t, s)
	if _, err := db.ExecContext(ctx, "UPDATE paper_engine SET state='RUNNING',exit_heartbeat=now()-interval '1 minute' WHERE session_id=$1", engine.SessionID); err != nil {
		t.Fatal(err)
	}
	if err := engine.AuditPaper(ctx, true); err != nil {
		t.Fatal(err)
	}
	if err := engine.AuditPaper(ctx, false); err != nil {
		t.Fatal(err)
	}
	session, err := s.Session(ctx, "PAPER")
	if err != nil || session.Status != "RUNNING" || session.EntryAllowed {
		t.Fatalf("startup must keep state but block entries until heartbeat: %+v, %v", session, err)
	}
	if _, err := db.ExecContext(ctx, "UPDATE paper_engine SET recovered_at=now()-interval '13 seconds' WHERE session_id=$1", engine.SessionID); err != nil {
		t.Fatal(err)
	}
	if err := engine.AuditPaper(ctx, false); err != nil {
		t.Fatal(err)
	}
	var state, fault string
	if err := db.QueryRowContext(ctx, "SELECT state,fault FROM paper_engine WHERE session_id=$1", engine.SessionID).Scan(&state, &fault); err != nil {
		t.Fatal(err)
	}
	if state != "PAUSED" || fault != "EXIT_WORKER_OVERDUE" {
		t.Fatalf("missing heartbeat after startup window: %s, %s", state, fault)
	}
}

// paperSimulator binds existing single-account integration fixtures to Paper.
func paperSimulator(t *testing.T, s Store) Simulator {
	t.Helper()
	var id string
	if err := s.DB.QueryRow("SELECT id FROM workspace_sessions WHERE mode='PAPER'").Scan(&id); err != nil {
		t.Fatal(err)
	}
	return Simulator{s, id}
}

func TestSnapshotExportLockDuringScannerUpgrade(t *testing.T) {
	ctx, open := testSchema(t)
	db := open()
	defer db.Close()
	provider, err := migrationProvider(db)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := provider.DownTo(ctx, 37); err != nil {
		t.Fatal(err)
	}
	export, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	defer export.Rollback()
	if _, err := export.ExecContext(ctx, "SELECT id FROM token_security_snapshots LIMIT 1"); err != nil {
		t.Fatal(err)
	}

	// The deploy preflight must be able to see the pending upgrade even while
	// an export has a snapshot open. Running the migration itself would block.
	if pending, err := MigrationsPending(ctx, db); err != nil || !pending {
		t.Fatalf("pending during export = %v, error = %v", pending, err)
	}
	bounded, cancel := context.WithTimeout(ctx, 400*time.Millisecond)
	err = Migrate(bounded, db)
	expired := bounded.Err()
	cancel()
	if err == nil || expired != context.DeadlineExceeded {
		t.Fatalf("expected migration to time out behind export lock: %v (context %v)", err, expired)
	}
	if err := export.Rollback(); err != nil {
		t.Fatal(err)
	}
	if err := Migrate(ctx, db); err != nil {
		t.Fatal(err)
	}
	if pending, err := MigrationsPending(ctx, db); err != nil || pending {
		t.Fatalf("pending after upgrade = %v, error = %v", pending, err)
	}
}
