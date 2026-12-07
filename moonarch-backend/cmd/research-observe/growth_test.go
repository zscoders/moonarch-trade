package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"moonarch-backend/internal/market"
	"moonarch-backend/internal/paper"
	"moonarch-backend/internal/shield"
)

func TestGrowthObserverOnlyUsesSpareCapacityAndExactSize(t *testing.T) {
	dsn := os.Getenv("MOONARCH_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("PostgreSQL test database required")
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	conn, err := db.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	run := func(q string, args ...any) {
		t.Helper()
		if _, err := conn.ExecContext(ctx, q, args...); err != nil {
			t.Fatal(err)
		}
	}
	run(`CREATE TEMP TABLE paper_capacity(session_id int,slots int,next_entry bigint,settled bigint,cash bigint,pending_cost bigint,strategy text);
	CREATE TEMP TABLE paper_engine(session_id int,state text,fault text,exit_heartbeat timestamptz,last_audit timestamptz,mode text default 'PAPER');
	CREATE TEMP TABLE research_exit_inputs(screen_id bigint,observed_at timestamptz);
	CREATE TEMP TABLE research_exit_quotes(screen_id bigint,tick int);
	CREATE TEMP TABLE token_security_snapshots(id bigint PRIMARY KEY,discovery bigint,observed_at timestamptz,rule_version text,report jsonb,evidence jsonb);
	INSERT INTO paper_engine VALUES(1,'RUNNING','',now(),now());`)
	ddl, err := os.ReadFile("../../internal/workspace/migrations/019_growth_observations.sql")
	if err != nil {
		t.Fatal(err)
	}
	run(strings.ReplaceAll(strings.Split(string(ddl), "-- +goose Down")[0], "CREATE TABLE ", "CREATE TEMP TABLE "))
	run(`INSERT INTO paper_capacity VALUES (1,0,5000000,30000000,8000000,0,$1)`, paper.CandidatePolicy)
	now := time.Now().UTC().Add(-time.Second)
	cap := 150_000.0
	buys, sells := int64(4), int64(1)
	pair := shield.Pair{MarketCap: &cap, PriceChange: map[string]float64{"m5": 6}, BaseToken: shield.Token{Address: "mint"}, ChainID: "solana", DexID: "pumpswap", PairAddress: "pool"}
	pair.Txns = map[string]struct{ Buys, Sells *int64 }{"m5": {&buys, &sells}}
	r := shield.Report{Mint: "mint", Pool: "pool", DEX: "pumpswap", AsOf: now, Verdict: "BLOCK"}
	report, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	ev, err := json.Marshal(shield.Evidence{DecisionAt: now, PairAt: now, Pair: pair})
	if err != nil {
		t.Fatal(err)
	}
	run(`INSERT INTO token_security_snapshots VALUES(81,5,$1,$2,$3,$4)`, now, shield.Version, report, ev)
	calls := 0
	j := market.Jupiter{Client: &http.Client{Transport: stubTransport(func(req *http.Request) (*http.Response, error) {
		calls++
		v := req.URL.Query()
		in, out, amount := v.Get("inputMint"), v.Get("outputMint"), v.Get("amount")
		floor := "990"
		if in == shield.USDC {
			if out != "mint" || amount != "5000000" {
				t.Fatalf("wrong buy amount %v", v)
			}
		} else {
			if in != "mint" || out != shield.USDC || amount != "990" {
				t.Fatalf("wrong sell amount %v", v)
			}
			floor = "4999000"
		}
		// Impact exceeds the entry gate. The real sized pair is still observable.
		body := fmt.Sprintf(`{"inputMint":%q,"outputMint":%q,"inAmount":%q,"outAmount":%q,"otherAmountThreshold":%q,"requestId":"test-%d","swapMode":"ExactIn","priceImpact":1.5,"routePlan":[{"swapInfo":{"ammKey":"amm","label":"pool"}}]}`, in, out, amount, floor, floor, calls)
		return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}, nil
	})}}
	b := &budget{lastStart: now}
	g := growthObserver{}
	probe := func(want int) {
		t.Helper()
		n, err := g.observe(ctx, conn, j, b, time.Now().UTC())
		if err != nil || n != want {
			t.Fatalf("requests %d want %d: %v", n, want, err)
		}
	}
	probe(0) // insufficient idle request slots for the entry pair
	b.lastStart = now.Add(-time.Minute)
	run("INSERT INTO research_exit_inputs VALUES (1,now()-interval '11 seconds')")
	probe(0) // upcoming micro deadline occupies the reserved second slot
	run("DELETE FROM research_exit_inputs")
	run("UPDATE paper_capacity SET slots=1")
	probe(0)
	run("UPDATE paper_capacity SET slots=0")
	probe(2)
	var id int64
	var source, verdict, qty, parent, buyID string
	var entryValid bool
	err = conn.QueryRowContext(ctx, `SELECT id,source,shield_verdict,quantity::text,entry_valid,buy_quote#>>'{order,RequestID}',reverse_quote->>'parentRequestId'
	FROM research_growth_entries WHERE issue=''`).Scan(&id, &source, &verdict, &qty, &entryValid, &buyID, &parent)
	if err != nil || source != "WATCH" || verdict != "BLOCK" || qty != "990" || entryValid || parent != buyID || buyID == "" {
		t.Fatalf("counterfactual pair %s/%s qty=%s valid=%v parent=%s buy=%s err=%v", source, verdict, qty, entryValid, parent, buyID, err)
	}
	probe(0)
	run(`UPDATE research_growth_entries SET observed_at=now()-interval '91 seconds' WHERE id=$1`, id)
	probe(1)
	probe(0) // same tick after resume
	var ticks, k int
	err = conn.QueryRowContext(ctx, `SELECT count(*),max(tick) FROM research_growth_ticks WHERE issue='' AND quantity=990`).Scan(&ticks, &k)
	if err != nil || calls != 3 || ticks != 1 || k != 6 {
		t.Fatalf("fixed-quantity sample: requests=%d ticks=%d last=%d err=%v", calls, ticks, k, err)
	}
}
