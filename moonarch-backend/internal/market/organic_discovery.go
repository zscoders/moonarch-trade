package market

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"moonarch-backend/internal/paper"
	"moonarch-backend/internal/shield"
)

// OrganicAdmission records the observation that led discovery to a mint.
// The security worker independently captures its own point-in-time evidence.
type OrganicAdmission struct {
	StatsAt          time.Time `json:"statsAt"`
	BuyVolume        float64   `json:"buyVolume1h"`
	BuyOrganicVolume float64   `json:"buyOrganicVolume1h"`
	OrganicScore     *float64  `json:"organicScore,omitempty"`
}

func (j Jupiter) Discover(ctx context.Context, cursor Cursor) (Batch, error) {
	reader := Reader{Client: j.Client}
	now := time.Now().UTC()
	listingsDue := now.Unix() >= cursor.ListingsNext
	rayDue, orcaDue := now.Unix() >= cursor.RaydiumRetry, now.Unix() >= cursor.OrcaRetry
	trendDue, organicDue := listingsDue && now.Unix() >= cursor.TrendingNext, listingsDue && now.Unix() >= cursor.OrganicNext
	var organic, trending []Event
	var offset, trendOffset int
	var flowErr, trendErr error
	var raydium, orca []Event
	var rayPage int
	var orcaNext string
	var rayErr, orcaErr error
	var wg sync.WaitGroup
	if rayDue {
		wg.Go(func() { raydium, rayPage, rayErr = reader.raydiumPage(ctx, cursor.RaydiumPage) })
	}
	if orcaDue {
		wg.Go(func() { orca, orcaNext, orcaErr = reader.orcaPage(ctx, cursor.OrcaNext) })
	}
	if organicDue {
		wg.Go(func() { organic, offset, flowErr = j.organicPools(ctx, now, cursor.OrganicOffset) })
	}
	if trendDue {
		wg.Go(func() { trending, trendOffset, trendErr = j.trendingPools(ctx, now, cursor.TrendingOffset) })
	}
	b := Batch{Cursor: cursor}
	var listingErr error
	if listingsDue {
		b, listingErr = reader.Discover(ctx, cursor)
		b.Cursor.ListingsNext = now.Add(time.Minute).Unix()
		if listingErr != nil {
			b.Cursor.ListingsNext = now.Add(2 * time.Minute).Unix()
		}
	}
	wg.Wait()
	if organicDue && flowErr == nil {
		b.Events = append(b.Events, organic...)
		b.Cursor.OrganicNext = now.Add(5 * time.Minute).Unix()
		b.Cursor.OrganicOffset = offset
	}
	if trendDue && trendErr == nil {
		b.Events = append(b.Events, trending...)
		b.Cursor.TrendingNext = now.Add(2 * time.Minute).Unix()
		b.Cursor.TrendingOffset = trendOffset
	}
	if rayDue && rayErr == nil {
		b.Cursor.RaydiumRetry = 0
		b.Events = append(b.Events, raydium...)
		b.Cursor.RaydiumPage = rayPage
	}
	if orcaDue && orcaErr == nil {
		b.Cursor.OrcaRetry = 0
		b.Events = append(b.Events, orca...)
		b.Cursor.OrcaNext = orcaNext
	}
	if rayErr != nil {
		b.Cursor.RaydiumRetry = now.Add(time.Minute).Unix()
	}
	if orcaErr != nil {
		b.Cursor.OrcaRetry = now.Add(time.Minute).Unix()
	}
	combined := errors.Join(listingErr, flowErr, trendErr, rayErr, orcaErr)
	if combined == nil && (b.Cursor.OrcaRetry > now.Unix() || b.Cursor.RaydiumRetry > now.Unix()) ||
		combined != nil && (len(b.Events) > 0 || rayDue && rayErr == nil || orcaDue && orcaErr == nil) {
		b.Status = "PARTIAL"
	}
	return b, combined
}

func (j Jupiter) organicPools(ctx context.Context, now time.Time, offset int) ([]Event, int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://api.jup.ag/tokens/v2/tag?query=verified", nil)
	if err != nil {
		return nil, offset, err
	}
	if j.APIKey != "" {
		req.Header.Set("x-api-key", j.APIKey)
	}
	resp, err := j.Client.Do(req)
	if err != nil {
		return nil, offset, Issue("UNAVAILABLE")
	}
	defer resp.Body.Close()
	if err = statusError(resp.StatusCode); err != nil {
		return nil, offset, err
	}
	var tokens []struct {
		shield.TokenStats
		Mcap                           *float64
		MintAuthority, FreezeAuthority string
	}
	// The verified-token listing spans the entire chain and exceeds the 2 MiB
	// limit used for individual quotes, pairs and RPC replies.
	if err = readBoundedJSON(resp.Body, &tokens, 16<<20); err != nil {
		return nil, offset, err
	}
	admissions := map[string]*OrganicAdmission{}
	var mints []string
	for _, t := range tokens {
		s := t.Stats1h
		if !shield.ValidKey(t.ID) || t.ID == sol || t.ID == usdc || admissions[t.ID] != nil ||
			t.MintAuthority != "" || t.FreezeAuthority != "" || !paper.InMarketCapRange(t.Mcap) ||
			!paper.Fresh(t.UpdatedAt, now, 5*time.Minute) || s.BuyVolume == nil || s.BuyOrganicVolume == nil ||
			*s.BuyVolume <= 0 || *s.BuyOrganicVolume > *s.BuyVolume || 100*(*s.BuyOrganicVolume / *s.BuyVolume) < 60 {
			continue
		}
		mints = append(mints, t.ID)
		admissions[t.ID] = &OrganicAdmission{t.UpdatedAt, *s.BuyVolume, *s.BuyOrganicVolume, t.OrganicScore}
	}
	if len(mints) == 0 {
		return nil, 0, nil
	}
	// DEX Screener allows up to 30 addresses per token lookup. Rotate larger
	// lists in stable mint order so a high-volume mint cannot monopolize it.
	sort.Strings(mints)
	if offset < 0 || offset >= len(mints) {
		offset = 0
	}
	selected := make([]string, 0, min(len(mints), 30))
	allowed := map[string]bool{}
	for i := 0; i < cap(selected); i++ {
		mint := mints[(offset+i)%len(mints)]
		selected = append(selected, mint)
		allowed[mint] = true
	}
	var pairs []json.RawMessage
	reader := Reader{Client: j.Client}
	if err = reader.get(ctx, dexURL+"tokens/v1/solana/"+strings.Join(selected, ","), &pairs); err != nil {
		return nil, offset, err
	}
	var events []Event
	seen := map[string]bool{}
	for _, raw := range pairs {
		var p shield.Pair
		if json.Unmarshal(raw, &p) != nil || p.ChainID != "solana" || !allowed[p.BaseToken.Address] ||
			(p.DexID != "pumpswap" && p.DexID != "orca") || !shield.ValidKey(p.PairAddress) || seen[p.PairAddress] ||
			!shield.ValidKey(p.QuoteToken.Address) || p.BaseToken.Address == p.QuoteToken.Address ||
			!paper.InMarketCapRange(p.MarketCap) || p.Liquidity.USD == nil || *p.Liquidity.USD < shield.LiquidityFloor(shield.Version, p.MarketCap) ||
			p.PairCreatedAt <= 0 || now.Sub(time.UnixMilli(p.PairCreatedAt)) < paper.MinPoolAge {
			continue
		}
		seen[p.PairAddress] = true
		events = append(events, Event{Key: p.PairAddress, Kind: "pool.discovered", Cohort: "organic_flow", Organic: admissions[p.BaseToken.Address], Payload: raw})
	}
	return events, (offset + len(selected)) % len(mints), nil
}
