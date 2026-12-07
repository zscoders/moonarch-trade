package market

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"moonarch-backend/internal/shield"
)

func TestCatalogPaginationAndHydration(t *testing.T) {
	var keys []string
	for i := 1; i <= 60; i++ {
		raw := make([]byte, 32)
		raw[31] = byte(i)
		keys = append(keys, shield.PublicKey(raw))
	}
	calls := 0
	failing := true
	r := Reader{&http.Client{Transport: transport(func(req *http.Request) (*http.Response, error) {
		switch req.URL.Host {
		case "api-v3.raydium.io":
			if req.URL.Query().Get("page") != "11" {
				t.Fatal(req.URL)
			}
			rows := make([]map[string]string, 0, len(keys))
			for _, k := range keys {
				rows = append(rows, map[string]string{"id": k})
			}
			return providerResponse(map[string]any{"success": true, "data": map[string]any{"data": rows, "hasNextPage": true}}), nil
		case "api.orca.so":
			if !strings.HasPrefix(req.Header.Get("User-Agent"), "moonarch.trade/") {
				t.Fatal("missing catalogue client identification")
			}
			if req.URL.Query().Get("next") != "a+b" {
				t.Fatal(req.URL)
			}
			return providerResponse(map[string]any{"data": []any{}, "meta": map[string]any{"cursor": map[string]any{"next": nil}}}), nil
		case "api.dexscreener.com":
			calls++
			if failing && calls == 2 {
				resp := providerResponse(nil)
				resp.StatusCode = 429
				return resp, nil
			}
			addresses := strings.Split(strings.TrimPrefix(req.URL.Path, "/latest/dex/pairs/solana/"), ",")
			if len(addresses) != 30 {
				t.Fatal("wrong hydrated batch", len(addresses))
			}
			var pairs []map[string]any
			for _, k := range addresses {
				pairs = append(pairs, map[string]any{"chainId": "solana", "dexId": "raydium", "pairAddress": k, "baseToken": map[string]string{"address": keys[0]}, "quoteToken": map[string]string{"address": usdc}})
			}
			// A matching mint cannot substitute for a different pool address.
			pairs = append(pairs, map[string]any{"chainId": "solana", "dexId": "raydium", "pairAddress": sol})
			return providerResponse(map[string]any{"pairs": pairs}), nil
		}
		return nil, fmt.Errorf("unexpected host %s", req.URL.Host)
	})}}
	ctx := context.Background()
	if got, next, err := r.raydiumPage(ctx, 11); err == nil || len(got) != 0 || next != 11 {
		t.Fatal(len(got), next, err)
	}
	failing = false
	if got, next, err := r.raydiumPage(ctx, 11); err != nil || len(got) != 60 || next != 12 {
		t.Fatal(len(got), next, err)
	}
	if _, next, err := r.orcaPage(ctx, "a+b"); err != nil || next != "" {
		t.Fatal(next, err)
	}
}
