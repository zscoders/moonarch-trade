package workspace

import (
	"context"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"moonarch-backend/internal/market"
	"moonarch-backend/internal/shield"
)

func TestJupiterQuotaSharedByAPIAndObserver(t *testing.T) {
	ctx, open := testSchema(t)
	api, observer := open(), open()
	defer api.Close()
	defer observer.Close()
	var attempts atomic.Int32
	base := cursorTestTransport(func(req *http.Request) (*http.Response, error) {
		attempts.Add(1)
		return &http.Response{StatusCode: 429, Header: http.Header{"Retry-After": []string{"30"}}, Body: http.NoBody}, nil
	})
	transport := market.JupiterTransport{DB: api, Base: base}
	background := market.JupiterTransport{DB: observer, Base: base, Background: true}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://api.jup.ag/tokens/v2/search", nil)
	if err != nil {
		t.Fatal(err)
	}
	res, err := background.RoundTrip(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	var cooling bool
	if err := api.QueryRowContext(ctx, "SELECT retry_at>clock_timestamp()+interval '20 seconds' FROM jupiter_budget").Scan(&cooling); err != nil || !cooling {
		t.Fatal(err, cooling)
	}
	j := market.Jupiter{Client: &http.Client{Timeout: 2 * time.Second, Transport: transport}}
	if _, err := j.PaperQuote(ctx, "fixture", shield.USDC, "200"); market.IssueCode(err) != "RATE_LIMITED" || attempts.Load() != 1 {
		t.Fatal(err, attempts.Load())
	}
	// Both processes wait for the same slot. The API must send the reverse
	// first. Its 429 then suppresses the background request.
	if _, err := api.ExecContext(ctx, "UPDATE jupiter_budget SET retry_at='-infinity',next_at=clock_timestamp()+interval '250 milliseconds'"); err != nil {
		t.Fatal(err)
	}
	waiting, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		res, err := background.RoundTrip(req.WithContext(waiting))
		if res != nil {
			res.Body.Close()
		}
		done <- err
	}()
	if _, err := j.PaperQuote(ctx, "fixture", shield.USDC, "200"); market.IssueCode(err) != "RATE_LIMITED" {
		t.Fatal(err)
	}
	if err := <-done; market.IssueCode(err) != "RATE_LIMITED" || attempts.Load() != 2 {
		t.Fatal(err, attempts.Load())
	}
	// Even without provider backoff, a request cannot jump the local spacing.
	if _, err := api.ExecContext(ctx, "UPDATE jupiter_budget SET retry_at='-infinity'"); err != nil {
		t.Fatal(err)
	}
	short, stop := context.WithTimeout(ctx, 200*time.Millisecond)
	defer stop()
	if _, err := background.RoundTrip(req.WithContext(short)); market.IssueCode(err) != "RATE_LIMITED" || attempts.Load() != 2 {
		t.Fatal(err, attempts.Load())
	}
}
