package market

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

type transport func(*http.Request) (*http.Response, error)

func (f transport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestReferenceMarket(t *testing.T) {
	valid := fmt.Sprintf(`{"pairs":[{"chainId":"solana","dexId":"orca","pairAddress":%q,"baseToken":{"address":%q},"quoteToken":{"address":%q},"priceUsd":"12.34","txns":{"m5":{"buys":0,"sells":7}}}]}`, Pool, sol, usdc)
	for _, test := range []struct {
		name, body string
		status     int
		ok         bool
	}{
		{"expected pool", valid, 200, true},
		{"another quote mint", strings.Replace(valid, usdc, "other", 1), 200, false},
		{"another chain", strings.Replace(valid, "solana", "other", 1), 200, false},
		{"missing price", strings.Replace(valid, "12.34", "", 1), 200, false},
		{"no pool", `{"pairs":[]}`, 200, false},
		{"provider throttled", valid, 429, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			reader := Reader{&http.Client{Transport: transport(func(r *http.Request) (*http.Response, error) {
				if r.Method != "GET" || r.URL.String() != Endpoint {
					t.Fatalf("unexpected market request: %v", r.URL)
				}
				return &http.Response{StatusCode: test.status, Header: http.Header{"Age": {"95"}}, Body: io.NopCloser(strings.NewReader(test.body))}, nil
			})}}
			snap, err := reader.Read(context.Background())
			if (err == nil) != test.ok {
				t.Fatalf("read error = %v", err)
			}
			if test.ok && (time.Since(snap.ObservedAt) < MaxAge || snap.Volume24h != nil || snap.Flow["m5"].Buys == nil || *snap.Flow["m5"].Buys != 0) {
				t.Fatal("cache age or optional data lost")
			}
		})
	}
}
