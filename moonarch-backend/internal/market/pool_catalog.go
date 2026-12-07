package market

import (
	"context"
	"encoding/json"
	"net/url"
	"strconv"
	"strings"

	"moonarch-backend/internal/shield"
)

// The catalogue provides addresses. DEX Screener supplies the archived pair
// identity and market data; the security worker independently verifies the pool.
func (r Reader) catalogPairs(ctx context.Context, dex string, keys []string) ([]Event, error) {
	var events []Event
	seen := make(map[string]bool)
	for start := 0; start < len(keys); start += 30 {
		wanted := make(map[string]bool)
		var addresses []string
		for _, key := range keys[start:min(start+30, len(keys))] {
			if shield.ValidKey(key) && !seen[key] {
				wanted[key] = true
				seen[key] = true
				addresses = append(addresses, key)
			}
		}
		if len(addresses) == 0 {
			continue
		}
		var response struct{ Pairs []json.RawMessage }
		if err := r.get(ctx, dexURL+"latest/dex/pairs/solana/"+strings.Join(addresses, ","), &response); err != nil {
			return nil, err
		}
		for _, raw := range response.Pairs {
			var p shield.Pair
			if json.Unmarshal(raw, &p) != nil || !wanted[p.PairAddress] || p.ChainID != "solana" || p.DexID != dex ||
				!shield.ValidKey(p.BaseToken.Address) || !shield.ValidKey(p.QuoteToken.Address) || p.BaseToken.Address == p.QuoteToken.Address {
				continue
			}
			delete(wanted, p.PairAddress)
			events = append(events, Event{Key: p.PairAddress, Kind: "pool.discovered", Cohort: dex + "_catalog", Payload: raw})
		}
	}
	return events, nil
}

func (r Reader) raydiumPage(ctx context.Context, page int) ([]Event, int, error) {
	if page < 1 {
		page = 1
	}
	var result struct {
		Success bool
		Data    struct {
			Data        []struct{ ID string }
			HasNextPage *bool
		}
	}
	err := r.get(ctx, "https://api-v3.raydium.io/pools/info/list?poolType=all&poolSortField=volume24h&sortType=desc&pageSize=60&page="+strconv.Itoa(page), &result)
	if err != nil {
		return nil, page, err
	}
	if !result.Success || result.Data.HasNextPage == nil {
		return nil, page, Issue("INVALID_RESPONSE")
	}
	keys := make([]string, 0, len(result.Data.Data))
	for _, p := range result.Data.Data {
		keys = append(keys, p.ID)
	}
	events, err := r.catalogPairs(ctx, "raydium", keys)
	if err != nil {
		return nil, page, err
	}
	if !*result.Data.HasNextPage {
		return events, 1, nil
	}
	return events, page + 1, nil
}

func (r Reader) orcaPage(ctx context.Context, cursor string) ([]Event, string, error) {
	var result struct {
		Data []struct{ Address string }
		Meta struct{ Cursor *struct{ Next string } }
	}
	endpoint := "https://api.orca.so/v2/solana/pools?size=60"
	if cursor != "" {
		endpoint += "&next=" + url.QueryEscape(cursor)
	}
	if err := r.get(ctx, endpoint, &result); err != nil {
		return nil, cursor, err
	}
	if result.Data == nil || result.Meta.Cursor == nil || (cursor != "" && cursor == result.Meta.Cursor.Next) {
		return nil, cursor, Issue("INVALID_RESPONSE")
	}
	keys := make([]string, 0, len(result.Data))
	for _, p := range result.Data {
		keys = append(keys, p.Address)
	}
	events, err := r.catalogPairs(ctx, "orca", keys)
	if err != nil {
		return nil, cursor, err
	}
	return events, result.Meta.Cursor.Next, nil
}
