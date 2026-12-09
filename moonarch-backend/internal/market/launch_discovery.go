package market

import (
	"context"
	"encoding/json"
	"errors"
	"sort"
	"time"

	"moonarch-backend/internal/paper"
	"moonarch-backend/internal/shield"
)

// DEX Screener may index a newly listed pool on a later poll.
type LaunchCursor struct {
	Next    int64            `json:"next"`
	Pending map[string]int64 `json:"pending,omitempty"`
}

func (r Reader) launchPools(ctx context.Context, now time.Time, previous *LaunchCursor) ([]Event, *LaunchCursor, error) {
	next := &LaunchCursor{Next: now.Add(time.Minute).Unix(), Pending: map[string]int64{}}
	if previous != nil {
		for key, created := range previous.Pending {
			if shield.ValidKey(key) && paper.Fresh(time.Unix(created, 0), now, paper.MinPoolAge) {
				next.Pending[key] = created
			}
		}
	}
	var listing struct {
		Data []struct {
			Attributes struct {
				Address string
				Created time.Time `json:"pool_created_at"`
			}
			Relationships struct {
				Dex struct{ Data struct{ ID string } }
			}
		}
	}
	listErr := r.get(ctx, "https://api.geckoterminal.com/api/v2/networks/solana/new_pools?page=1", &listing)
	if listErr == nil && listing.Data == nil {
		listErr = Issue("INVALID_RESPONSE")
	}
	for _, item := range listing.Data {
		a := item.Attributes
		if listErr == nil && item.Relationships.Dex.Data.ID == "pumpswap" && shield.ValidKey(a.Address) && paper.Fresh(a.Created, now, paper.MinPoolAge) {
			next.Pending[a.Address] = a.Created.Unix()
		}
	}
	keys := make([]string, 0, len(next.Pending))
	for key := range next.Pending {
		keys = append(keys, key)
	}
	sort.Slice(keys, func(i, j int) bool {
		if next.Pending[keys[i]] == next.Pending[keys[j]] {
			return keys[i] < keys[j]
		}
		return next.Pending[keys[i]] > next.Pending[keys[j]]
	})
	// Bound both the persisted backlog and the DEX lookup to one batch.
	for _, key := range keys[min(30, len(keys)):] {
		delete(next.Pending, key)
	}
	pairs, dexErr := r.catalogPairs(ctx, "pumpswap", keys[:min(30, len(keys))])
	var events []Event
	for _, event := range pairs {
		var pair shield.Pair
		if json.Unmarshal(event.Payload, &pair) != nil || pair.PairCreatedAt <= 0 {
			continue
		}
		delete(next.Pending, event.Key)
		if !paper.Fresh(time.UnixMilli(pair.PairCreatedAt), now, paper.MinPoolAge) || pair.BaseToken.Address == sol || pair.BaseToken.Address == usdc {
			continue
		}
		event.Cohort = "new_pumpswap"
		events = append(events, event)
	}
	return events, next, errors.Join(listErr, dexErr)
}
