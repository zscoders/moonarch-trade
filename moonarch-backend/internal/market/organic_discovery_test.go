package market

import (
	"context"
	"net/http"
	"testing"
	"time"

	"moonarch-backend/internal/shield"
)

func TestDiscoveryUsesOrganicFlowOnlyToLocateSupportedPools(t *testing.T) {
	now := time.Now().UTC()
	key := func(n byte) string {
		b := make([]byte, 32)
		b[0] = n
		return shield.PublicKey(b)
	}
	token := func(mint string, at time.Time, organic int) map[string]any {
		return map[string]any{"id": mint, "mcap": 800000, "updatedAt": at, "organicScore": 59,
			"stats1h": map[string]any{"buyVolume": 100, "buyOrganicVolume": organic}}
	}
	pair := func(base string, dex string, liquidity int) map[string]any {
		return map[string]any{"dexId": dex, "chainId": "solana", "pairAddress": key(8),
			"baseToken": map[string]string{"address": base}, "quoteToken": map[string]string{"address": sol},
			"liquidity": map[string]int{"usd": liquidity}, "marketCap": 800000, "pairCreatedAt": now.Add(-time.Hour).UnixMilli()}
	}
	issued := token(key(4), now, 95)
	issued["mintAuthority"] = key(5)
	good := pair(key(1), "pumpswap", 100000)
	var dexCalls int
	j := Jupiter{APIKey: "test", Client: &http.Client{Transport: transport(func(r *http.Request) (*http.Response, error) {
		switch r.URL.Host {
		case "api.jup.ag":
			if r.URL.Query().Get("query") != "verified" || r.Header.Get("x-api-key") != "test" {
				t.Fatal("unexpected tag request")
			}
			return providerResponse([]any{token(key(1), now, 60), token(key(1), now, 60), token(key(2), now, 59), token(key(3), now.Add(-6*time.Minute), 80), issued}), nil
		case "api.dexscreener.com":
			dexCalls++
			if r.URL.Path != "/tokens/v1/solana/"+key(1) || r.Header.Get("x-api-key") != "" {
				t.Fatal("incorrect enrichment request", r.URL.Path)
			}
			return providerResponse([]any{pair(key(2), "pumpswap", 120000), pair(key(1), "pumpfun", 120000), pair(key(1), "pumpswap", 99999), good, good}), nil
		default:
			t.Fatal("unexpected provider")
			return nil, nil
		}
	})}}
	events, next, err := j.organicPools(context.Background(), now, 17)
	if err != nil || dexCalls != 1 || next != 0 || len(events) != 1 || events[0].Key != key(8) || events[0].Cohort != "organic_flow" ||
		events[0].Organic.BuyOrganicVolume != 60 || !events[0].Organic.StatsAt.Equal(now) {
		t.Fatalf("incorrect organic discovery: %+v, %d, %v", events, next, err)
	}
	t.Run("catalog checks only requested mints and retries interrupted pages", func(t *testing.T) {
		j.CatalogMintPage = func(_ context.Context, after string) ([]string, error) {
			if after != key(7) {
				t.Fatalf("wrong page cursor %q", after)
			}
			return []string{key(1), key(2)}, nil
		}
		failed := false
		j.Client = &http.Client{Transport: transport(func(r *http.Request) (*http.Response, error) {
			if r.URL.Host == "api.jup.ag" {
				if r.URL.Path != "/tokens/v2/search" || r.URL.Query().Get("query") != key(1)+","+key(2) || r.Header.Get("x-api-key") != "test" {
					t.Fatal("incorrect catalog lookup", r.URL)
				}
				observed, extra := token(key(1), now, 70), token(key(3), now, 80)
				observed["organicScore"], extra["organicScore"] = 65, 70
				res := providerResponse([]any{observed, extra, token(key(2), now, 90)})
				if failed {
					res.StatusCode = http.StatusTooManyRequests
				}
				return res, nil
			}
			if r.URL.Host != "api.dexscreener.com" || r.URL.Path != "/tokens/v1/solana/"+key(1) || r.Header.Get("x-api-key") != "" {
				t.Fatal("incorrect catalog enrichment", r.URL)
			}
			return providerResponse([]any{good, good}), nil
		})}
		events, after, err := j.catalogFlow(context.Background(), now, key(7))
		if err != nil || len(events) != 1 || after != "" || events[0].Organic.Listing != "catalog_mints" {
			t.Fatalf("catalog admission: %+v, %q, %v", events, after, err)
		}
		failed = true
		if events, after, err = j.catalogFlow(context.Background(), now, key(7)); err == nil || len(events) != 0 || after != key(7) {
			t.Fatalf("failed page lost cursor: %+v, %q, %v", events, after, err)
		}
	})
}
