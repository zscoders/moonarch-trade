// Package market reads reference market data. It has no transaction transport.
package market

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net/http"
	"strconv"
	"time"
)

const (
	Pool     = "Czfq3xZZDmsdGdUyrNLtRhGc47cXcZtLG4crryfu44zE"
	Endpoint = "https://api.dexscreener.com/latest/dex/pairs/solana/" + Pool
	sol      = "So11111111111111111111111111111111111111112"
	usdc     = "EPjFWdd5AufqSSqeM2qN1xzybapC8G4wEGGkZwyTDt1v"
	Interval = 30 * time.Second
	MaxAge   = 90 * time.Second
)

type Flow struct {
	Buys  *int64 `json:"buys"`
	Sells *int64 `json:"sells"`
}

type Snapshot struct {
	Raw          json.RawMessage `json:"-"`
	PriceUSD     string          `json:"priceUsd"`
	LiquidityUSD *float64        `json:"liquidityUsd"`
	Volume24h    *float64        `json:"volume24h"`
	Change24h    *float64        `json:"change24h"`
	Flow         map[string]Flow `json:"flow"`
	ObservedAt   time.Time       `json:"observedAt"`
}

type Reader struct {
	Client *http.Client
}

func (r Reader) Read(ctx context.Context) (Snapshot, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, Endpoint, nil)
	if err != nil {
		return Snapshot{}, err
	}
	resp, err := r.Client.Do(req)
	if err != nil {
		return Snapshot{}, err
	}
	defer resp.Body.Close()
	if err := statusError(resp.StatusCode); err != nil {
		return Snapshot{}, err
	}
	var feed struct{ Pairs []json.RawMessage }
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return Snapshot{}, err
	}
	if err := json.Unmarshal(body, &feed); err != nil {
		return Snapshot{}, err
	}
	for _, raw := range feed.Pairs {
		var p struct {
			ChainID, DexID, PairAddress, PriceUSD string
			BaseToken, QuoteToken                 struct{ Address string }
			Liquidity                             struct{ USD *float64 }
			Volume, PriceChange                   map[string]*float64
			Txns                                  map[string]Flow
		}
		if err := json.Unmarshal(raw, &p); err != nil {
			return Snapshot{}, err
		}
		if p.ChainID != "solana" || p.DexID != "orca" || p.PairAddress != Pool || p.BaseToken.Address != sol || p.QuoteToken.Address != usdc {
			continue
		}
		price, err := strconv.ParseFloat(p.PriceUSD, 64)
		if err != nil || price <= 0 || math.IsInf(price, 0) || math.IsNaN(price) {
			return Snapshot{}, errors.New("invalid provider price")
		}
		// DEX Screener has no tick time. Bound freshness by HTTP observation and cache age.
		observed, err := observedTime(resp.Header, time.Now().UTC())
		if err != nil {
			return Snapshot{}, err
		}
		return Snapshot{PriceUSD: p.PriceUSD, LiquidityUSD: p.Liquidity.USD, Volume24h: p.Volume["h24"], Change24h: p.PriceChange["h24"], Flow: p.Txns, ObservedAt: observed, Raw: raw}, nil
	}
	return Snapshot{}, errors.New("expected SOL/USDC pool unavailable")
}

func snapshotDigest(s Snapshot) [32]byte {
	s.ObservedAt = time.Time{}
	raw, _ := json.Marshal(s)
	return sha256.Sum256(raw)
}

func observedTime(header http.Header, observed time.Time) (time.Time, error) {

	if age := header.Get("Age"); age != "" {
		seconds, err := strconv.ParseUint(age, 10, 32)
		if err != nil {
			return time.Time{}, errors.New("invalid provider cache age")
		}
		observed = observed.Add(-time.Duration(seconds) * time.Second)
	}
	if date, err := http.ParseTime(header.Get("Date")); err == nil && date.Before(observed) {
		observed = date
	}
	return observed, nil
}
