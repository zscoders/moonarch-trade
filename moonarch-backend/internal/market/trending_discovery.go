package market

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"moonarch-backend/internal/paper"
	"moonarch-backend/internal/shield"
)

type TrendingAdmission struct {
	Rank         int       `json:"trendingRank"`
	StatsAt      time.Time `json:"statsAt"`
	PairAt       time.Time `json:"pairAt"`
	MarketCap    float64   `json:"jupiterMarketCapUsd"`
	PriceChange  float64   `json:"jupiterChange5mPct"`
	Buys         int64     `json:"jupiterBuys5m"`
	Sells        int64     `json:"jupiterSells5m"`
	DexChange24h *float64  `json:"dexChange24hPct,omitempty"`
}

// Admit observed momentum to the screening queue before applying entry gates.
func (j Jupiter) trendingPools(ctx context.Context, interval string, offset int) ([]Event, int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://api.jup.ag/tokens/v2/toptrending/"+interval+"?limit=100", nil)
	if err != nil {
		return nil, offset, err
	}
	if j.APIKey != "" {
		req.Header.Set("x-api-key", j.APIKey)
	}
	var tokens []struct {
		ID        string
		Mcap      *float64
		UpdatedAt time.Time
		Stats5m   struct {
			PriceChange       *float64
			NumBuys, NumSells *int64
		}
	}
	if err = fetch(j.Client, req, &tokens); err != nil {
		return nil, offset, err
	}
	listedAt := time.Now().UTC()
	admissions := map[string]*TrendingAdmission{}
	mints := make([]string, 0, 30)
	tokens = tokens[:min(100, len(tokens))]
	if offset < 0 || offset >= len(tokens) {
		offset = 0
	}
	for step := range len(tokens) {
		i := (step + offset) % len(tokens)
		t := tokens[i]
		s := t.Stats5m
		if !shield.ValidKey(t.ID) || t.ID == usdc || t.ID == sol || admissions[t.ID] != nil || !shield.InTargetCapRange(t.Mcap) ||
			!paper.Fresh(t.UpdatedAt, listedAt, 5*time.Minute) ||
			s.PriceChange == nil || *s.PriceChange <= 0 || s.NumSells == nil || *s.NumSells < 0 || s.NumBuys == nil || *s.NumBuys <= *s.NumSells {
			continue
		}
		admissions[t.ID] = &TrendingAdmission{Rank: i + 1, StatsAt: t.UpdatedAt, MarketCap: *t.Mcap, PriceChange: *s.PriceChange, Buys: *s.NumBuys, Sells: *s.NumSells}
		mints = append(mints, t.ID)
		if len(mints) == 30 {
			break
		}
	}
	if len(mints) == 0 {
		return nil, 0, nil
	}
	req, err = http.NewRequestWithContext(ctx, http.MethodGet, dexURL+"tokens/v1/solana/"+strings.Join(mints, ","), nil)
	if err != nil {
		return nil, offset, err
	}
	resp, err := j.dexClient().Do(req)
	if err != nil {
		return nil, offset, Issue("UNAVAILABLE")
	}
	defer resp.Body.Close()
	if err = statusError(resp.StatusCode); err != nil {
		return nil, offset, err
	}
	received := time.Now().UTC()
	at, err := observedTime(resp.Header, received)
	if err != nil || !paper.Fresh(at, received, 5*time.Minute) {
		return nil, offset, Issue("STALE_OR_INVALID_PAIR_TIME")
	}
	var pairs []json.RawMessage
	if err = readJSON(resp.Body, &pairs); err != nil {
		return nil, offset, err
	}
	best := map[string]Event{}
	depth := map[string]float64{}
	supportedDepth := map[string]bool{}
	for _, raw := range pairs {
		var p shield.Pair
		if json.Unmarshal(raw, &p) != nil || p.ChainID != "solana" || p.DexID == "" || !shield.ValidKey(p.PairAddress) || !shield.ValidKey(p.QuoteToken.Address) ||
			p.BaseToken.Address == p.QuoteToken.Address || !shield.InTargetCapRange(p.MarketCap) ||
			p.Liquidity.USD == nil || *p.Liquidity.USD <= 0 {
			continue
		}
		mint := p.BaseToken.Address
		a := admissions[mint]
		supported := (p.DexID == "pumpswap" || p.DexID == "orca") && *p.Liquidity.USD >= shield.LiquidityFloor(shield.Version, p.MarketCap)
		// The daily list can stay elevated through a reversal. Queue only
		// supported pools where DEX still observes buying and a rising price.
		change24h := p.PriceChange["h24"]
		if interval == "24h" {
			flow := p.Txns["m5"]
			if !supported || change24h <= 0 || p.PriceChange["m5"] <= 0 || flow.Buys == nil || flow.Sells == nil || *flow.Sells < 0 || *flow.Buys <= *flow.Sells {
				continue
			}
		}
		if a == nil || (supportedDepth[mint] && !supported) {
			continue
		}
		if supported == supportedDepth[mint] && (*p.Liquidity.USD < depth[mint] || (*p.Liquidity.USD == depth[mint] && p.PairAddress >= best[mint].Key)) {
			continue
		}
		a.PairAt = at
		if interval == "24h" {
			a.DexChange24h = &change24h
		}
		best[mint] = Event{Key: p.PairAddress, Kind: "pool.discovered", Cohort: "jupiter_trending_" + interval, Trending: a, Payload: raw}
		depth[mint] = *p.Liquidity.USD
		supportedDepth[mint] = supported
	}
	events := make([]Event, 0, len(mints))
	next := 0
	for _, mint := range mints {
		next = admissions[mint].Rank % len(tokens)
		if ev, ok := best[mint]; ok {
			events = append(events, ev)
		}
	}
	return events, next, nil
}
