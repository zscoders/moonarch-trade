package workspace

import (
	"encoding/json"
	"testing"
	"time"

	"moonarch-backend/internal/shield"
)

func TestScreenerSuppressesUnverifiedMomentum(t *testing.T) {
	now := time.Now().UTC()
	raw := []byte(`{"chainId":"solana","dexId":"orca","baseToken":{"address":"mint"},"pairAddress":"pool","marketCap":100000,"priceChange":{"m5":9},"txns":{"m5":{"buys":3,"sells":1}}}`)
	for _, tc := range []struct {
		reason, issue, mint string
		age                 time.Duration
	}{
		{"PAIR_MISMATCH", "", "mint", 0},
		{"DISCOVERY_INVALID", "", "mint", 0},
		{"", "UNAVAILABLE", "mint", 0},
		{"", "", "different", 0},
		{"", "", "mint", 91 * time.Second},
		{"", "", "mint", -time.Nanosecond},
	} {
		at := now.Add(-tc.age)
		pairAt, err := json.Marshal(at)
		if err != nil {
			t.Fatal(err)
		}
		r := ScreeningObservation{Gates: []shield.Gate{{Code: tc.reason}}, AsOf: now, DEX: "orca", Mint: tc.mint, Pool: "pool"}
		if err := r.readMarket(raw, pairAt, tc.issue); err != nil || r.Change5mPct != nil || r.MarketCapUSD != nil || r.watchable(now) {
			t.Fatalf("invalid evidence produced market data: %+v %v", tc, err)
		}
	}
}

func TestScreenerCountsEventsAndRanksLatestFreshPairs(t *testing.T) {
	ctx, open := testSchema(t)
	db := open()
	defer db.Close()
	s := Store{DB: db}
	now := time.Now().UTC()
	discover := func(symbol string) int64 {
		t.Helper()
		var id int64
		if err := db.QueryRowContext(ctx, `INSERT INTO market_events(source,event_key,kind,observed_at,payload)
			VALUES('discovery',$1,'pool.discovered',$2,'{}') RETURNING sequence`, symbol, now.Add(-time.Hour)).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	add := func(discovery, previous int64, symbol string, change float64, cap float64, at time.Time, buys, sells int64) int64 {
		t.Helper()
		p := shield.Pair{ChainID: "solana", DexID: "pumpswap", PairAddress: symbol, BaseToken: shield.Token{Address: symbol, Symbol: symbol}, MarketCap: &cap, PriceChange: map[string]float64{"m5": change}}
		p.Txns = map[string]struct{ Buys, Sells *int64 }{"m5": {&buys, &sells}}
		ev, err := json.Marshal(shield.Evidence{Pair: p, PairAt: at, DecisionAt: at})
		if err != nil {
			t.Fatal(err)
		}
		rep, err := json.Marshal(shield.Report{Pool: symbol, Mint: symbol, Symbol: symbol, DEX: p.DexID, Sequence: discovery, AsOf: at, Verdict: "BLOCK", Gates: []shield.Gate{{Group: "Pool", Status: "UNKNOWN", Code: "POOL_VARIANT", Reason: "Unverified reserve model."}}})
		if err != nil {
			t.Fatal(err)
		}
		var id int64
		if err = db.QueryRowContext(ctx, `INSERT INTO token_security_snapshots(discovery,previous_id,mint,rule_version,observed_at,evidence,report)
			VALUES($1,$2,$3,$4,$5,$6,$7) RETURNING id`, discovery, previous, symbol, shield.Version, at, ev, rep).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	empty, err := s.ScreeningActivity(ctx)
	if err != nil || empty.Through != 0 || empty.Recent == nil || empty.Watchlist == nil {
		t.Fatalf("empty archive: %+v %v", empty, err)
	}
	discover("pending")
	start := now.Add(-time.Minute)
	early := add(discover("early"), 0, "early", 5, 100_000, start, 2, 1)
	slower := add(discover("slow"), 0, "slow", 1, 150_000, start, 2, 1)
	add(discover("below"), 0, "below", 90, 99_999, start, 4, 1)
	add(discover("stale"), 0, "stale", 90, 150_000, now.Add(-6*time.Minute), 4, 1)
	changed := discover("repeat")
	var previous int64
	for range 12 {
		previous = add(changed, previous, "repeat", 99, 200_000, start, 5, 2)
	}
	last := add(changed, previous, "repeat", -1, 200_000, now, 1, 5)
	v, err := s.ScreeningActivity(ctx)
	if err != nil {
		t.Fatal(err)
	}
	cursor, err := s.ScannerCursor(ctx)
	if err != nil || len(v.Discoveries) != 4 || cursor.Screen != last || cursor.Discovery != changed || v.DiscoveryThrough != changed || v.Discoveries[0].Sequence != changed {
		t.Fatalf("stream cursor and discovery snapshot disagree: %+v %+v %v", cursor, v.Discoveries, err)
	}
	if v.Through != last || v.Counts.Scanning != 1 || v.Counts.Rejected != 5 || v.Counts.Candidates != 0 || v.Screens15m != 17 || v.Pools15m != 5 {
		t.Fatalf("inconsistent latest-pool and event counts: %+v", v)
	}
	if len(v.Recent) != 12 || v.Recent[0].Snapshot != last || v.Recent[0].Gates[0].Code != "POOL_VARIANT" || v.Recent[11].Pool != "repeat" {
		t.Fatalf("missing repeat decisions: %+v", v.Recent)
	}
	if len(v.Watchlist) != 2 || v.Watchlist[0].Snapshot != early || v.Watchlist[1].Snapshot != slower || v.Watchlist[0].Verdict != "BLOCK" || v.Watchlist[0].Change1hPct != nil {
		t.Fatalf("watch ranking: %+v", v.Watchlist)
	}
}

func TestScannerSeparatesPaperEntryFromLiveModelSignal(t *testing.T) {
	ctx, open := testSchema(t)
	db := open()
	defer db.Close()
	store := Store{DB: db}
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	_, err := db.ExecContext(ctx, `INSERT INTO research_runs(id,screen_through,quote_through,created_at,report,artifact)
 VALUES ('local-training',0,0,now()-interval '1 hour','{"manifest":{"policy":"AR-S2/micro-candidate-1"}}','{}');
 INSERT INTO paper_model_checkpoints VALUES ('fixed','test','{}','{}');
 INSERT INTO paper_model_activations VALUES(now()-interval '1 hour','fixed')`)
	check(err)
	var id int64
	check(db.QueryRowContext(ctx, `WITH e AS (INSERT INTO market_events(source,event_key,kind,observed_at,payload)
 VALUES ('discovery','m','pool.discovered',now(),'{}') RETURNING sequence)
 INSERT INTO token_security_snapshots(discovery,previous_id,mint,rule_version,observed_at,evidence,report,momentum_scan)
 SELECT sequence,0,'m',$1,now(),'{}','{"mint":"m","verdict":"PASS"}',true FROM e RETURNING id`, shield.Version).Scan(&id))
	_, err = db.ExecContext(ctx, `INSERT INTO paper_checkpoint_predictions VALUES ('fixed',$1,
 jsonb_build_object('mint','m','action','BUY','reason','PAPER_MODEL_TRIAL','recordedAt',now()))`, id)
	check(err)
	_, err = db.ExecContext(ctx, `INSERT INTO research_predictions VALUES ('local-training',$1,'{"mint":"m","action":"WAIT","reason":"RISK_OR_EDGE"}')`, id)
	check(err)
	screen := func() ScreeningObservation {
		t.Helper()
		got, err := store.ScreeningActivity(ctx)
		check(err)
		return got.Recent[0]
	}
	r := screen()
	if !r.MomentumScan || r.PaperReason != "AWAITING_ENTRY" || r.LiveSignal != "WAIT" || r.LiveReason != "RISK_OR_EDGE" {
		t.Fatalf("wrong source of decision: %+v", r)
	}
	_, err = db.ExecContext(ctx, `INSERT INTO paper_decisions(screen_id,session_id,policy,action,reason,score,components,checkpoint_run)
 SELECT $1,session_id,'AR-S2/micro-candidate-1','WAIT','STALE_OR_UNECONOMIC_QUOTE',0,'{}','fixed' FROM paper_engine WHERE mode='PAPER'`, id)
	check(err)
	r = screen()
	if r.PaperAction != "WAIT" || r.PaperReason != "STALE_OR_UNECONOMIC_QUOTE" || r.LiveReason != "RISK_OR_EDGE" {
		t.Fatalf("expected recorded entry check: %+v", r)
	}
}
