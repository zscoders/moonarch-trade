package market

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"moonarch-backend/internal/paper"
	"moonarch-backend/internal/shield"
)

var address = regexp.MustCompile("^[1-9A-HJ-NP-Za-km-z]{32,44}$")

const dexURL = "https://api.dexscreener.com/"

// Each listing can contribute discoveries even if another listing is unavailable.
func (r Reader) Discover(ctx context.Context, cursor Cursor) (Batch, error) {
	now := time.Now().UTC()
	firstPage := cursor.PaperPage
	if firstPage < 1 || firstPage > 9 || firstPage%2 == 0 {
		firstPage = 1
	}
	var mature, pump Batch
	var matureErr, pumpErr error
	var wg sync.WaitGroup
	wg.Go(func() { mature, matureErr = r.rankedPools(ctx, now, matureListing, 1) })
	wg.Go(func() { pump, pumpErr = r.rankedPools(ctx, now, paperListing, firstPage) })
	profiles, err := r.latestProfiles(ctx)
	wg.Wait()
	profiles.Events = append(profiles.Events, mature.Events...)
	profiles.Events = append(profiles.Events, pump.Events...)
	profiles.Cursor = cursor
	if pumpErr == nil {
		profiles.Cursor.PaperPage = (firstPage+1)%10 + 1
	}
	return profiles, errors.Join(err, matureErr, pumpErr)
}

func (r Reader) get(ctx context.Context, url string, target any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "moonarch.trade/1.0 (+https://moonarch.trade)")
	req.Header.Set("User-Agent", "moonarch.trade/1.0 (+https://moonarch.trade)")
	req.Header.Set("Accept", "application/json")
	return fetch(r.Client, req, target)
}

func (r Reader) latestProfiles(ctx context.Context) (Batch, error) {
	var profiles []struct{ ChainID, TokenAddress string }
	if err := r.get(ctx, dexURL+"token-profiles/latest/v1", &profiles); err != nil {
		return Batch{}, err
	}
	mints := make([]string, 0, 30)
	seen := map[string]bool{}
	for _, p := range profiles {
		if p.ChainID == "solana" && address.MatchString(p.TokenAddress) && !seen[p.TokenAddress] {
			seen[p.TokenAddress] = true
			mints = append(mints, p.TokenAddress)
			if len(mints) == cap(mints) {
				break
			}
		}
	}
	if len(mints) == 0 {
		return Batch{}, nil
	}
	var pairs []json.RawMessage
	if err := r.get(ctx, dexURL+"tokens/v1/solana/"+strings.Join(mints, ","), &pairs); err != nil {
		return Batch{}, err
	}
	var batch Batch
	for _, raw := range pairs {
		var p struct {
			ChainID, PairAddress, DexID string
			BaseToken, QuoteToken       struct{ Address string }
		}
		if json.Unmarshal(raw, &p) != nil {
			return Batch{}, Issue("INVALID_RESPONSE")
		}
		if p.ChainID != "solana" || !seen[p.BaseToken.Address] || !address.MatchString(p.PairAddress) || !address.MatchString(p.QuoteToken.Address) || p.DexID == "" {
			continue
		}
		batch.Events = append(batch.Events, Event{Key: p.PairAddress, Kind: "pool.discovered", Payload: raw, Cohort: "latest_profiles"})
		if len(batch.Events) >= 64 {
			break
		}
	}
	return batch, nil
}

const minPoolLiquidity = 1_000_000
const minPoolAge = 7 * 24 * time.Hour

type poolListing struct {
	cohort, path, sortBy string
	minAge               time.Duration
	minLiquidity         float64
}

var matureListing = poolListing{"mature_liquid", "pools", "h24_volume_usd_desc", minPoolAge, minPoolLiquidity}
var paperListing = poolListing{"paper_pumpswap", "dexes/pumpswap/pools", "h24_tx_count_desc", paper.MinPoolAge, shield.SmallCapLiquidityFloor}

// Reconcile ranked pool addresses with DEX Screener before admission.
// Carry at most one pool per base mint so a common asset cannot fill the cohort.
func (r Reader) rankedPools(ctx context.Context, now time.Time, listing poolListing, firstPage int) (Batch, error) {
	cutoff := now.Add(-listing.minAge)
	var ranked []string
	seen := map[string]bool{}
	var rankErr error
	for page := firstPage; page < firstPage+2; page++ {
		var result struct {
			Data []struct {
				Attributes struct {
					Address string
					Created string `json:"pool_created_at"`
					Reserve string `json:"reserve_in_usd"`
				}
			}
		}
		rankErr = r.get(ctx, "https://api.geckoterminal.com/api/v2/networks/solana/"+listing.path+"?page="+strconv.Itoa(page)+"&sort="+listing.sortBy, &result)
		if rankErr != nil {
			break
		}
		for _, row := range result.Data {
			p := row.Attributes
			created, err := time.Parse(time.RFC3339, p.Created)
			liquidity, parseErr := strconv.ParseFloat(p.Reserve, 64)
			if err != nil || created.IsZero() || created.After(cutoff) || parseErr != nil || math.IsNaN(liquidity) || math.IsInf(liquidity, 0) || liquidity < listing.minLiquidity || !address.MatchString(p.Address) || seen[p.Address] {
				continue
			}
			seen[p.Address] = true
			ranked = append(ranked, p.Address)
		}
	}
	pairs := make(map[string]json.RawMessage)
	for start := 0; start < len(ranked); start += 30 {
		var result struct{ Pairs []json.RawMessage }
		end := min(start+30, len(ranked))
		if err := r.get(ctx, dexURL+"latest/dex/pairs/solana/"+strings.Join(ranked[start:end], ","), &result); err != nil {
			rankErr = err
			break
		}
		for _, raw := range result.Pairs {
			var p shield.Pair
			if json.Unmarshal(raw, &p) != nil || p.ChainID != "solana" || !seen[p.PairAddress] || !address.MatchString(p.BaseToken.Address) || !address.MatchString(p.QuoteToken.Address) || p.BaseToken.Address == usdc || p.BaseToken.Address == p.QuoteToken.Address || p.DexID == "" || p.PairCreatedAt <= 0 || time.UnixMilli(p.PairCreatedAt).After(cutoff) || p.Liquidity.USD == nil || *p.Liquidity.USD < listing.minLiquidity {
				continue
			}
			if listing.cohort == paperListing.cohort && (p.DexID != "pumpswap" || p.BaseToken.Address == sol || !paper.InMarketCapRange(p.MarketCap) || *p.Liquidity.USD < shield.LiquidityFloor(shield.Version, p.MarketCap)) {
				continue
			}
			pairs[p.PairAddress] = raw
		}
	}
	var batch Batch
	mints := map[string]bool{}
	for _, key := range ranked {
		raw, ok := pairs[key]
		if !ok {
			continue
		}
		var p shield.Pair
		if json.Unmarshal(raw, &p) != nil || mints[p.BaseToken.Address] {
			continue
		}
		mints[p.BaseToken.Address] = true
		batch.Events = append(batch.Events, Event{Key: key, Kind: "pool.discovered", Payload: raw, Cohort: listing.cohort})
		if listing.cohort != paperListing.cohort && len(batch.Events) == 8 {
			break
		}
	}
	return batch, rankErr
}
