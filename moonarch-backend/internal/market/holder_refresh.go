package market

import (
	"context"
	"net/http"
	"slices"
	"strconv"

	"moonarch-backend/internal/shield"
)

func (s Screener) captureHolders(ctx context.Context, ep string, c shield.Candidate, e *shield.Evidence, program string) (shield.Holdings, error) {
	rpc := s.Solana
	mint, minSlot := c.Pair.BaseToken.Address, e.Chain.Slot
	var h shield.Holdings
	var err error
	source := rpcProvider(ep)
	e.HolderScanProvider = source
	if s.HeliusKey == "" {
		h, err = rpc.holders(ctx, ep, mint, program, minSlot)
	} else {
		helius := s.heliusURL()
		e.HolderScanProvider = "helius-mainnet"
		if err = rpc.verify(ctx, helius); err == nil {
			h, err = rpc.heliusHolders(ctx, helius, mint, program, minSlot)
			// Keep the original base RPC for fallback if Helius is inaccessible.
			if err == nil || IssueCode(err) == "HOLDER_SCAN_INCOMPLETE" {
				ep, source = helius, "helius-mainnet"
			}
		}
	}
	if err == nil {
		h.Provider = e.HolderScanProvider
		// Record the mint observation separately when the index is at a newer slot.
		if supply, ok := shield.PublicMintSupply(mint, e.Chain.Values[mint]); ok {
			h.MintSupply, h.MintSupplySlot = strconv.FormatUint(supply, 10), e.Chain.Slot
			remaining := supply
			for _, row := range h.Rows {
				amount, _ := strconv.ParseUint(row.Amount, 10, 64) // decoded from uint64
				if amount > remaining {
					h.Mode = "partial"
					break
				}
				remaining -= amount
			}
			if remaining != 0 {
				h.Mode = "partial"
			}
		} else {
			h.Mode = "partial"
			e.Issues["holderSupply"] = "HOLDER_SUPPLY_UNKNOWN"
		}
		return h, nil
	}
	e.Issues["holderScan"] = IssueCode(err)
	// Address lists are only hints. Re-read the mint and selected accounts
	// together so every archived amount and delegate comes from a single bank.
	var seed int64
	var keys []string
	var seedErr error
	if s.KnownHolders != nil {
		seed, keys, seedErr = s.KnownHolders(ctx, mint)
	}
	addressSource := "screen-archive"
	if seedErr != nil || len(keys) == 0 {
		keys, seedErr = publicHolderKeys(ctx, rpc.client, mint, program)
		seed = 0
		addressSource = "rugcheck"
	}
	if seedErr == nil && len(keys) > 0 {
		vault := ""
		pool := e.Chain.Values[c.Pair.PairAddress]
		p, ok := shield.DecodePool(pool)
		if c.Pair.DexID == "orca" {
			p, ok = shield.DecodeWhirlpool(pool, c.Pair)
		}
		if ok && p.Base == mint && p.Quote == c.Pair.QuoteToken.Address {
			vault = p.BaseVault
		}
		if vault != "" && !slices.Contains(keys[:min(len(keys), accountReadLimit(ep)-1)], vault) {
			keys = append([]string{vault}, keys...)
		}
		keys = keys[:min(len(keys), accountReadLimit(ep)-1)]
		h, seedErr = rpc.refreshHolders(ctx, ep, mint, program, minSlot, seed, keys)
		if seedErr == nil {
			h.Provider = source
			h.AddressSource = addressSource
			return h, nil
		}
	}
	if seedErr != nil {
		e.Issues["holderRefresh"] = IssueCode(seedErr)
	}
	h, err = rpc.largest(ctx, ep, mint, program, minSlot)
	if err != nil {
		e.Issues["largest"] = IssueCode(err)
		if p, ok := shield.DecodePool(e.Chain.Values[c.Pair.PairAddress]); ok && p.Base == mint && p.Quote == c.Pair.QuoteToken.Address {
			h, err = rpc.creatorHoldings(ctx, ep, p, c.Pair.PairAddress, e.Chain)
		}
	}
	h.Provider = source
	return h, err
}

// Use the bounded indexed query. Only combine pages from one finalized bank.
func (s *Solana) heliusHolders(ctx context.Context, ep, mint, program string, minSlot uint64) (shield.Holdings, error) {
	const maxAccounts = 4096
	cfg := holderFilters(mint, minSlot)
	cfg["limit"] = maxAccounts
	var rows []programAccount
	var slot uint64
	used := map[string]bool{}
	emptyPages := 0
	for {
		var page struct {
			Context struct{ Slot uint64 }
			Value   struct {
				Accounts      []programAccount
				PaginationKey string
			}
		}
		err := s.rpc(ctx, ep, "getProgramAccountsV2", []any{program, cfg}, &page)
		if IssueCode(err) == "RPC_METHOD_UNSUPPORTED" && len(rows) == 0 {
			return s.holders(ctx, ep, mint, program, minSlot)
		}
		if err != nil {
			return shield.Holdings{}, err
		}
		p := page.Value
		if page.Context.Slot < minSlot || page.Context.Slot == 0 || (slot != 0 && page.Context.Slot != slot) ||
			p.Accounts == nil || len(rows)+len(p.Accounts) > maxAccounts {
			return shield.Holdings{}, Issue("HOLDER_SCAN_INCOMPLETE")
		}
		slot = page.Context.Slot
		rows = append(rows, p.Accounts...)
		if p.PaginationKey == "" {
			return decodeHolders(rows, mint, program, slot, minSlot)
		}
		if len(rows) == maxAccounts && !used[p.PaginationKey] {
			// A populated page at capacity cannot prove full inventory. Start
			// over with one bounded, finalized response from the mint index.
			h, err := s.holders(ctx, ep, mint, program, slot)
			if err != nil {
				return shield.Holdings{}, Issue("HOLDER_SCAN_INCOMPLETE")
			}
			h.AddressSource = "getProgramAccounts"
			return h, nil
		}
		// Filtered scans can return an empty slice with a continuation key.
		// Only the absent cursor proves the scan reached the end of the index.
		if len(p.Accounts) == 0 {
			emptyPages++
		}
		if emptyPages > 2 || used[p.PaginationKey] {
			return shield.Holdings{}, Issue("HOLDER_SCAN_INCOMPLETE")
		}
		used[p.PaginationKey] = true
		cfg["paginationKey"] = p.PaginationKey
		cfg["limit"] = maxAccounts - len(rows)
	}
}

// Re-read candidate accounts and the mint in one finalized RPC response. Historical
// addresses are hints only. Matching the whole public supply proves coverage of
// positive balances even when an old account closed or a new empty account exists.
func (s *Solana) refreshHolders(ctx context.Context, ep, mint, program string, minSlot uint64, seed int64, keys []string) (shield.Holdings, error) {
	if seed < 0 || len(keys) == 0 || len(keys) >= accountReadLimit(ep) {
		return shield.Holdings{}, Issue("HOLDER_SEED_UNAVAILABLE")
	}
	seen := map[string]bool{mint: true}
	for _, k := range keys {
		if !shield.ValidKey(k) || seen[k] {
			return shield.Holdings{}, Issue("INVALID_RESPONSE")
		}
		seen[k] = true
	}
	a, err := s.accounts(ctx, ep, append([]string{mint}, keys...), minSlot)
	if err != nil {
		return shield.Holdings{}, err
	}
	m := a.Values[mint]
	supply, ok := shield.PublicMintSupply(mint, m)
	if !ok || m.Owner != program {
		return shield.Holdings{}, Issue("HOLDER_SUPPLY_UNKNOWN")
	}
	h := shield.Holdings{Slot: a.Slot, SeedSnapshot: seed, MintSupplySlot: a.Slot, MintSupply: strconv.FormatUint(supply, 10), Mode: "partial"}
	var total uint64
	for _, key := range keys {
		account := a.Values[key]
		if account == nil {
			continue // closed since the address was indexed
		}
		row, ok := holderRow(key, account, program, mint)
		amount, err := strconv.ParseUint(row.Amount, 10, 64)
		if !ok || account.Executable || !shield.ValidKey(row.Owner) || err != nil || amount > supply-total {
			return shield.Holdings{}, Issue("INVALID_RESPONSE")
		}
		if row.Delegate != "" {
			if _, err := strconv.ParseUint(row.Delegated, 10, 64); err != nil || !shield.ValidKey(row.Delegate) {
				return shield.Holdings{}, Issue("INVALID_RESPONSE")
			}
		}
		total += amount
		h.Rows = append(h.Rows, row)
	}
	if len(h.Rows) == 0 {
		return shield.Holdings{}, Issue("HOLDER_SEED_UNAVAILABLE")
	}
	if total == supply {
		h.Mode = "complete"
	}
	return h, nil
}

// PublicNode allows ten accounts per mainnet getMultipleAccounts call. The
// standard Solana limit on a configured endpoint is one hundred.
func accountReadLimit(ep string) int {
	if ep == publicRPC {
		return 10
	}
	return 100
}

func publicHolderKeys(ctx context.Context, client *http.Client, mint, program string) ([]string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://api.rugcheck.xyz/v1/tokens/"+mint+"/report", nil)
	if err != nil {
		return nil, err
	}
	var report struct {
		Mint, TokenProgram string
		TopHolders         []struct{ Address string }
	}
	if err = fetch(client, req, &report); err != nil {
		return nil, err
	}
	if report.Mint != mint || report.TokenProgram != program || len(report.TopHolders) == 0 || len(report.TopHolders) > 100 {
		return nil, Issue("HOLDER_SEED_UNAVAILABLE")
	}
	var keys []string
	seen := map[string]bool{}
	for _, h := range report.TopHolders {
		if !shield.ValidKey(h.Address) || h.Address == mint || seen[h.Address] {
			return nil, Issue("INVALID_RESPONSE")
		}
		keys = append(keys, h.Address)
		seen[h.Address] = true
	}
	return keys, nil
}
