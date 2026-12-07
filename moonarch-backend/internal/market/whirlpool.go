package market

import (
	"context"
	"crypto/sha256"
	"time"

	"moonarch-backend/internal/shield"
)

// Only the first bounded index page is used. Truncation remains explicit even
// when every sampled position happens to be locked.
func (s Screener) whirlpoolPositions(ctx context.Context, ep, pool string, slot uint64) (*shield.PositionInventory, error) {
	if s.HeliusKey != "" {
		ep = s.heliusURL()
	}
	if err := s.Solana.verify(ctx, ep); err != nil {
		return nil, err
	}
	disc := sha256.Sum256([]byte("account:Position"))
	cfg := map[string]any{"encoding": "base64", "commitment": "finalized", "minContextSlot": slot, "withContext": true, "limit": 256,
		"filters": []any{map[string]any{"memcmp": map[string]any{"offset": 0, "bytes": shield.PublicKey(disc[:8])}}, map[string]any{"memcmp": map[string]any{"offset": 8, "bytes": pool}}}}
	var page struct {
		Context struct{ Slot uint64 }
		Value   struct {
			Accounts []struct {
				Pubkey  string
				Account shield.Account
			}
			PaginationKey string
		}
	}
	if err := s.Solana.rpc(ctx, ep, "getProgramAccountsV2", []any{shield.WhirlpoolProgram, cfg}, &page); err != nil {
		return nil, err
	}
	if page.Context.Slot < slot || page.Context.Slot == 0 || page.Value.Accounts == nil || len(page.Value.Accounts) > 256 {
		return nil, Issue("INVALID_RESPONSE")
	}
	i := &shield.PositionInventory{Pool: pool, ScanSlot: page.Context.Slot, Complete: page.Value.PaginationKey == ""}
	seen := map[string]bool{}
	var keys []string
	for _, row := range page.Value.Accounts {
		if seen[row.Pubkey] || !shield.ValidKey(row.Pubkey) {
			return nil, Issue("INVALID_RESPONSE")
		}
		seen[row.Pubkey] = true
		funded, valid := shield.PositionFunded(&row.Account, pool)
		if !valid {
			return nil, Issue("INVALID_RESPONSE")
		}
		if !funded {
			continue
		}
		if len(keys)+2 > min(96, accountReadLimit(ep)) {
			i.Complete = false
			break
		}
		lock, ok := shield.PositionLockAddress(row.Pubkey)
		if !ok {
			return nil, Issue("INVALID_RESPONSE")
		}
		keys = append(keys, row.Pubkey, lock)
		i.Positions = append(i.Positions, row.Pubkey)
	}
	if len(keys) > 0 {
		bank, err := s.Solana.accounts(ctx, ep, keys, i.ScanSlot)
		if err != nil {
			return nil, err
		}
		i.Bank = bank
	}
	i.At = time.Now().UTC()
	return i, nil
}
