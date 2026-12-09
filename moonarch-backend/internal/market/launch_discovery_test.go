package market

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"moonarch-backend/internal/shield"
)

func TestLaunchDiscoveryRetriesUnindexedPumpSwapPool(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	key := func(n byte) string { b := make([]byte, 32); b[0] = n; return shield.PublicKey(b) }
	listing := func(k byte, venue string, age time.Duration) any {
		return map[string]any{"attributes": map[string]any{"address": key(k), "pool_created_at": now.Add(-age)},
			"relationships": map[string]any{"dex": map[string]any{"data": map[string]string{"id": venue}}}}
	}
	indexed := false
	reader := Reader{Client: &http.Client{Transport: transport(func(req *http.Request) (*http.Response, error) {
		switch req.URL.Host {
		case "api.geckoterminal.com":
			if req.URL.Path != "/api/v2/networks/solana/new_pools" || req.URL.Query().Get("page") != "1" {
				t.Fatal(req.URL)
			}
			resp := providerResponse(map[string]any{"data": []any{listing(1, "pumpswap", time.Minute), listing(2, "other", time.Minute), listing(3, "pumpswap", time.Hour)}})
			if indexed {
				resp.StatusCode = 429
			}
			return resp, nil
		case "api.dexscreener.com":
			if !strings.HasSuffix(req.URL.Path, "/"+key(1)) {
				t.Fatal(req.URL.Path)
			}
			pairs := []any{}
			if indexed {
				pairs = append(pairs, map[string]any{"chainId": "solana", "dexId": "pumpswap", "pairAddress": key(1),
					"baseToken": map[string]string{"address": key(4)}, "quoteToken": map[string]string{"address": sol},
					"pairCreatedAt": now.Add(-time.Minute).UnixMilli()})
			}
			return providerResponse(map[string]any{"pairs": pairs}), nil
		}
		t.Fatalf("unexpected host %s", req.URL.Host)
		return nil, nil
	})}}
	events, cursor, err := reader.launchPools(context.Background(), now, nil)
	if err != nil || len(events) != 0 || len(cursor.Pending) != 1 || cursor.Pending[key(1)] == 0 {
		t.Fatal(events, cursor, err)
	}
	indexed = true
	events, cursor, err = reader.launchPools(context.Background(), now.Add(time.Minute), cursor)
	if err == nil || len(events) != 1 || events[0].Key != key(1) || events[0].Cohort != "new_pumpswap" || len(cursor.Pending) != 0 {
		t.Fatal(events, cursor, err)
	}
}
