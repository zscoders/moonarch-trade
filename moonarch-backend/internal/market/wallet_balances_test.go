package market

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestWalletReadsExactBalancesAndKeepsMissingPrices(t *testing.T) {
	priced := fmt.Sprintf(`{"mint":%q,"symbol":"SOL","balanceRaw":"650241","decimals":9,"usdValue":0.0396}`, sol)
	unpriced := fmt.Sprintf(`{"mint":%q,"balanceRaw":"18446744073709551615","decimals":6,"usdValue":null}`, usdc)
	for _, tc := range []struct {
		name, rows    string
		wantUSD       float64
		valid, priced bool
	}{
		{"small and unpriced", priced + "," + unpriced, 0.0396, true, true},
		{"unpriced only", unpriced, 0, true, false},
		{"empty wallet", "", 0, true, true},
		{"invalid amount", strings.Replace(priced, "650241", "invalid", 1), 0, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := &http.Client{Transport: transport(func(req *http.Request) (*http.Response, error) {
				if req.Method != "GET" || req.URL.Host != "api.helius.xyz" || req.URL.Path != "/v1/wallet/"+Pool+"/balances" ||
					req.URL.Query().Get("page") != "2" || req.Header.Get("X-Api-Key") != "test-key" || strings.Contains(req.URL.String(), "test-key") {
					t.Fatal("unexpected wallet request")
				}
				body := `{"balances":[` + tc.rows + `],"pagination":{"page":2,"hasMore":false}}`
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
			})}
			got, err := walletBalances(context.Background(), client, Pool, "test-key", 2)
			if (err == nil) != tc.valid {
				t.Fatalf("valid=%v error=%v", tc.valid, err)
			}
			if !tc.valid {
				return
			}
			if got.Address != Pool || got.Page != 2 || got.HasMore || got.ReadAt.IsZero() || (got.PricedUSD != nil) != tc.priced ||
				(tc.priced && *got.PricedUSD != tc.wantUSD) {
				t.Fatal("incorrect page or valuation")
			}
			if len(got.Holdings) == 2 && (got.Holdings[1].Raw != "18446744073709551615" || got.Holdings[1].USD != nil) {
				t.Fatal("lost exact balance or synthesized missing price")
			}
		})
	}
}
