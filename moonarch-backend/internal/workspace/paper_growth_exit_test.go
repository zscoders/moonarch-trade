package workspace

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"testing"
	"time"

	"moonarch-backend/internal/market"
	"moonarch-backend/internal/paper"
	"moonarch-backend/internal/shield"
)

func TestGrowthExitRules(t *testing.T) {
	now := time.Now().UTC()
	for _, tc := range []struct {
		name      string
		peak, net int64
		momentum  bool
		age       time.Duration
		want      string
	}{
		{"inside stop", 0, -30_020, true, time.Minute, ""},
		{"stop rounds against executed cost", 0, -30_021, true, time.Minute, "STOP_LOSS"},
		{"first crossing with flow", 0, growthArm, true, time.Minute, ""},
		{"first crossing without flow", 0, growthArm, false, time.Minute, "TAKE_PROFIT"},
		{"same five dollars on next quote", growthArm, growthArm, true, time.Minute, "TRAILING_STOP"},
		{"higher peak with flow", growthArm, 7_500_000, true, time.Minute, ""},
		{"loss of momentum after armed", 7_500_000, 7_100_000, false, time.Minute, "MOMENTUM_FADED"},
		{"trailing boundary", 7_500_000, 6_000_000, true, time.Minute, "TRAILING_STOP"},
		{"gap across armed floor", growthArm, 3_500_000, true, time.Minute, "TRAILING_STOP"},
		{"hard target", 7_500_000, growthTarget, true, time.Minute, "TAKE_PROFIT"},
		{"ninety minute cap", 0, 20_000, true, 90 * time.Minute, "TIME_LIMIT"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := exposure{Profile: exitGrowthProfile, Notional: 1_500_001, BuyFee: paper.Fee, Peak: tc.peak, Opened: now.Add(-tc.age)}
			if got := p.priceExit(tc.net, tc.momentum, now); got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestReturnProfileUsesNetGainOnEntryIncludingFee(t *testing.T) {
	now := time.Now().UTC()
	p := exposure{Notional: 5_003_347, BuyFee: paper.Fee, Profile: exitReturnProfile, Opened: now}
	for _, tc := range []struct {
		net  int64
		age  time.Duration
		want string
	}{
		{2_552_216, time.Minute, ""},
		{2_552_217, time.Minute, "TAKE_PROFIT"},
		{-100_087, time.Minute, "STOP_LOSS"},
		{100_000, 90 * time.Minute, "TIME_LIMIT"},
	} {
		if got := p.priceExit(tc.net, true, now.Add(tc.age)); got != tc.want {
			t.Errorf("net %d, age %v: got %q, want %q", tc.net, tc.age, got, tc.want)
		}
	}
}

func TestAdaptiveExitUsesMarketEvidenceAndReconcilesActualQuote(t *testing.T) {
	const cost int64 = 5_000_000
	const basis = cost + paper.Fee
	for _, tc := range []struct {
		name    string
		cap     int
		age     time.Duration
		lastNet int64
		reason  string
	}{
		{"rising cap to tenfold executable value", 200000, 0, 9 * basis, "TAKE_PROFIT"},
		{"reversal after reaching twice the entry value", 200000, 0, basis * 4 / 5, "TRAILING_STOP"},
		{"cap did not confirm the move", 125000, 0, basis * 51 / 100, "TAKE_PROFIT"},
		{"tenfold market cap with smaller executable return", 1000000, 0, basis * 51 / 100, "MARKET_CAP_TARGET"},
		{"expired market cap", 200000, 2 * time.Minute, basis * 51 / 100, "TAKE_PROFIT"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, open := testSchema(t)
			s := Store{open()}
			defer func() { s.DB.Close() }()
			check := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			id, _ := seedGrowthExit(t, ctx, s, "Adaptive", cost)
			_, err := s.DB.ExecContext(ctx, "UPDATE paper_positions SET exit_profile=$2,entry_cap_usd=100000 WHERE id=$1", id, exitAdaptiveProfile)
			check(err)
			step := func(net int64) {
				t.Helper()
				check(paperSimulator(t, s).exitTick(ctx, CycleQuote{sellMinimum: strconv.FormatInt(cost+2*paper.Fee+net, 10)}))
			}
			step(0) // Reconcile the buy.
			_, err = s.DB.ExecContext(ctx, `INSERT INTO token_security_snapshots(discovery,previous_id,mint,rule_version,observed_at,evidence,report)
 SELECT s.discovery,s.id,s.mint,s.rule_version,now(),
 jsonb_set(jsonb_set(s.evidence,'{pair,marketCap}',to_jsonb($2::int)),'{pairAt}',to_jsonb(now()-$3::int*interval '1 second')),
 jsonb_set(s.report,'{asOf}',to_jsonb(now())) FROM paper_positions p JOIN token_security_snapshots s ON s.id=p.screen_id WHERE p.id=$1`, id, tc.cap, int(tc.age.Seconds()))
			check(err)
			if tc.lastNet != basis*51/100 {
				step(basis * 51 / 100)
				step(basis) // Full-quantity quote at 2× net position value.
				var peak int64
				var state string
				check(s.DB.QueryRowContext(ctx, "SELECT state,peak_net FROM paper_positions WHERE id=$1", id).Scan(&state, &peak))
				if state != "OPEN" || peak != basis {
					t.Fatalf("state=%s peak=%d", state, peak)
				}
				check(s.DB.Close())
				s = Store{open()}
			}
			step(tc.lastNet)
			step(0)
			step(0)
			var reason, state string
			var net, quantity, postings int64
			check(s.DB.QueryRowContext(ctx, `SELECT p.state,p.exit_reason,p.realized,sum(l.token_delta)::bigint,count(*)
 FROM paper_positions p JOIN paper_ledger l ON l.position_id=p.id WHERE p.id=$1 GROUP BY p.id`, id).Scan(&state, &reason, &net, &quantity, &postings))
			if state != "CLOSED" || reason != tc.reason || net != tc.lastNet || quantity != 0 || postings != 2 {
				t.Fatalf("%s %s net=%d residual=%d postings=%d", state, reason, net, quantity, postings)
			}
		})
	}
}

// Start after a simulated AR-S2 entry has been durably recorded. Entry selection
// and market evidence replay have their own tests through the normal entry worker.
func seedGrowthExit(t *testing.T, ctx context.Context, s Store, symbol string, notional int64) (int64, string) {
	t.Helper()
	mint, pool := fixtureKey("mint-"+symbol), fixtureKey("pool-"+symbol)
	pair := shield.Pair{ChainID: "solana", DexID: "pumpswap", PairAddress: pool, BaseToken: shield.Token{Address: mint, Symbol: symbol}, QuoteToken: shield.Token{Address: shield.USDC}, PriceChange: map[string]float64{"m5": 3}}
	buys, sells := int64(5), int64(2)
	pair.Txns = map[string]struct{ Buys, Sells *int64 }{"m5": {&buys, &sells}}
	encode := func(value any) []byte {
		t.Helper()
		b, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	// Keep the pair and report simultaneous at a precision PostgreSQL would round up.
	at := time.Now().UTC().Add(-time.Second).Truncate(time.Microsecond).Add(800 * time.Nanosecond)
	var discovery, screen, id int64
	if err := s.DB.QueryRowContext(ctx, `INSERT INTO market_events(source,event_key,kind,observed_at,payload)
	VALUES('discovery',$1,'pool.discovered',$2,$3) RETURNING sequence`, pool, at, encode(pair)).Scan(&discovery); err != nil {
		t.Fatal(err)
	}
	r := shield.Report{Mint: mint, Pool: pool, Symbol: symbol, DEX: pair.DexID, Sequence: discovery, AsOf: at, Verdict: "PASS", RuleVersion: shield.Version}
	e := shield.Evidence{Pair: pair, PairAt: at, DecisionAt: at}
	if err := s.DB.QueryRowContext(ctx, `INSERT INTO token_security_snapshots(discovery,previous_id,mint,rule_version,observed_at,evidence,report)
	VALUES($1,0,$2,$3,$4,$5,$6) RETURNING id`, discovery, mint, shield.Version, at, encode(e), encode(r)).Scan(&screen); err != nil {
		t.Fatal(err)
	}
	buy, err := (CycleQuote{}).PaperQuote(ctx, shield.USDC, mint, strconv.FormatInt(notional, 10))
	if err != nil {
		t.Fatal(err)
	}
	reverse, err := (CycleQuote{sellMinimum: strconv.FormatInt(notional, 10)}).PaperQuote(ctx, mint, shield.USDC, buy.Order.OtherAmountThreshold)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.DB.QueryRowContext(ctx, `INSERT INTO paper_positions(session_id,screen_id,discovery,mint,symbol,state,quantity,entry_quote,entry_probe,entry_notional,exit_profile)
	SELECT session_id,$1,$2,$3,$4,'BUY_PENDING',$5,$6,$7,$8,$9 FROM paper_engine WHERE mode='PAPER' RETURNING id`, screen, discovery, mint, symbol, buy.Order.OtherAmountThreshold, encode(buy), encode(reverse), notional, exitGrowthProfile).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id, mint
}

func TestGrowthExitPeakAndFullReceiptRecovery(t *testing.T) {
	ctx, open := testSchema(t)
	s := Store{open()}
	defer func() { s.DB.Close() }()
	const cost = int64(1_500_000)
	id, _ := seedGrowthExit(t, ctx, s, "Growth", cost)
	step := func(q Quoter) {
		t.Helper()
		if err := paperSimulator(t, s).exitTick(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	value := func(net int64) CycleQuote {
		return CycleQuote{sellMinimum: strconv.FormatInt(cost+2*paper.Fee+net, 10)}
	}
	step(CycleQuote{})
	step(value(growthArm))
	var peak int64
	var state, reason string
	read := func() {
		t.Helper()
		if err := s.DB.QueryRowContext(ctx, `SELECT peak_net,state,exit_reason FROM paper_positions WHERE id=$1`, id).Scan(&peak, &state, &reason); err != nil {
			t.Fatal(err)
		}
	}
	read()
	if peak != growthArm || state != "OPEN" {
		t.Fatalf("first crossing: %s, peak %d", state, peak)
	}
	if err := s.DB.Close(); err != nil {
		t.Fatal(err)
	}
	s = Store{open()}
	step(value(7_500_000))
	step(value(5_900_000))
	read()
	if peak != 7_500_000 || state != "EXIT_PENDING" || reason != "TRAILING_STOP" {
		t.Fatalf("trailing exit: %s, peak %d, %s", state, peak, reason)
	}
	if err := s.DB.Close(); err != nil {
		t.Fatal(err)
	}
	s = Store{open()}
	step(CycleQuote{})
	step(CycleQuote{})
	read()
	var postings int
	var qty, realized, spent, reserve, fee int64
	err := s.DB.QueryRowContext(ctx, `SELECT count(*),sum(token_delta)::bigint,sum(realized),-min(cash_delta),sum(reserve_delta),sum(fee_delta)
	FROM paper_ledger WHERE position_id=$1`, id).Scan(&postings, &qty, &realized, &spent, &reserve, &fee)
	if err != nil || state != "CLOSED" || postings != 2 || qty != 0 || realized != 5_900_000 || spent != cost || reserve != 1_180_000 || fee != 588_000 {
		t.Fatalf("settlement: %s postings=%d units=%d realized=%d cost=%d reserve=%d fee=%d err=%v", state, postings, qty, realized, spent, reserve, fee, err)
	}
}

type growthProbe func(context.Context, string, string, string) (shield.Quote, error)

func (f growthProbe) PaperQuote(ctx context.Context, in, out, amount string) (shield.Quote, error) {
	return f(ctx, in, out, amount)
}

func TestGrowthExitSlowQuoteDoesNotBlockOtherReceipts(t *testing.T) {
	ctx, open := testSchema(t)
	db := open()
	defer db.Close()
	s := Store{db}
	const cost = int64(500_000)
	var slow string
	for i := range 6 {
		_, mint := seedGrowthExit(t, ctx, s, fmt.Sprint("pool", i), cost)
		if i == 0 {
			slow = mint
		}
	}
	if err := paperSimulator(t, s).exitTick(ctx, CycleQuote{}); err != nil {
		t.Fatal(err)
	}
	started := make(chan struct{})
	release := make(chan struct{})
	done := make(chan struct{})
	probe := growthProbe(func(ctx context.Context, in, out, amount string) (shield.Quote, error) {
		if in == slow {
			close(started)
			select {
			case <-release:
			case <-ctx.Done():
			}
			return shield.Quote{}, market.Issue("NO_ROUTE")
		}
		return (CycleQuote{sellMinimum: strconv.FormatInt(cost+2*paper.Fee+growthTarget, 10)}).PaperQuote(ctx, in, out, amount)
	})
	workerCtx, cancel := context.WithCancel(ctx)
	go func() { defer close(done); paperSimulator(t, s).runExitWorker(workerCtx, probe) }()
	defer func() { cancel(); close(release); <-done }()
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("slow route was not probed")
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		var ready int
		if err := db.QueryRowContext(ctx, `SELECT count(*) FROM paper_positions WHERE state='CLOSED'`).Scan(&ready); err != nil {
			t.Fatal(err)
		}
		if ready == 5 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("slow route blocked five ready exits: %d ready", ready)
		}
		time.Sleep(10 * time.Millisecond)
	}
	var closed, sells int
	if err := db.QueryRowContext(ctx, `SELECT (SELECT count(*) FROM paper_positions WHERE state='CLOSED'), (SELECT count(*) FROM paper_ledger WHERE side='SELL')`).Scan(&closed, &sells); err != nil || closed != 5 || sells != 5 {
		t.Fatalf("independent sales: %d, %d, %v", closed, sells, err)
	}
}

func TestGrowthExitMissingMomentumAndRouteRecovery(t *testing.T) {
	ctx, open := testSchema(t)
	s := Store{open()}
	defer s.DB.Close()
	const cost int64 = 1_000_000
	id, _ := seedGrowthExit(t, ctx, s, "Gap", cost)
	step := func(q Quoter) {
		t.Helper()
		if err := paperSimulator(t, s).exitTick(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	step(CycleQuote{})
	step(CycleQuote{sellMinimum: strconv.FormatInt(cost+2*paper.Fee+growthArm, 10)})
	addScreen := func(stale bool) {
		t.Helper()
		_, err := s.DB.ExecContext(ctx, `INSERT INTO token_security_snapshots(discovery,previous_id,mint,rule_version,observed_at,evidence,report)
 SELECT t.discovery,t.id,t.mint,t.rule_version,now(),
 jsonb_set(t.evidence,'{pairAt}',to_jsonb(now()-CASE WHEN $2 THEN interval '91 seconds' ELSE interval '0 seconds' END)),
 jsonb_set(t.report,'{asOf}',to_jsonb(now()))
 FROM token_security_snapshots t WHERE t.discovery=(SELECT discovery FROM paper_positions WHERE id=$1)
 ORDER BY t.id DESC LIMIT 1`, id, stale)
		if err != nil {
			t.Fatal(err)
		}
	}
	addScreen(true)
	step(CycleQuote{unavailable: true})
	var state, reason, issue string
	var value *int64
	if err := s.DB.QueryRowContext(ctx, `SELECT state,exit_reason,quote_issue,value_units FROM paper_positions WHERE id=$1`, id).Scan(&state, &reason, &issue, &value); err != nil || state != "STRANDED" || reason != "MOMENTUM_FADED" || issue != "NO_ROUTE" || value != nil {
		t.Fatalf("unavailable quote: state=%s reason=%s issue=%s value=%v err=%v", state, reason, issue, value, err)
	}
	addScreen(false)
	if _, err := s.DB.ExecContext(ctx, `UPDATE paper_positions SET next_check=now() WHERE id=$1`, id); err != nil {
		t.Fatal(err)
	}
	step(CycleQuote{sellMinimum: strconv.FormatInt(cost+2*paper.Fee+3_000_000, 10)})
	step(CycleQuote{})
	var realized int64
	if err := s.DB.QueryRowContext(ctx, `SELECT state,exit_reason,realized FROM paper_positions WHERE id=$1`, id).Scan(&state, &reason, &realized); err != nil || state != "CLOSED" || reason != "MOMENTUM_FADED" || realized != 3_000_000 {
		t.Fatalf("recovered executable exit: %s, %s, net=%d, err=%v", state, reason, realized, err)
	}
}
