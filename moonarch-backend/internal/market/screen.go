package market

import (
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"sync"
	"time"

	"moonarch-backend/internal/shield"
)

// Screener owns an independent Solana reader. All provider operations are read-only.
type Screener struct {
	HeliusKey    string
	KnownHolders func(context.Context, string) (int64, []string, error)
	Solana       *Solana
	Jupiter      Jupiter
}

func (s Screener) heliusURL() string {
	return "https://mainnet.helius-rpc.com/?api-key=" + url.QueryEscape(s.HeliusKey)
}

func (s Screener) Capture(ctx context.Context, c shield.Candidate) shield.Evidence {
	e := shield.Evidence{Pair: c.Pair, PairAt: c.ObservedAt, Issues: map[string]string{}}
	mint := c.Pair.BaseToken.Address
	if !shield.ValidKey(mint) || !shield.ValidKey(c.Pair.PairAddress) {
		e.DecisionAt = time.Now().UTC()
		return e
	}
	record := func(k string, err error) {
		if err != nil {
			e.Issues[k] = IssueCode(err)
		}
	}
	skip := func(reason string) shield.Evidence {
		e.Issues["preflight"] = reason
		e.DecisionAt = time.Now().UTC()
		return e
	}
	if c.Pair.DexID != "pumpswap" && c.Pair.DexID != "orca" {
		return skip("UNSUPPORTED_DEX")
	}
	// A cheap current DEX observation can reject a missing or shallow pool
	// before it consumes holder, activity, flow and quote provider budgets.
	pair, pairAt, pairErr := s.pair(ctx, c)
	record("dex", pairErr)
	if pairErr == nil {
		e.Pair, e.PairAt = pair, pairAt
		if pair.PairAddress != c.Pair.PairAddress || pair.BaseToken.Address != mint ||
			pair.QuoteToken.Address != c.Pair.QuoteToken.Address || pair.DexID != c.Pair.DexID || pair.ChainID != "solana" {
			return skip("PAIR_MISMATCH")
		}
		if pair.Liquidity.USD != nil && *pair.Liquidity.USD < shield.LiquidityFloor(shield.Version, pair.MarketCap) {
			return skip("LOW_LIQUIDITY")
		}
	} else if IssueCode(pairErr) == "PAIR_NOT_FOUND" {
		return skip("PAIR_NOT_FOUND")
	}
	// Flow and chain evidence are independent. Keep writes to e on this goroutine.
	var stats []shield.TokenStats
	var flowErr error
	var flowRead sync.WaitGroup
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, "https://api.jup.ag/tokens/v2/search?query="+url.QueryEscape(mint), nil)
	if s.Jupiter.APIKey != "" {
		req.Header.Set("x-api-key", s.Jupiter.APIKey)
	}
	flowRead.Go(func() { flowErr = fetch(s.Jupiter.Client, req, &stats) })
	var chainErr error
	for _, endpoint := range s.Solana.endpoints {
		chainErr = s.chain(ctx, endpoint, c, &e)
		if chainErr == nil {
			break
		}
	}
	record("chain", chainErr)
	flowRead.Wait()
	if flowErr == nil {
		flowErr = Issue("MINT_NOT_FOUND")
		for _, t := range stats {
			if t.ID == mint {
				e.Stats = t
				flowErr = nil
				break
			}
		}
	}
	record("flow", flowErr)
	// Preserve a replayable full security report, but don't spend two quote
	// requests when the chain evidence already disqualifies this snapshot.
	e.DecisionAt = time.Now().UTC()
	if blockedBeforeQuotes(shield.Evaluate(c, e)) {
		return e
	}
	e.ReverseAtMinimum = true
	quotes, attempts, err := s.Jupiter.roundTrip(ctx, mint, e.ReverseAtMinimum)
	e.JupiterResponses = attempts
	record("quotes", err)
	for _, ev := range quotes.Events {
		var q shield.Quote
		if json.Unmarshal(ev.Payload, &q) == nil {
			e.Quotes = append(e.Quotes, q)
		}
	}
	e.DecisionAt = time.Now().UTC()
	return e
}

func (s Screener) pair(ctx context.Context, c shield.Candidate) (shield.Pair, time.Time, error) {
	var empty shield.Pair
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, "https://api.dexscreener.com/latest/dex/pairs/solana/"+c.Pair.PairAddress, nil)
	resp, err := s.Jupiter.dexClient().Do(req)
	if err != nil {
		return empty, time.Time{}, Issue("UNAVAILABLE")
	}
	defer resp.Body.Close()
	if err = statusError(resp.StatusCode); err != nil {
		return empty, time.Time{}, err
	}
	var d struct{ Pairs []shield.Pair }
	if err = readJSON(resp.Body, &d); err != nil {
		return empty, time.Time{}, err
	}
	at, err := observedTime(resp.Header, time.Now().UTC())
	if err != nil {
		return empty, time.Time{}, Issue("INVALID_RESPONSE")
	}
	for _, p := range d.Pairs {
		if p.PairAddress == c.Pair.PairAddress {
			return p, at, nil
		}
	}
	return empty, time.Time{}, Issue("PAIR_NOT_FOUND")
}

func (s *Solana) accounts(ctx context.Context, ep string, keys []string, minSlot uint64) (shield.Accounts, error) {
	var data struct {
		Context struct{ Slot uint64 }
		Value   []*shield.Account
	}
	cfg := map[string]any{"encoding": "jsonParsed", "commitment": "finalized", "minContextSlot": minSlot}
	err := s.rpc(ctx, ep, "getMultipleAccounts", []any{keys, cfg}, &data)
	if err != nil {
		return shield.Accounts{}, err
	}
	if len(data.Value) != len(keys) || data.Context.Slot == 0 || data.Context.Slot < minSlot {
		return shield.Accounts{}, Issue("INVALID_RESPONSE")
	}
	a := shield.Accounts{Slot: data.Context.Slot, Values: map[string]*shield.Account{}}
	for i, k := range keys {
		a.Values[k] = data.Value[i]
	}
	return a, nil
}

func screenPool(account *shield.Account, pair shield.Pair) (shield.PoolState, bool) {
	if pair.DexID == "orca" {
		return shield.DecodeWhirlpool(account, pair)
	}
	p, ok := shield.DecodePool(account)
	if !ok || pair.DexID != "pumpswap" {
		return shield.PoolState{}, false
	}
	return p.ForPair(pair)
}

func (s Screener) chain(ctx context.Context, ep string, c shield.Candidate, e *shield.Evidence) error {
	rpc := s.Solana
	if err := rpc.verify(ctx, ep); err != nil {
		return err
	}
	mint, pool := c.Pair.BaseToken.Address, c.Pair.PairAddress
	keys := []string{mint, pool}
	a, err := rpc.accounts(ctx, ep, keys, 0)
	if err != nil {
		return err
	}
	e.Chain = a
	e.ChainProvider = rpcProvider(ep)
	e.ChainAt = time.Now().UTC()
	p, supported := screenPool(a.Values[pool], c.Pair)
	if supported {
		extra := p.LP
		if c.Pair.DexID == "orca" {
			extra = p.Quote
		}
		next, err := rpc.accounts(ctx, ep, append(keys, extra, p.BaseVault, p.QuoteVault), a.Slot)
		if err != nil {
			e.Issues["vaults"] = IssueCode(err)
		} else {
			e.Chain = next
			e.ChainAt = time.Now().UTC()
		}
	}
	if c.Pair.DexID == "orca" && supported {
		inventory, err := s.whirlpoolPositions(ctx, ep, pool, e.Chain.Slot)
		if err != nil {
			e.Issues["whirlpoolPositions"] = IssueCode(err)
		} else {
			e.WhirlpoolPositions = inventory
		}
	}
	if supported {
		trace, provider, err := s.poolTrace(ctx, ep, pool)
		if err != nil {
			e.Issues["activity"] = IssueCode(err)
		} else {
			e.Trace = trace
			e.TraceProvider = provider
		}
	}
	account := e.Chain.Values[mint]
	if account == nil || (account.Owner != shield.SPL && account.Owner != shield.Token2022) {
		return nil
	}
	if mint == sol {
		e.Issues["holders"] = "NATIVE_SUPPLY_UNAVAILABLE"
		return nil
	}
	holders, err := s.captureHolders(ctx, ep, c, e, account.Owner)
	if err != nil {
		e.Issues["holders"] = IssueCode(err)
	} else {
		e.Holders = holders
		e.HoldersAt = time.Now().UTC()
	}
	return nil
}

func (s *Solana) holders(ctx context.Context, ep, mint, program string, minSlot uint64) (shield.Holdings, error) {
	var d struct {
		Context struct{ Slot uint64 }
		Value   []programAccount
	}
	if err := s.rpc(ctx, ep, "getProgramAccounts", []any{program, holderFilters(mint, minSlot)}, &d); err != nil {
		return shield.Holdings{}, err
	}
	return decodeHolders(d.Value, mint, program, d.Context.Slot, minSlot)
}

type programAccount struct {
	Pubkey  string
	Account struct {
		Owner      string
		Data       []string
		Executable bool
	}
}

func holderFilters(mint string, minSlot uint64) map[string]any {
	return map[string]any{"encoding": "base64", "withContext": true, "commitment": "finalized", "minContextSlot": minSlot,
		"dataSlice": map[string]int{"offset": 0, "length": 129}, "filters": []any{"tokenAccountState", map[string]any{"memcmp": map[string]any{"offset": 0, "bytes": mint}}}}
}

func decodeHolders(rows []programAccount, mint, program string, slot, minSlot uint64) (shield.Holdings, error) {
	if slot == 0 || slot < minSlot || len(rows) > 16384 || len(rows) == 0 {
		return shield.Holdings{}, Issue("HOLDER_SCAN_INCOMPLETE")
	}
	h := shield.Holdings{Slot: slot, Mode: "complete"}
	seen := make(map[string]bool, len(rows))
	for _, v := range rows {
		if v.Account.Executable || seen[v.Pubkey] || v.Account.Owner != program || len(v.Account.Data) != 2 || v.Account.Data[1] != "base64" {
			return shield.Holdings{}, Issue("INVALID_RESPONSE")
		}
		b, err := base64.StdEncoding.DecodeString(v.Account.Data[0])
		if err != nil || len(b) != 129 || shield.PublicKey(b[:32]) != mint || !shield.ValidKey(v.Pubkey) {
			return shield.Holdings{}, Issue("INVALID_RESPONSE")
		}
		if b[108] != 1 && b[108] != 2 {
			return shield.Holdings{}, Issue("INVALID_RESPONSE")
		}
		seen[v.Pubkey] = true
		row := shield.Holder{Address: v.Pubkey, Owner: shield.PublicKey(b[32:64]), Amount: strconv.FormatUint(binary.LittleEndian.Uint64(b[64:72]), 10)}
		switch binary.LittleEndian.Uint32(b[72:76]) {
		case 0:
		case 1:
			row.Delegate = shield.PublicKey(b[76:108])
			row.Delegated = strconv.FormatUint(binary.LittleEndian.Uint64(b[121:129]), 10)
		default:
			return shield.Holdings{}, Issue("INVALID_RESPONSE")
		}
		h.Rows = append(h.Rows, row)
	}
	return h, nil
}

func (s *Solana) largest(ctx context.Context, ep, mint, program string, minSlot uint64) (shield.Holdings, error) {
	var d struct {
		Context struct{ Slot uint64 }
		Value   []struct{ Address string }
	}
	if err := s.rpc(ctx, ep, "getTokenLargestAccounts", []any{mint, map[string]string{"commitment": "finalized"}}, &d); err != nil {
		return shield.Holdings{}, err
	}
	if d.Context.Slot < minSlot || len(d.Value) == 0 || len(d.Value) > 20 {
		return shield.Holdings{}, Issue("HOLDER_SCAN_INCOMPLETE")
	}
	keys := make([]string, 0, len(d.Value))
	for _, v := range d.Value {
		if !shield.ValidKey(v.Address) {
			return shield.Holdings{}, Issue("INVALID_RESPONSE")
		}
		keys = append(keys, v.Address)
	}
	keys = keys[:min(len(keys), accountReadLimit(ep))]
	accounts, err := s.accounts(ctx, ep, keys, d.Context.Slot)
	if err != nil {
		return shield.Holdings{}, err
	}
	h := shield.Holdings{Slot: accounts.Slot, Mode: "largest"}
	for _, key := range keys {
		a := accounts.Values[key]
		row, ok := holderRow(key, a, program, mint)
		if !ok {
			return shield.Holdings{}, Issue("INVALID_RESPONSE")
		}
		h.Rows = append(h.Rows, row)
	}
	return h, nil
}

// Resolve the disclosed creator's accounts even when a network-wide holder index is unavailable.
// This sample cannot establish a passing concentration verdict.
func (s *Solana) creatorHoldings(ctx context.Context, ep string, p shield.PoolState, pool string, a shield.Accounts) (shield.Holdings, error) {
	vault, ok := shield.Vault(a.Values[p.BaseVault], p.Base, pool)
	if !ok || p.Creator == "11111111111111111111111111111111" {
		return shield.Holdings{}, Issue("HOLDER_SCAN_INCOMPLETE")
	}
	var d struct {
		Context struct{ Slot uint64 }
		Value   []struct {
			Pubkey  string
			Account shield.Account
		}
	}
	cfg := map[string]any{"encoding": "jsonParsed", "commitment": "finalized", "minContextSlot": a.Slot}
	if err := s.rpc(ctx, ep, "getTokenAccountsByOwner", []any{p.Creator, map[string]string{"mint": p.Base}, cfg}, &d); err != nil {
		return shield.Holdings{}, err
	}
	if d.Context.Slot < a.Slot || len(d.Value) > 256 {
		return shield.Holdings{}, Issue("INVALID_RESPONSE")
	}
	h := shield.Holdings{Slot: d.Context.Slot, Mode: "creator", Rows: []shield.Holder{{Address: p.BaseVault, Owner: pool, Amount: strconv.FormatUint(vault, 10)}}}
	for _, v := range d.Value {
		row, ok := holderRow(v.Pubkey, &v.Account, a.Values[p.Base].Owner, p.Base)
		if !ok || row.Owner != p.Creator {
			return shield.Holdings{}, Issue("INVALID_RESPONSE")
		}
		h.Rows = append(h.Rows, row)
	}
	return h, nil
}

func holderRow(key string, a *shield.Account, program, mint string) (shield.Holder, bool) {
	var data struct {
		Parsed struct {
			Type string
			Info struct {
				Mint, Owner, Delegate, State string
				DelegatedAmount              struct{ Amount string }
				TokenAmount                  struct{ Amount string }
			}
		}
	}
	if a == nil || a.Executable || a.Owner != program || json.Unmarshal(a.Data, &data) != nil || data.Parsed.Type != "account" || data.Parsed.Info.Mint != mint || (data.Parsed.Info.State != "initialized" && data.Parsed.Info.State != "frozen") {
		return shield.Holder{}, false
	}
	return shield.Holder{Address: key, Owner: data.Parsed.Info.Owner, Amount: data.Parsed.Info.TokenAmount.Amount, Delegate: data.Parsed.Info.Delegate, Delegated: data.Parsed.Info.DelegatedAmount.Amount}, true
}

func (s Screener) poolTrace(ctx context.Context, ep, pool string) (*shield.Trace, string, error) {
	trace, err := s.Solana.lastTrace(ctx, ep, pool)
	if err == nil || s.HeliusKey == "" || ep == s.heliusURL() || ctx.Err() != nil {
		return trace, rpcProvider(ep), err
	}
	backup := s.heliusURL()
	if err = s.Solana.verify(ctx, backup); err != nil {
		return nil, "", err
	}
	trace, err = s.Solana.lastTrace(ctx, backup, pool)
	return trace, "helius-mainnet", err
}

func (s *Solana) lastTrace(ctx context.Context, ep, pool string) (*shield.Trace, error) {
	var rows []struct {
		Signature, ConfirmationStatus string
		Slot                          uint64
		Err                           json.RawMessage
	}
	if err := s.rpc(ctx, ep, "getSignaturesForAddress", []any{pool, map[string]any{"limit": 3, "commitment": "finalized"}}, &rows); err != nil {
		return nil, err
	}
	for _, v := range rows {
		if v.ConfirmationStatus != "finalized" || v.Signature == "" || string(v.Err) != "null" {
			continue
		}
		var t shield.Trace
		// jsonParsed preserves the account, instruction and balance fields used
		// by AR-Shield for legacy, v0 and v1 transactions.
		if err := s.rpc(ctx, ep, "getTransaction", []any{v.Signature, map[string]any{"encoding": "jsonParsed", "commitment": "finalized", "maxSupportedTransactionVersion": 1}}, &t); err != nil {
			return nil, err
		}
		if t.Slot != v.Slot || len(t.Transaction.Signatures) == 0 || t.Transaction.Signatures[0] != v.Signature {
			return nil, Issue("INVALID_RESPONSE")
		}
		return &t, nil
	}
	return nil, Issue("NO_RECENT_TRANSACTION")
}

func blockedBeforeQuotes(r shield.Report) bool {
	for _, g := range r.Gates {
		switch g.Code {
		case "POOL_VARIANT", "REDEEMABLE_LP", "POOL_PROGRAM", "POOL_IDENTITY", "MINT_AUTHORITY", "FREEZE_AUTHORITY",
			"TOP10_CONCENTRATION", "CREATOR_CONCENTRATION", "PARTIAL_DELEGATION":
			return true
		}
	}
	return false
}
