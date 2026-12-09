package market

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"moonarch-backend/internal/shield"
)

func TestTrendingDiscoveryRotatesBoundedFreshMomentum(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	key := func(n byte) string { b := make([]byte, 32); b[0] = n; return shield.PublicKey(b) }
	mint := func(n byte, cap float64, at time.Time, buys int) map[string]any {
		return map[string]any{"id": key(n), "mcap": cap, "updatedAt": at, "stats5m": map[string]any{"priceChange": 7.5, "numBuys": buys, "numSells": 1}}
	}
	pair := func(base, pool byte, liq int) map[string]any {
		return map[string]any{"chainId": "solana", "dexId": "pumpswap", "baseToken": map[string]string{"address": key(base)}, "quoteToken": map[string]string{"address": sol},
			"pairAddress": key(pool), "marketCap": 100000, "liquidity": map[string]int{"usd": liq}}
	}
	dexFail := false
	dexCalls := 0
	interval := "5m"
	j := Jupiter{APIKey: "test", Client: &http.Client{Transport: transport(func(req *http.Request) (*http.Response, error) {
		if req.URL.Host == "api.jup.ag" && req.URL.Path == "/tokens/v2/toptrending/"+interval {
			if req.Header.Get("x-api-key") != "test" || req.URL.Query().Get("limit") != "100" {
				t.Fatal("invalid Jupiter request")
			}
			return providerResponse([]any{mint(1, 99000, now, 3), mint(2, 100000, now, 3), mint(3, 100001, now, 4), mint(4, 110000, now, 9), mint(5, 150000, now.Add(-6*time.Minute), 8), mint(6, 110000, now, 1)}), nil
		}
		if req.URL.Host != "api.dexscreener.com" || req.Header.Get("x-api-key") != "" {
			t.Fatal("unexpected credential or destination")
		}
		dexCalls++
		if !strings.Contains(req.URL.Path, key(2)) || strings.Contains(req.URL.Path, key(1)) || strings.Contains(req.URL.Path, key(5)) || strings.Contains(req.URL.Path, key(6)) {
			t.Fatal("incorrect mint universe", req.URL.Path)
		}
		unsupported := pair(2, 22, 70000)
		unsupported["dexId"] = "other"
		rising, fading, selling := pair(2, 21, 55000), pair(3, 30, 60000), pair(4, 40, 61000)
		for _, p := range []map[string]any{rising, fading, selling, unsupported} {
			p["priceChange"] = map[string]int{"m5": 4, "h24": 80}
			p["txns"] = map[string]any{"m5": map[string]int{"buys": 5, "sells": 3}}
		}
		fading["priceChange"] = map[string]int{"m5": -1, "h24": 400}
		selling["txns"] = map[string]any{"m5": map[string]int{"buys": 2, "sells": 3}}
		resp := providerResponse([]any{unsupported, pair(2, 20, 35000), rising, unsupported, fading, selling, pair(1, 10, 100000)})
		resp.Header.Set("Date", now.Add(-10*time.Second).Format(http.TimeFormat))
		if dexFail {
			resp.StatusCode = 429
		}
		return resp, nil
	})}}
	events, next, err := j.trendingPools(context.Background(), "5m", 0)
	if err != nil || len(events) != 3 || events[0].Key != key(21) || events[1].Key != key(30) || events[2].Key != key(40) || next != 4 {
		t.Fatalf("first read: %+v %d %v", events, next, err)
	}
	ev := events[0]
	if ev.Cohort != "jupiter_trending_5m" || ev.Trending.Rank != 2 || ev.Trending.MarketCap != 100000 || ev.Trending.PriceChange != 7.5 ||
		!ev.Trending.StatsAt.Equal(now) || !ev.Trending.PairAt.Equal(now.Add(-10*time.Second)) {
		t.Fatalf("observation: %+v", ev.Trending)
	}
	events, _, err = j.trendingPools(context.Background(), "5m", 3)
	if err != nil || len(events) != 3 || events[0].Key != key(40) {
		t.Fatal("rotation missed next ranked mint", err)
	}
	dexFail = true
	events, unchanged, err := j.trendingPools(context.Background(), "5m", next)
	if IssueCode(err) != "RATE_LIMITED" || unchanged != next || len(events) != 0 || dexCalls != 3 {
		t.Fatal("failed enrichment advanced cursor", err)
	}
	interval, dexFail = "24h", false
	events, _, err = j.trendingPools(context.Background(), interval, 0)
	if err != nil || len(events) != 1 || events[0].Key != key(21) || events[0].Cohort != "jupiter_trending_24h" ||
		events[0].Trending.DexChange24h == nil || *events[0].Trending.DexChange24h != 80 {
		t.Fatalf("daily ranking requires current pair confirmation: %+v %v", events, err)
	}
}

func TestDiscoveryCommitsEachSuccessfulListingCursorIndependently(t *testing.T) {
	now := time.Now().UTC()
	cp := Cursor{OrganicNext: now.Add(time.Hour).Unix(), TrendingOffset: 8, PaperPage: 3}
	for _, code := range []int{200, 429} {
		j := Jupiter{Client: &http.Client{Transport: transport(func(req *http.Request) (*http.Response, error) {
			resp := providerResponse([]any{})
			resp.StatusCode = 429
			if req.URL.Host == "api.jup.ag" && req.URL.Path == "/tokens/v2/toptrending/5m" {
				resp.StatusCode = code
			}
			return resp, nil
		})}}
		b, err := j.Discover(context.Background(), cp)
		if IssueCode(err) != "RATE_LIMITED" || b.Cursor.OrganicNext != cp.OrganicNext || b.Cursor.PaperPage != cp.PaperPage {
			t.Fatal("independent listing cursor changed", err, b.Cursor)
		}
		if code == 200 && (b.Cursor.TrendingNext <= now.Unix() || b.Cursor.TrendingOffset != 0) {
			t.Fatal("healthy trending cursor lost", b.Cursor)
		}
		if code == 429 && (b.Cursor.TrendingNext <= now.Unix() || b.Cursor.TrendingOffset != cp.TrendingOffset) {
			t.Fatal("failed trending cursor advanced", b.Cursor)
		}
	}
}
