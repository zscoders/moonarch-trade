package main

import (
	"context"
	"database/sql"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"

	"moonarch-backend/internal/market"
	"moonarch-backend/internal/shield"
	"testing"
	"time"
)

func TestExitWindowIncludesLastSecondAndExcludesNextSlot(t *testing.T) {
	open := time.Unix(180, 0)
	s := slot{due: open, tick: 12}
	for _, c := range []struct {
		offset time.Duration
		want   bool
	}{
		{-time.Microsecond, false}, {0, true}, {14*time.Second + 999*time.Millisecond, true}, {15 * time.Second, false},
	} {
		if got := s.contains(open.Add(c.offset)); got != c.want {
			t.Errorf("tick 12 at %s: %v", c.offset, got)
		}
	}
}

func TestRateLimitResetAndRetry(t *testing.T) {
	now := time.Unix(1000, 0)
	for _, c := range []struct {
		status                  int
		remaining, reset, retry string
		want                    time.Time
	}{
		{200, "2", "1004", "", time.Time{}},
		{200, "0", "1004", "", time.Unix(1004, 0)},
		{429, "0", "1004", "7", now.Add(7 * time.Second)},
		{429, "", "", "", now.Add(time.Minute)},
		{429, "", "", "Thu, 01 Jan 1970 00:17:00 GMT", time.Unix(1020, 0)},
	} {
		h := make(http.Header)
		h.Set("X-RateLimit-Remaining", c.remaining)
		h.Set("X-RateLimit-Reset", c.reset)
		h.Set("Retry-After", c.retry)
		if got := market.JupiterRetryAt(h, c.status, now, time.Minute); !got.Equal(c.want) {
			t.Errorf("%+v: got %v", c, got)
		}
	}
}

type stubTransport func(*http.Request) (*http.Response, error)

func (f stubTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestDatabaseResumeUsesOnlyOpenSlotAndExactAmount(t *testing.T) {
	dsn := os.Getenv("MOONARCH_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("set MOONARCH_TEST_DATABASE_URL for PostgreSQL coverage")
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, err := db.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_, err = conn.ExecContext(ctx, `CREATE TEMP TABLE research_exit_inputs(screen_id bigint,mint text,quantity text,observed_at timestamptz);
	CREATE TEMP TABLE token_security_snapshots(id bigint,sample_eligible boolean,report jsonb);
	INSERT INTO token_security_snapshots VALUES(70,false,'{"verdict":"BLOCK"}'),(71,true,'{"verdict":"BLOCK"}'),(72,true,'{"verdict":"PASS"}');
	CREATE TEMP TABLE research_exit_quotes(id bigserial,screen_id bigint,tick int,quantity numeric,quote jsonb,issue text,observed_at timestamptz,unique(screen_id,tick));
	INSERT INTO research_exit_inputs VALUES(70,'lower-priority','54',now()-interval '185 seconds'),
	(71,'mint','990',now()-interval '182 seconds'),(72,'expired','12',now()-interval '200 seconds');`)
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	j := market.Jupiter{Client: &http.Client{Transport: stubTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		params := r.URL.Query()
		if params.Get("inputMint") != "mint" || params.Get("amount") != "990" || params.Get("outputMint") != shield.USDC {
			t.Fatalf("invalid probe %v", params)
		}
		body := fmt.Sprintf(`{"inputMint":"mint","outputMint":"%s","inAmount":"990","outAmount":"1000000","otherAmountThreshold":"999900","requestId":"quote12","swapMode":"ExactIn","routePlan":[{"swapInfo":{"ammKey":"amm","label":"pool"}}]}`, shield.USDC)
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header)}, nil
	})}}
	for i := range 2 {
		did, err := observe(ctx, conn, j)
		if err != nil || did != (i == 0) {
			t.Fatalf("observation %d: %t %v", i, did, err)
		}
		if i == 0 {
			if _, err := conn.ExecContext(ctx, "DELETE FROM research_exit_inputs WHERE screen_id=70"); err != nil {
				t.Fatal(err)
			}
		}
	}
	var tick int
	var proceeds string
	if err := conn.QueryRowContext(ctx, `SELECT tick,quote#>>'{order,OtherAmountThreshold}' FROM research_exit_quotes WHERE screen_id=71 AND issue=''`).Scan(&tick, &proceeds); err != nil || tick != 12 || proceeds != "999900" || calls != 1 {
		t.Fatalf("tick %d proceeds %s calls %d: %v", tick, proceeds, calls, err)
	}
}
