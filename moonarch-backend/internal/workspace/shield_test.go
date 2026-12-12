package workspace

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"reflect"
	"sync"
	"testing"
	"time"

	"moonarch-backend/internal/market"
	"moonarch-backend/internal/paper"
	"moonarch-backend/internal/shield"
)

type captureFunc func(shield.Candidate) shield.Evidence

func (f captureFunc) Capture(_ context.Context, c shield.Candidate) shield.Evidence { return f(c) }

func TestPaperCandidateTurnRetriesOneMiss(t *testing.T) {
	ctx, open := testSchema(t)
	s := Store{DB: open()}
	defer s.DB.Close()
	_, err := s.DB.ExecContext(ctx, `INSERT INTO market_events(source,event_key,kind,observed_at,payload)
 SELECT 'discovery',name,'pool.discovered',now(),jsonb_build_object('baseToken',jsonb_build_object('symbol',name))
 FROM unnest(ARRAY['two misses','one miss','fresh']) name`)
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.DB.ExecContext(ctx, `INSERT INTO token_security_snapshots(id,discovery,previous_id,mint,rule_version,observed_at,evidence,report,sample_eligible)
 OVERRIDING SYSTEM VALUE
 SELECT v.id,e.sequence,v.prev,v.name,$1,now()-v.age,'{}','{}',v.eligible FROM (VALUES
 (1,'two misses',0,interval '12 minutes',true),(2,'two misses',1,interval '7 minutes',false),
 (3,'two misses',2,interval '4 minutes',false),(4,'one miss',0,interval '2 hours',true),
 (5,'one miss',4,interval '2 minutes',false),(6,'fresh',0,interval '10 seconds',true)
 ) v(id,name,prev,age,eligible) JOIN market_events e ON e.event_key=v.name`, shield.Version)
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.DB.ExecContext(ctx, `SELECT setval(pg_get_serial_sequence('token_security_snapshots','id'),6)`)
	if err != nil {
		t.Fatal(err)
	}
	check := func(want string) {
		t.Helper()
		var got string
		worked, err := s.screenOne(ctx, captureFunc(func(c shield.Candidate) shield.Evidence {
			got = c.Pair.BaseToken.Symbol
			return shield.Evidence{DecisionAt: time.Now().UTC()}
		}))
		if err != nil || worked != (want != "") || got != want {
			t.Fatalf("screened %q, want %q, worked %v, err %v", got, want, worked, err)
		}
	}
	_, err = s.DB.ExecContext(ctx, `UPDATE paper_engine SET state='RUNNING',strategy=$1 WHERE mode='PAPER'`, paper.CandidatePolicy)
	if err != nil {
		t.Fatal(err)
	}
	check("") // Expired eligibility, two consecutive misses, and a fresh screen are all ineligible.
	if _, err = s.DB.ExecContext(ctx, `UPDATE token_security_snapshots SET observed_at=now()-interval '10 minutes' WHERE id=4`); err != nil {
		t.Fatal(err)
	}
	check("one miss")
}

func TestVolatileScreenUsesCompletePathsBelowImpactCap(t *testing.T) {
	ctx, open := testSchema(t)
	db := open()
	defer db.Close()
	s := Store{DB: db}
	_, err := db.ExecContext(ctx, `UPDATE paper_engine SET strategy=$1,state='RUNNING' WHERE mode='PAPER'`, paper.CandidatePolicy)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		symbol                          string
		impact, low, high, lastQuantity int
	}{
		{"high-impact", 51, 995000, 1100000, 10},
		{"quantity-changed", 40, 995000, 1080000, 9},
		{"hit-stop", 40, 975000, 1090000, 10},
		{"eligible", 50, 995000, 1008000, 10},
	} {
		var screen int64
		err = db.QueryRowContext(ctx, `WITH pool AS (
 INSERT INTO market_events(source,event_key,kind,observed_at,payload)
 VALUES('discovery',$1,'pool.discovered',now(),jsonb_build_object('baseToken',jsonb_build_object('symbol',$1::text)))
 RETURNING sequence)
 INSERT INTO token_security_snapshots(discovery,previous_id,mint,rule_version,observed_at,evidence,report,sample_eligible)
 SELECT sequence,0,$1,$2,now()-interval '10 minutes','{}',jsonb_build_object('features',
 jsonb_build_object('maxImpactBps',$3::int,'roundTripCostBps',30)),true FROM pool RETURNING id`, tc.symbol, shield.Version, tc.impact).Scan(&screen)
		if err != nil {
			t.Fatal(err)
		}
		_, err = db.ExecContext(ctx, `WITH input AS (
 INSERT INTO research_exit_inputs SELECT id,observed_at,mint,'10' FROM token_security_snapshots WHERE id=$1 RETURNING *)
 INSERT INTO research_exit_quotes(screen_id,tick,observed_at,quantity,issue,quote)
 SELECT screen_id,k,observed_at+k*interval '15 seconds',CASE WHEN k=12 THEN $4::int ELSE 10 END,'',
 jsonb_build_object('order',jsonb_build_object('OtherAmountThreshold',(CASE WHEN k=1 THEN $2::int ELSE $3::int END)::text))
 FROM input CROSS JOIN generate_series(1,12) k`, screen, tc.low, tc.high, tc.lastQuantity)
		if err != nil {
			t.Fatal(err)
		}
	}
	var selected string
	worked, err := s.screenOne(ctx, captureFunc(func(c shield.Candidate) shield.Evidence {
		selected = c.Pair.BaseToken.Symbol
		return shield.Evidence{DecisionAt: time.Now().UTC()}
	}))
	if err != nil || !worked || selected != "eligible" {
		t.Fatalf("selected %q, worked %v, err %v", selected, worked, err)
	}
}

func TestFreshFlowGetsAnAlternatingScreenWithoutStarvingDiscovery(t *testing.T) {
	ctx, open := testSchema(t)
	db := open()
	defer db.Close()
	s := Store{DB: db}
	now := time.Now().UTC()
	events := []market.Event{}
	for _, symbol := range []string{"oldest", "stale", "flow1", "flow2"} {
		pair, err := json.Marshal(shield.Pair{BaseToken: shield.Token{Symbol: symbol}})
		if err != nil {
			t.Fatal(err)
		}
		e := market.Event{Key: symbol, Kind: "pool.discovered", Payload: pair}
		if symbol == "flow2" {
			e.Cohort = "jupiter_trending_5m"
			e.Trending = &market.TrendingAdmission{StatsAt: now.Add(-time.Minute), PairAt: now, Rank: 1}
		} else if symbol != "oldest" {
			at := now.Add(-time.Minute)
			if symbol == "stale" {
				at = now.Add(-6 * time.Minute)
			}
			e.Cohort = "organic_flow"
			e.Organic = &market.OrganicAdmission{StatsAt: at, BuyVolume: 100, BuyOrganicVolume: 70}
		}
		events = append(events, e)
	}
	cp, err := s.checkpoint(ctx, "discovery")
	if err != nil {
		t.Fatal(err)
	}
	if err = s.commit(ctx, "discovery", cp, now, market.Batch{Events: events}, nil); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"flow1", "oldest", "flow2", "stale"} {
		var got string
		ok, err := s.screenOne(ctx, captureFunc(func(c shield.Candidate) shield.Evidence {
			got = c.Pair.BaseToken.Symbol
			return shield.Evidence{DecisionAt: time.Now().UTC()}
		}))
		if err != nil || !ok || got != want {
			t.Fatalf("screen got %q, want %q, err=%v", got, want, err)
		}
	}
}

func TestLaunchGetsEarlyScreenAndKeepsOtherDiscoveryTurns(t *testing.T) {
	ctx, open := testSchema(t)
	db := open()
	defer db.Close()
	s := Store{DB: db}
	now := time.Now().UTC().Truncate(time.Second)
	var events []market.Event
	for _, row := range []struct {
		key, cohort string
		age         time.Duration
	}{
		{"old", "new_pumpswap", time.Hour}, {"queue", "latest_profiles", time.Hour}, {"launch", "new_pumpswap", 7 * time.Minute},
	} {
		b, err := json.Marshal(shield.Pair{DexID: "pumpswap", PairCreatedAt: now.Add(-row.age).UnixMilli(), BaseToken: shield.Token{Symbol: row.key}})
		if err != nil {
			t.Fatal(err)
		}
		events = append(events, market.Event{Kind: "pool.discovered", Key: row.key, Cohort: row.cohort, Payload: b})
	}
	cp, err := s.checkpoint(ctx, "discovery")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.commit(ctx, "discovery", cp, now, market.Batch{Events: events}, nil); err != nil {
		t.Fatal(err)
	}
	screen := func(want string, at time.Time) {
		t.Helper()
		var got string
		ok, err := s.screenOne(ctx, captureFunc(func(c shield.Candidate) shield.Evidence {
			got = c.Pair.BaseToken.Symbol
			return shield.Evidence{DecisionAt: at}
		}))
		if err != nil || !ok || got != want {
			t.Fatalf("got %q, want %q: %v", got, want, err)
		}
	}
	screen("launch", now.Add(-3*time.Minute))
	screen("old", now)
	if _, err := db.ExecContext(ctx, "SELECT setval(pg_get_serial_sequence('token_security_snapshots','id'),8,false)"); err != nil {
		t.Fatal(err)
	}
	screen("queue", now)
	screen("launch", now)
}

func TestDailyMomentumRescreensOnlyAfterBothSourcesAdvance(t *testing.T) {
	ctx, open := testSchema(t)
	db := open()
	defer db.Close()
	s := Store{DB: db}
	now := time.Now().UTC()
	event := market.Event{Key: "pool", Kind: "pool.discovered", Cohort: "jupiter_trending_24h",
		Payload:  json.RawMessage(`{"dexId":"pumpswap","pairAddress":"pool"}`),
		Trending: &market.TrendingAdmission{StatsAt: now.Add(-3 * time.Minute), PairAt: now.Add(-3 * time.Minute)}}
	write := func(at time.Time) {
		t.Helper()
		cp, err := s.checkpoint(ctx, "discovery")
		if err != nil {
			t.Fatal(err)
		}
		if err := s.commit(ctx, "discovery", cp, at, market.Batch{Events: []market.Event{event}}, nil); err != nil {
			t.Fatal(err)
		}
	}
	write(now.Add(-3 * time.Minute))
	// Leave the next turn reserved for momentum, with a two-minute-old screen.
	if _, err := db.ExecContext(ctx, "SELECT setval(pg_get_serial_sequence('token_security_snapshots','id'),8,false)"); err != nil {
		t.Fatal(err)
	}
	check := func(want bool, at time.Time) {
		t.Helper()
		got, err := s.screenOne(ctx, captureFunc(func(c shield.Candidate) shield.Evidence {
			return shield.Evidence{DecisionAt: at}
		}))
		if err != nil || got != want {
			t.Fatalf("screened %v, want %v: %v", got, want, err)
		}
	}
	check(true, now.Add(-2*time.Minute))
	event.Trending.StatsAt = now
	write(now)
	check(false, now)
	event.Trending.PairAt = now
	write(now)
	check(true, now)
	check(false, now)
}

func TestShieldReplayCheckpoint(t *testing.T) {
	ctx, open := testSchema(t)
	db := open()
	s := Store{DB: db}
	at := time.Now().UTC().Add(-time.Minute).Truncate(time.Microsecond)
	var c shield.Candidate
	c.ObservedAt = at
	c.Pair = shield.Pair{ChainID: "solana", DexID: "fixture", PairAddress: market.Pool, BaseToken: shield.Token{Address: shield.USDC, Symbol: "fixture"}, QuoteToken: shield.Token{Address: "So11111111111111111111111111111111111111112"}}
	pair, err := json.Marshal(c.Pair)
	if err != nil {
		t.Fatal(err)
	}
	cp, err := s.checkpoint(ctx, "discovery")
	if err != nil {
		t.Fatal(err)
	}
	if err = s.commit(ctx, "discovery", cp, at, market.Batch{Events: []market.Event{{Key: c.Pair.PairAddress, Kind: "pool.discovered", Payload: pair}}}, nil); err != nil {
		t.Fatal(err)
	}
	e := shield.Evidence{Pair: c.Pair, PairAt: at, DecisionAt: at.Add(time.Second)}
	worked, err := s.screenOne(ctx, captureFunc(func(in shield.Candidate) shield.Evidence { c = in; return e }))
	if !worked || err != nil {
		t.Fatalf("screening %v %v", worked, err)
	}
	first, err := s.Tokens(ctx, 0, nil, nil, 5, "BLOCK")
	if err != nil || len(first.Tokens) != 1 {
		t.Fatalf("first page: %+v %v", first, err)
	}
	id := first.Tokens[0].Snapshot
	// Simultaneous delivery of one generation can publish only one successor.
	e.DecisionAt = e.DecisionAt.Add(time.Second)
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			if err := s.saveScreen(ctx, c, e, id); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if _, err := s.Token(ctx, c.Pair.QuoteToken.Address, id); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal("cross-mint evidence leak", err)
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	db = open()
	defer db.Close()
	s = Store{db}
	var n int
	if err = db.QueryRowContext(ctx, "SELECT count(*) FROM token_security_snapshots").Scan(&n); err != nil || n != 2 {
		t.Fatalf("generations=%d %v", n, err)
	}
	frozen, err := s.Tokens(ctx, 0, &first.Through, &first.DiscoveryThrough, 5, "BLOCK")
	if err != nil || !reflect.DeepEqual(frozen, first) {
		t.Fatal("frozen list changed", err)
	}
	for _, snap := range []int64{id, 0} {
		d, err := s.Token(ctx, c.Pair.BaseToken.Address, snap)
		if err != nil || d.Replay != "VERIFIED" || d.Discovery.Sequence != c.Sequence {
			t.Fatalf("replay after reopening failed: %+v %v", d.Report, err)
		}
	}
	if yes, err := s.screenOne(ctx, captureFunc(func(shield.Candidate) shield.Evidence {
		t.Fatal("reopened worker refetched a fresh generation")
		return e
	})); yes || err != nil {
		t.Fatalf("recovery: %v %v", yes, err)
	}
}

func TestBadDiscoveryDoesNotStarveOtherPools(t *testing.T) {
	ctx, open := testSchema(t)
	db := open()
	defer db.Close()
	s := Store{DB: db}
	at := time.Now().UTC()
	cp, err := s.checkpoint(ctx, "discovery")
	if err != nil {
		t.Fatal(err)
	}
	bad := json.RawMessage(`{"baseToken":{"address":"EPjFWdd5AufqSSqeM2qN1xzybapC8G4wEGGkZwyTDt1v"},"liquidity":{"usd":"invalid"}}`)
	if err = s.commit(ctx, "discovery", cp, at, market.Batch{Events: []market.Event{{Key: "bad", Kind: "pool.discovered", Payload: bad}, {Key: "next", Kind: "pool.discovered", Payload: json.RawMessage(`{}`)}}}, nil); err != nil {
		t.Fatal(err)
	}
	called := 0
	read := captureFunc(func(c shield.Candidate) shield.Evidence { called++; return shield.Evidence{DecisionAt: at} })
	for range 2 {
		if ok, err := s.screenOne(ctx, read); err != nil || !ok {
			t.Fatalf("selection: %v %v", ok, err)
		}
	}
	d, err := s.Token(ctx, shield.USDC, 0)
	if err != nil || d.Replay != "VERIFIED" || !d.Discovery.Invalid || called != 1 || d.Report.Gates[0].Code != "DISCOVERY_INVALID" {
		t.Fatalf("invalid archive handling: %+v %v", d, err)
	}
}

func TestFrozenLifecycleCountsAndQueue(t *testing.T) {
	ctx, open := testSchema(t)
	db := open()
	defer db.Close()
	s := Store{DB: db}
	at := time.Now().UTC().Truncate(time.Microsecond)
	add := func(name string) shield.Candidate {
		t.Helper()
		c := shield.Candidate{ObservedAt: at, Pair: shield.Pair{PairAddress: name, BaseToken: shield.Token{Address: shield.USDC, Symbol: name}}}
		raw, err := json.Marshal(c.Pair)
		if err != nil {
			t.Fatal(err)
		}
		err = db.QueryRowContext(ctx, "INSERT INTO market_events(source,event_key,kind,observed_at,payload) VALUES('discovery',$1,'pool.discovered',$2,$3) RETURNING sequence", name, at, raw).Scan(&c.Sequence)
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	a, b := add("a"), add("b")
	initial, err := s.Tokens(ctx, 0, nil, nil, 1, "PENDING")
	if err != nil || !initial.More || initial.Counts.Scanning != 2 || len(initial.Pending) != 1 || initial.Pending[0].Sequence != a.Sequence {
		t.Fatalf("queue: %+v %v", initial, err)
	}
	if err = s.saveScreen(ctx, b, shield.Evidence{DecisionAt: at}, 0); err != nil {
		t.Fatal(err)
	}
	add("c")
	next, err := s.Tokens(ctx, initial.Next, &initial.Through, &initial.DiscoveryThrough, 1, "PENDING")
	if err != nil || next.More || next.Counts != initial.Counts || len(next.Pending) != 1 || next.Pending[0].Sequence != b.Sequence {
		t.Fatalf("queue changed across pages: %+v %v", next, err)
	}
	current, err := s.Tokens(ctx, 0, nil, nil, 5, "BLOCK")
	if err != nil || current.Counts.Scanning != 2 || current.Counts.Rejected != 1 || len(current.Tokens) != 1 || len(current.Recent) != 1 || current.Recent[0].Snapshot != current.Tokens[0].Snapshot {
		t.Fatalf("counts or feed: %+v %v", current, err)
	}
}

func TestFirstScreenOfNewLaunchUsesNextEvenTurn(t *testing.T) {
	ctx, open := testSchema(t)
	s := Store{DB: open()}
	defer s.DB.Close()
	now := time.Now().UTC()
	add := func(key, cohort string, age time.Duration) {
		t.Helper()
		payload, err := json.Marshal(shield.Pair{DexID: "pumpswap", PairCreatedAt: now.Add(-age).UnixMilli(), BaseToken: shield.Token{Symbol: key}})
		if err != nil {
			t.Fatal(err)
		}
		cp, err := s.checkpoint(ctx, "discovery")
		if err != nil {
			t.Fatal(err)
		}
		err = s.commit(ctx, "discovery", cp, now, market.Batch{Events: []market.Event{{Key: key, Kind: "pool.discovered", Cohort: cohort, Payload: payload}}}, nil)
		if err != nil {
			t.Fatal(err)
		}
	}
	screen := func(want string) {
		t.Helper()
		ok, err := s.screenOne(ctx, captureFunc(func(c shield.Candidate) shield.Evidence {
			if c.Pair.BaseToken.Symbol != want {
				t.Fatalf("screened %q, want %q", c.Pair.BaseToken.Symbol, want)
			}
			return shield.Evidence{DecisionAt: time.Now().UTC()}
		}))
		if err != nil || !ok {
			t.Fatal("screen failed", err)
		}
	}
	add("older", "latest_profiles", time.Hour)
	add("ordinary", "latest_profiles", time.Hour)
	if _, err := s.DB.ExecContext(ctx, "SELECT setval(pg_get_serial_sequence('token_security_snapshots','id'),2,false)"); err != nil {
		t.Fatal(err)
	}
	screen("older")
	add("fresh", "new_pumpswap", 39*time.Second)
	add("other-fresh", "new_pumpswap", 30*time.Second)
	screen("fresh")
	screen("ordinary")
	screen("other-fresh")
}

func TestMomentumWorkerSharesPoolClaimAndPreservesRotation(t *testing.T) {
	ctx, open := testSchema(t)
	s := Store{DB: open()}
	defer s.DB.Close()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	_, err := s.DB.ExecContext(ctx, `INSERT INTO market_events(source,event_key,kind,observed_at,payload)
 SELECT 'discovery',symbol,'pool.discovered',now(),jsonb_build_object('chainId','solana','dexId','pumpswap',
 'baseToken',jsonb_build_object('symbol',symbol,'address',symbol),'marketCap',350000,
 'priceChange',jsonb_build_object('m5',pct),'txns','{"m5":{"buys":10,"sells":5}}'::jsonb)
 FROM (VALUES ('quiet',-2),('rising',8)) x(symbol,pct)`)
	check(err)
	read := captureFunc(func(c shield.Candidate) shield.Evidence { return shield.Evidence{DecisionAt: time.Now().UTC()} })
	_, err = s.DB.ExecContext(ctx, "UPDATE paper_engine SET state='PAUSED' WHERE mode='PAPER_BLITZ_24H' OR mode IN "+agentModes)
	check(err)
	if worked, err := s.screenNext(ctx, read, momentumScan); err != nil || worked {
		t.Fatalf("no active slot: worked=%v error=%v", worked, err)
	}
	_, err = s.DB.ExecContext(ctx, "UPDATE paper_engine SET state='RUNNING' WHERE mode='PAPER_V2_BLITZ'")
	check(err)
	started := make(chan string, 1)
	release := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		_, err := s.screenNext(ctx, captureFunc(func(c shield.Candidate) shield.Evidence {
			started <- c.Pair.BaseToken.Symbol
			select {
			case <-release:
			case <-ctx.Done():
			}
			return shield.Evidence{DecisionAt: time.Now().UTC()}
		}), momentumScan)
		done <- err
	}()
	select {
	case sym := <-started:
		if sym != "rising" {
			close(release)
			t.Fatal(sym)
		}
	case err := <-done:
		t.Fatalf("momentum candidate not captured: %v", err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	other, err := s.screenNext(ctx, read, momentumScan)
	var baseline string
	worked, baseErr := s.screenOne(ctx, captureFunc(func(c shield.Candidate) shield.Evidence {
		baseline = c.Pair.BaseToken.Symbol
		return shield.Evidence{DecisionAt: time.Now().UTC()}
	}))
	close(release)
	check(<-done)
	if err != nil || other || baseErr != nil || !worked || baseline != "quiet" {
		t.Fatalf("worker overlap: %v %v, rotation %s %v", other, err, baseline, baseErr)
	}
	var turn, extra int
	check(s.DB.QueryRowContext(ctx, rotationTurn).Scan(&turn))
	check(s.DB.QueryRowContext(ctx, "SELECT count(*) FROM token_security_snapshots WHERE momentum_scan").Scan(&extra))
	if turn != 1 || extra != 1 {
		t.Fatalf("rotation turn %d and momentum screens %d", turn, extra)
	}
}

func TestQueueWorkersScreenDistinctPoolsWhileFreshCaptureWaits(t *testing.T) {
	ctx, open := testSchema(t)
	s := Store{DB: open()}
	defer s.DB.Close()
	_, err := s.DB.ExecContext(ctx, `INSERT INTO market_events(source,event_key,kind,observed_at,payload)
 SELECT 'discovery',name,'pool.discovered',now()-age,jsonb_build_object(
 'dexId',dex,'baseToken',jsonb_build_object('address',mint,'symbol',name))
 FROM (VALUES ('old','old','raydium',interval '1 day'),('alias','fresh','orca',interval '1 hour'),
 ('next','next','raydium',interval '10 minutes'),('fresh','fresh','pumpswap',interval '30 seconds')) q(name,mint,dex,age) ORDER BY age DESC`)
	if err != nil {
		t.Fatal(err)
	}
	started := make(chan string, 1)
	release := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		_, err := s.screenNext(ctx, captureFunc(func(c shield.Candidate) shield.Evidence {
			started <- c.Pair.BaseToken.Symbol
			select {
			case <-release:
			case <-ctx.Done():
			}
			return shield.Evidence{DecisionAt: time.Now().UTC()}
		}), freshScan)
		done <- err
	}()
	defer func() {
		close(release)
		if err := <-done; err != nil {
			t.Error(err)
		}
	}()
	select {
	case name := <-started:
		if name != "fresh" {
			t.Fatal("first fresh candidate", name)
		}
	case err := <-done:
		done <- err
		t.Fatal("fresh worker returned before capture", err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	var names []string
	read := captureFunc(func(c shield.Candidate) shield.Evidence {
		names = append(names, c.Pair.BaseToken.Symbol)
		return shield.Evidence{DecisionAt: time.Now().UTC()}
	})
	for _, tc := range []struct {
		lane scanLane
		work bool
	}{
		{freshScan, false},   // another replica cannot multiply the same lane
		{backlogScan, true},  // oldest pool is independent of the blocked fresh capture
		{backlogScan, true},  // skip the alias of the busy mint and keep draining
		{backlogScan, false}, // only the busy mint remains
	} {
		if ok, err := s.screenNext(ctx, read, tc.lane); err != nil || ok != tc.work {
			t.Fatalf("lane %d worked=%v error=%v", tc.lane, ok, err)
		}
	}
	if len(names) != 2 || names[0] != "old" || names[1] != "next" {
		t.Fatal("backlog captures", names)
	}
	var turn int
	if err := s.DB.QueryRowContext(ctx, rotationTurn).Scan(&turn); err != nil || turn != 0 {
		t.Fatalf("queue capture advanced ordinary rotation: turn=%d error=%v", turn, err)
	}
}

func TestFreshQueueDrainsBacklogAndPausesAfterRateLimit(t *testing.T) {
	ctx, open := testSchema(t)
	s := Store{DB: open()}
	defer s.DB.Close()
	_, err := s.DB.ExecContext(ctx, `INSERT INTO market_events(source,event_key,kind,observed_at,payload)
 SELECT 'discovery',name,'pool.discovered',now()-interval '1 day',
 jsonb_build_object('baseToken',jsonb_build_object('symbol',name,'address',name))
 FROM (VALUES ('one'),('two')) q(name)`)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	read := captureFunc(func(c shield.Candidate) shield.Evidence {
		names = append(names, c.Pair.BaseToken.Symbol)
		return shield.Evidence{DecisionAt: time.Now().UTC(), Issues: map[string]string{"holderScan": "RATE_LIMITED"}}
	})
	if ok, err := s.screenNext(ctx, read, freshScan); err != nil || !ok {
		t.Fatal("fresh worker did not take backlog", ok, err)
	}
	for _, lane := range []scanLane{freshScan, backlogScan} {
		if ok, err := s.screenNext(ctx, read, lane); err != nil || ok {
			t.Fatal("worker continued during provider backoff", lane, ok, err)
		}
	}
	if _, err := s.DB.ExecContext(ctx, `UPDATE token_security_snapshots SET observed_at=now()-interval '61 seconds'`); err != nil {
		t.Fatal(err)
	}
	if ok, err := s.screenNext(ctx, read, backlogScan); err != nil || !ok {
		t.Fatal("backlog did not resume", ok, err)
	}
	if len(names) != 2 || names[0] != "one" || names[1] != "two" {
		t.Fatal("unexpected captures", names)
	}
}

func TestQueuePrioritizesRecentSupportedPoolsAndReportsPreflight(t *testing.T) {
	ctx, open := testSchema(t)
	s := Store{DB: open()}
	defer s.DB.Close()
	_, err := s.DB.ExecContext(ctx, `INSERT INTO market_events(source,event_key,kind,observed_at,payload)
 SELECT 'discovery',name,'pool.discovered',now()-age,jsonb_build_object('dexId',dex,'baseToken',jsonb_build_object('address',name,'symbol',name))
 FROM (VALUES ('unsupported','raydium',interval '3 days'),('supported-old','pumpswap',interval '2 days'),('supported-new','orca',interval '10 minutes')) q(name,dex,age) ORDER BY age DESC`)
	if err != nil {
		t.Fatal(err)
	}
	// The telemetry window is based on the database clock, which may differ
	// slightly from the host clock when PostgreSQL runs in a VM.
	var observed time.Time
	if err := s.DB.QueryRowContext(ctx, "SELECT clock_timestamp()").Scan(&observed); err != nil {
		t.Fatal(err)
	}
	names := []string{}
	reader := captureFunc(func(c shield.Candidate) shield.Evidence {
		names = append(names, c.Pair.BaseToken.Symbol)
		return shield.Evidence{DecisionAt: observed, Issues: map[string]string{"preflight": "LOW_LIQUIDITY"}}
	})
	for _, lane := range []scanLane{backlogScan, freshScan, backlogScan} {
		if worked, err := s.screenNext(ctx, reader, lane); err != nil || !worked {
			t.Fatalf("lane=%d worked=%v err=%v", lane, worked, err)
		}
	}
	if !reflect.DeepEqual(names, []string{"supported-new", "supported-old", "unsupported"}) {
		t.Fatal(names)
	}
	activity, err := s.ScreeningActivity(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if activity.Screens15m != 3 || activity.Preflight15m != 3 || activity.QueueChecks15m != 3 {
		t.Fatalf("missing queue telemetry: %+v", activity)
	}
	for _, r := range activity.Recent {
		if !r.QueueScan || r.PreflightReason != "LOW_LIQUIDITY" {
			t.Fatalf("missing preflight reason: %+v", r)
		}
	}
}

func TestBlitz24MomentumScanUsesEitherSignalUntilExpiry(t *testing.T) {
	ctx, open := testSchema(t)
	s := Store{DB: open()}
	defer s.DB.Close()
	exec := func(query string) {
		t.Helper()
		if _, err := s.DB.ExecContext(ctx, query); err != nil {
			t.Fatal(err)
		}
	}
	exec("UPDATE paper_engine SET state='PAUSED' WHERE mode IN " + agentModes)
	exec("UPDATE paper_engine SET state='RUNNING' WHERE mode='PAPER_BLITZ_24H'")
	exec(`INSERT INTO market_events(source,event_key,kind,observed_at,payload)
 SELECT 'discovery',symbol,'pool.discovered',now(),jsonb_build_object('chainId','solana','dexId','pumpswap',
 'baseToken',jsonb_build_object('symbol',symbol,'address',symbol),'marketCap',350000,
 'priceChange',jsonb_build_object('m5',pct),'txns',jsonb_build_object('m5',jsonb_build_object('buys',buys,'sells',5)))
 FROM (VALUES ('expired',-2,10),('pressure',-2,8),('rising',8,1),('quiet',-2,1)) x(symbol,pct,buys)`)
	scan := func(want string) {
		t.Helper()
		var got string
		ok, err := s.screenNext(ctx, captureFunc(func(c shield.Candidate) shield.Evidence {
			got = c.Pair.BaseToken.Symbol
			return shield.Evidence{DecisionAt: time.Now().UTC(), Issues: map[string]string{"quotes": "RATE_LIMITED"}}
		}), momentumScan)
		if err != nil || ok != (want != "") || got != want {
			t.Fatalf("wanted %q got %q: %v", want, got, err)
		}
	}
	exec("UPDATE jupiter_budget SET retry_at=now()+interval '10 seconds'")
	scan("")
	exec("UPDATE jupiter_budget SET retry_at=now()")
	scan("rising")
	scan("pressure")
	exec("UPDATE paper_agent_v2 SET started_at=now()-interval '25 hours' WHERE session_id IN (SELECT session_id FROM paper_engine WHERE mode='PAPER_BLITZ_24H')")
	scan("")
}
