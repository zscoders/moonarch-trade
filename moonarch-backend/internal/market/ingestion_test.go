package market

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

func providerResponse(value any) *http.Response {
	raw, err := json.Marshal(value)
	if err != nil {
		panic(err)
	}
	return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(string(raw)))}
}

func TestSolanaBackfillAcrossReconnect(t *testing.T) {
	makeRows := func(high, low int) []map[string]any {
		rows := []map[string]any{}
		for i := high; i >= low; i-- {
			rows = append(rows, map[string]any{"signature": fmt.Sprintf("sig%d", i), "slot": i, "blockTime": i, "confirmationStatus": "finalized", "err": nil})
		}
		return rows
	}
	client := &http.Client{Transport: transport(func(req *http.Request) (*http.Response, error) {
		var call struct {
			Method string
			Params []json.RawMessage
		}
		if err := json.NewDecoder(req.Body).Decode(&call); err != nil {
			t.Fatal(err)
		}
		var result any = mainnetGenesis
		if call.Method != "getGenesisHash" {
			if call.Method != "getSignaturesForAddress" {
				t.Fatalf("unexpected method %s", call.Method)
			}
			var opts struct {
				Before         string
				Commitment     string
				Limit          int
				MinContextSlot uint64
			}
			if json.Unmarshal(call.Params[1], &opts) != nil || opts.Commitment != "finalized" || opts.MinContextSlot == 0 {
				t.Fatal("unbounded or unfinalized request")
			}
			limit := signatureLimit
			if opts.Before != "" {
				limit = backfillSignatureLimit
			}
			if opts.Limit != limit {
				t.Fatal("incorrect page bound")
			}
			switch opts.Before {
			case "":
				result = makeRows(200, 73)
			case "sig73":
				result = makeRows(72, 65)
			case "pruned":
				result = makeRows(30, 25)
			default:
				t.Fatalf("unexpected boundary %s", opts.Before)
			}
		}
		return providerResponse(map[string]any{"jsonrpc": "2.0", "id": 1, "result": result}), nil
	})}
	ctx := context.Background()
	r, _ := NewSolana(client, "")
	first, err := r.Read(ctx, Cursor{Head: "sig66", HeadSlot: 66})
	if err != nil || first.Status != "BACKFILL" || first.Cursor.Before != "sig73" || first.Cursor.Target != "sig200" || first.Cursor.Head != "sig66" || len(first.Events) != 128 {
		t.Fatalf("first page: %+v %v", first.Cursor, err)
	}
	// New reader simulates a fresh connection/process with a saved checkpoint.
	r, _ = NewSolana(client, "")
	end, err := r.Read(ctx, first.Cursor)
	if err != nil || end.Cursor != (Cursor{Head: "sig200", HeadSlot: 200}) || len(end.Events) != 6 || end.Events[0].Key != "sig67" {
		t.Fatalf("backfill end: %+v %v", end.Cursor, err)
	}
	empty, err := r.Read(ctx, end.Cursor)
	if err != nil || len(empty.Events) != 0 || empty.Cursor != end.Cursor {
		t.Fatal("duplicate head advanced")
	}
	lost := Cursor{Head: "sig1", HeadSlot: 1, Before: "pruned", BeforeSlot: 31, Target: "sig200", TargetSlot: 200}
	gap, err := r.Read(ctx, lost)
	if err != nil || gap.Status != "HISTORY_GAP" || gap.Cursor != lost {
		t.Fatal("pruned history silently skipped")
	}
}

func TestJupiterQuotePair(t *testing.T) {
	for _, fail := range []string{"", "no route", "minimum", "auth", "mint", "transaction"} {
		t.Run("reverse "+fail, func(t *testing.T) {
			calls := 0
			client := &http.Client{Transport: transport(func(r *http.Request) (*http.Response, error) {
				calls++
				q := r.URL.Query()
				if r.Method != "GET" || r.URL.Path != "/swap/v2/order" || q.Has("taker") || r.Header.Get("x-api-key") != "fixture" {
					t.Fatal("unexpected quote request")
				}
				in, out, amount, received := usdc, sol, "1000000", "16500000"
				if calls == 2 {
					in, out, amount, received = sol, usdc, "16400000", "999300"
				}
				if q.Get("inputMint") != in || q.Get("outputMint") != out || q.Get("amount") != amount {
					t.Fatal("incorrect reverse notional or mint")
				}
				v := map[string]any{"inputMint": in, "outputMint": out, "inAmount": amount, "outAmount": received, "otherAmountThreshold": received, "requestId": fmt.Sprint(calls), "swapMode": "ExactIn", "routePlan": []any{map[string]any{"swapInfo": map[string]any{"ammKey": "pool", "label": "router"}}}}
				v["providerExtension"] = "preserve me"
				if calls == 1 {
					v["otherAmountThreshold"] = "16400000"
				}
				if calls == 2 {
					switch fail {
					case "no route":
						v["routePlan"] = []any{}
					case "minimum":
						v["otherAmountThreshold"] = "9999999999"
					case "auth":
						resp := providerResponse(nil)
						resp.StatusCode = 401
						return resp, nil
					case "mint":
						v["inputMint"] = usdc
					case "transaction":
						v["transaction"] = "unexpected"
					}
				}
				return providerResponse(v), nil
			})}
			batch, attempts, err := (Jupiter{Client: client, APIKey: "fixture"}).roundTrip(context.Background(), sol, true)
			if len(attempts) != 2 || attempts[0].Direction != "quote.buy" || attempts[0].Amount != "1000000" || !strings.Contains(string(attempts[0].Response), "preserve me") || attempts[1].Parent != "1" || attempts[1].Amount != "16400000" || attempts[1].ReceivedAt.Before(attempts[0].ReceivedAt) {
				t.Fatalf("invalid raw linkage: %+v", attempts)
			}
			if fail == "transaction" || fail == "auth" {
				if len(attempts[1].Response) != 0 {
					t.Fatal("unsafe or absent body archived")
				}
			} else if !strings.Contains(string(attempts[1].Response), "preserve me") {
				t.Fatal("raw order or rejection body lost")
			}
			if err != nil && attempts[1].Issue != IssueCode(err) {
				t.Fatal("missing attempt issue")
			}
			if calls != 2 || len(batch.Events) == 0 || batch.Events[0].Key != "quote.buy/1" {
				t.Fatal("forward quote missing")
			}
			if fail == "" {
				if err != nil || len(batch.Events) != 2 || !strings.Contains(string(batch.Events[1].Payload), `"parentRequestId":"1"`) {
					t.Fatal("invalid paired quote", err)
				}
			} else if err == nil || len(batch.Events) != 1 {
				t.Fatal("bad reverse accepted")
			}
		})
	}
}

func TestDiscoveryRestrictsChainAndMint(t *testing.T) {
	calls := 0
	reader := Reader{&http.Client{Transport: transport(func(r *http.Request) (*http.Response, error) {
		calls++
		if calls == 1 {
			return providerResponse([]any{map[string]string{"chainId": "solana", "tokenAddress": sol}, map[string]string{"chainId": "solana", "tokenAddress": sol}, map[string]string{"chainId": "other", "tokenAddress": usdc}}), nil
		}
		if r.URL.Path != "/tokens/v1/solana/"+sol {
			t.Fatal("unbounded token request", r.URL.Path)
		}
		p := map[string]any{"chainId": "solana", "pairAddress": Pool, "dexId": "orca", "baseToken": map[string]string{"address": sol}, "quoteToken": map[string]string{"address": usdc}}
		return providerResponse([]any{p, map[string]string{"chainId": "other"}}), nil
	})}}
	b, err := reader.latestProfiles(context.Background())
	if err != nil || len(b.Events) != 1 || b.Events[0].Key != Pool {
		t.Fatal("discovery payload mismatch", err)
	}
}

func TestMatureDiscoveryRequiresIndependentAgeLiquidityAndRankedAddress(t *testing.T) {
	now := time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC)
	key := func(letter string) string { return strings.Repeat(letter, 32) }
	ranked := func(k, created, reserve string) any {
		return map[string]any{"attributes": map[string]string{"address": key(k), "pool_created_at": created, "reserve_in_usd": reserve}}
	}
	old := now.Add(-minPoolAge)
	recent := old.Add(time.Second)
	dex := func(k, base string, at time.Time, liquidity int) any {
		return map[string]any{"chainId": "solana", "dexId": "orca", "pairAddress": key(k), "baseToken": map[string]string{"address": base}, "quoteToken": map[string]string{"address": usdc}, "pairCreatedAt": at.UnixMilli(), "liquidity": map[string]int{"usd": liquidity}}
	}
	reader := Reader{&http.Client{Transport: transport(func(req *http.Request) (*http.Response, error) {
		if req.URL.Host == "api.geckoterminal.com" {
			if req.URL.Query().Get("page") == "2" {
				return providerResponse(map[string]any{"data": []any{ranked("A", old.Format(time.RFC3339), "1000000")}}), nil
			}
			var rows []any
			for _, k := range []string{"A", "B", "C", "D", "E"} {
				rows = append(rows, ranked(k, old.Format(time.RFC3339), "1000000"))
			}
			rows = append(rows, ranked("F", recent.Format(time.RFC3339), "1000000"), ranked("G", old.Format(time.RFC3339), "999999"), ranked("H", old.Format(time.RFC3339), "NaN"))
			return providerResponse(map[string]any{"data": rows}), nil
		}
		want := "/latest/dex/pairs/solana/" + strings.Join([]string{key("A"), key("B"), key("C"), key("D"), key("E")}, ",")
		if req.URL.Path != want {
			t.Fatalf("unexpected enrichment request %s", req.URL.Path)
		}
		// Reverse provider order, include an unrelated pool and an alternate pool for the same base.
		return providerResponse(map[string]any{"pairs": []any{dex("Z", key("Y"), old, 1000000), dex("E", key("K"), old, 999999), dex("D", key("M"), recent, 1000000), dex("C", usdc, old, 1000000), dex("B", sol, old, 2000000), dex("A", sol, old, 1000000)}}), nil
	})}}
	b, err := reader.rankedPools(context.Background(), now, matureListing, 1)
	if err != nil || len(b.Events) != 1 || b.Events[0].Key != key("A") || b.Events[0].Cohort != "mature_liquid" {
		t.Fatalf("admission: %+v, %v", b, err)
	}
}

func TestPaperRankingRotatesAndRetriesItsOwnPages(t *testing.T) {
	var pages []string
	failPaper := false
	reader := Reader{&http.Client{Transport: transport(func(req *http.Request) (*http.Response, error) {
		switch req.URL.Path {
		case "/api/v2/networks/solana/dexes/pumpswap/pools":
			pages = append(pages, req.URL.Query().Get("page"))
			res := providerResponse(map[string]any{"data": []any{}})
			if failPaper {
				res.StatusCode = 429
			}
			return res, nil
		case "/api/v2/networks/solana/pools":
			return providerResponse(map[string]any{"data": []any{}}), nil
		default:
			// The profiles listing can fail independently.
			res := providerResponse(map[string]any{})
			res.StatusCode = 429
			return res, nil
		}
	})}}
	var cursor Cursor
	for _, want := range []string{"1,2", "3,4", "5,6", "7,8", "9,10", "1,2"} {
		pages = nil
		b, err := reader.Discover(context.Background(), cursor)
		if IssueCode(err) != "RATE_LIMITED" || strings.Join(pages, ",") != want {
			t.Fatalf("pages %v, expected %s, err %v", pages, want, err)
		}
		cursor = b.Cursor
	}
	failPaper = true
	pages = nil
	b, err := reader.Discover(context.Background(), cursor)
	if err == nil || b.Cursor != cursor || strings.Join(pages, ",") != "3" {
		t.Fatalf("failed page advanced: %+v %v", b.Cursor, pages)
	}
}

func TestDiscoverKeepsProfilesWhenRankingIsUnavailable(t *testing.T) {
	reader := Reader{&http.Client{Transport: transport(func(req *http.Request) (*http.Response, error) {
		if req.URL.Host == "api.geckoterminal.com" {
			resp := providerResponse(nil)
			resp.StatusCode = 429
			return resp, nil
		}
		if req.URL.Path == "/token-profiles/latest/v1" {
			return providerResponse([]any{map[string]any{"chainId": "solana", "tokenAddress": sol}}), nil
		}
		return providerResponse([]any{map[string]any{"chainId": "solana", "pairAddress": Pool, "dexId": "orca", "baseToken": map[string]string{"address": sol}, "quoteToken": map[string]string{"address": usdc}}}), nil
	})}}
	b, err := reader.Discover(context.Background(), Cursor{})
	if IssueCode(err) != "RATE_LIMITED" || len(b.Events) != 1 || b.Events[0].Cohort != "latest_profiles" {
		t.Fatalf("lost healthy source: %+v %v", b, err)
	}
}

func TestDiscoverAdmitsVerifiedPaperProfileWhenOtherListingsFail(t *testing.T) {
	now := time.Now().UTC()
	created := now.Add(-time.Hour)
	key := func(s string) string { return strings.Repeat(s, 32) }
	reader := Reader{&http.Client{Transport: transport(func(req *http.Request) (*http.Response, error) {
		switch req.URL.Path {
		case "/api/v2/networks/solana/dexes/pumpswap/pools":
			if req.URL.Query().Get("sort") != "h24_tx_count_desc" {
				return nil, fmt.Errorf("wrong ranking: %s", req.URL)
			}
			var rows []any
			if req.URL.Query().Get("page") == "1" {
				for _, k := range []string{"A", "B", "C", "D", "E", "F", "G"} {
					rows = append(rows, map[string]any{"attributes": map[string]any{"address": key(k), "pool_created_at": created, "reserve_in_usd": "100000"}})
				}
			}
			return providerResponse(map[string]any{"data": rows}), nil
		case "/api/v2/networks/solana/pools", "/token-profiles/latest/v1":
			return nil, fmt.Errorf("listing unavailable")
		}
		var pairs []any
		for _, tc := range []struct {
			key, dex string
			cap      any
			usd      int
			at       time.Time
		}{
			{"A", "pumpswap", 100_000, 20_000, created},
			{"B", "pumpswap", nil, 100_000, created},
			{"C", "pumpswap", 50_000_001, 100_000, created},
			{"D", "orca", 250_000, 100_000, created},
			{"E", "pumpswap", 99_999, 100_000, created},
			{"F", "pumpswap", 250_000, 24_999, created},
			{"G", "pumpswap", 250_000, 100_000, now},
			{"Z", "pumpswap", 250_000, 100_000, created}, // absent from the ranking
		} {
			pairs = append(pairs, map[string]any{"chainId": "solana", "dexId": tc.dex, "pairAddress": key(tc.key),
				"baseToken": map[string]string{"address": key(tc.key)}, "quoteToken": map[string]string{"address": sol},
				"marketCap": tc.cap, "liquidity": map[string]int{"usd": tc.usd}, "pairCreatedAt": tc.at.UnixMilli()})
		}
		return providerResponse(map[string]any{"pairs": pairs}), nil
	})}}
	batch, err := reader.Discover(context.Background(), Cursor{})
	if err == nil || len(batch.Events) != 1 || batch.Events[0].Key != key("A") || batch.Events[0].Cohort != "paper_pumpswap" {
		t.Fatalf("unexpected Paper discoveries: %+v, %v", batch, err)
	}
}

func TestReferenceQuoteUsesFullOutputAndScreenRecordsFailedBuy(t *testing.T) {
	reference := Jupiter{Client: &http.Client{Transport: transport(func(req *http.Request) (*http.Response, error) {
		q := req.URL.Query()
		outAmount, floor := "2500", "2400"
		if q.Get("inputMint") == sol {
			if q.Get("amount") != "2500" {
				t.Fatalf("reference reverse input = %s", q.Get("amount"))
			}
			outAmount, floor = "999000", "998000"
		}
		return providerResponse(map[string]any{"inputMint": q.Get("inputMint"), "outputMint": q.Get("outputMint"), "inAmount": q.Get("amount"), "outAmount": outAmount, "otherAmountThreshold": floor, "requestId": q.Get("inputMint"), "swapMode": "ExactIn", "routePlan": []any{map[string]any{"swapInfo": map[string]string{"ammKey": "pool", "label": "router"}}}}), nil
	})}}
	batch, err := reference.Read(context.Background(), Cursor{})
	if err != nil || len(batch.Events) != 2 {
		t.Fatalf("reference quote pair: %v", err)
	}
	calls := 0
	offline := Jupiter{Client: &http.Client{Transport: transport(func(req *http.Request) (*http.Response, error) {
		calls++
		resp := providerResponse(map[string]string{"error": "rate limit reached"})
		resp.StatusCode = 429
		return resp, nil
	})}}
	batch, attempts, err := offline.roundTrip(context.Background(), sol, true)
	if calls != 1 || len(batch.Events) != 0 || len(attempts) != 1 || IssueCode(err) != "RATE_LIMITED" || attempts[0].HTTPStatus != 429 || attempts[0].Issue != "RATE_LIMITED" || !strings.Contains(string(attempts[0].Response), "rate limit reached") {
		t.Fatalf("failed buy: %+v %v", attempts, err)
	}
}
