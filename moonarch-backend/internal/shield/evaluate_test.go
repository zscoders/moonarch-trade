package shield

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math"
	"reflect"
	"testing"
	"time"
)

func ptr[T any](v T) *T { return &v }
func raw(v any) json.RawMessage {
	data, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return data
}
func keyBytes(i int) []byte { b := sha256.Sum256([]byte(fmt.Sprint(i))); return b[:] }
func key(i int) string      { return PublicKey(keyBytes(i)) }
func account(kind string, info any) *Account {
	return &Account{Owner: SPL, Data: raw(map[string]any{"parsed": map[string]any{"type": kind, "info": info}})}
}
func mintAccount(amount string, authority any) *Account {
	return account("mint", map[string]any{"decimals": 6, "supply": amount, "isInitialized": true, "freezeAuthority": nil, "mintAuthority": authority})
}
func vaultAccount(mint, pool string) *Account {
	return account("account", map[string]any{"mint": mint, "owner": pool, "state": "initialized", "tokenAmount": map[string]string{"amount": "500"}})
}
func fixture() (Candidate, Evidence) {
	at := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	c := Candidate{Sequence: 101, ObservedAt: at.Add(-time.Hour)}
	c.Pair = Pair{ChainID: "solana", DexID: "pumpswap", PairAddress: key(1), BaseToken: Token{key(2), "Fixture"}, QuoteToken: Token{key(3), "QUOTE"}}
	c.Pair.Liquidity.USD = ptr(200000.0)
	c.Pair.Liquidity.Base = ptr(1000.0)
	c.Pair.Liquidity.Quote = ptr(1000.0)
	e := Evidence{DecisionAt: at, Pair: c.Pair, PairAt: at, ChainAt: at, HoldersAt: at, Issues: map[string]string{}}
	b := make([]byte, 301)
	copy(b, []byte{241, 154, 109, 4, 17, 177, 109, 188})
	for i, k := range []int{9, 2, 3, 4, 5, 6} {
		copy(b[11+i*32:], keyBytes(k))
	}
	binary.LittleEndian.PutUint64(b[203:], 500)
	copy(b[211:], keyBytes(7))
	e.Chain = Accounts{Slot: 100, Values: map[string]*Account{
		key(1): {Owner: PumpSwap, Data: raw([]string{base64.StdEncoding.EncodeToString(b), "base64"})}, key(2): mintAccount("1100", nil),
		key(4): mintAccount("0", key(1)), key(5): vaultAccount(key(2), key(1)), key(6): vaultAccount(key(3), key(1)),
	}}
	e.Holders = Holdings{Slot: 100, Mode: "complete", Rows: []Holder{{Address: key(5), Owner: key(1), Amount: "500"}, {Address: key(8), Owner: incinerator, Amount: "100"}}}
	for i := 0; i < 50; i++ {
		e.Holders.Rows = append(e.Holders.Rows, Holder{Address: key(100 + i), Owner: key(200 + i), Amount: "10"})
	}
	e.Stats.ID = key(2)
	e.Stats.UpdatedAt = at.Add(-time.Minute)
	s := &e.Stats.Stats1h
	s.BuyVolume = ptr(200.0)
	s.SellVolume = ptr(100.0)
	s.BuyOrganicVolume = ptr(160.0)
	s.SellOrganicVolume = ptr(60.0)
	e.Quotes = make([]Quote, 2)
	buy, sell := &e.Quotes[0], &e.Quotes[1]
	buy.ReceivedAt = at.Add(-time.Second)
	buy.Order.InputMint = USDC
	buy.Order.OutputMint = key(2)
	buy.Order.InAmount = "1000000"
	buy.Order.OutAmount = "10000"
	buy.Order.OtherAmountThreshold = "9990"
	buy.Order.RequestID = "buy"
	buy.Order.SwapMode = "ExactIn"
	buy.Order.PriceImpact = ptr(-0.07)
	sell.ReceivedAt = at
	sell.Parent = "buy"
	sell.Order.InputMint = key(2)
	sell.Order.OutputMint = USDC
	sell.Order.InAmount = "10000"
	sell.Order.OutAmount = "999000"
	sell.Order.OtherAmountThreshold = "995000"
	sell.Order.RequestID = "sell"
	sell.Order.SwapMode = "ExactIn"
	sell.Order.PriceImpact = ptr(0.1)
	t := &Trace{Slot: 99, BlockTime: at.Unix() - 5}
	t.Transaction.Signatures = []string{"fixture-signature"}
	t.Meta.Err = raw(nil)
	ix := Instruction{ProgramID: PumpSwap, Accounts: []string{key(1), key(10), "", key(2), key(3), "", "", key(5), key(6)}, Data: instruction("buy")}
	t.Transaction.Message.Instructions = []Instruction{ix}
	for i, k := range []int{5, 6} {
		t.Transaction.Message.AccountKeys = append(t.Transaction.Message.AccountKeys, struct {
			Pubkey string `json:"pubkey"`
		}{key(k)})
		b := Balance{AccountIndex: ptr(i), Mint: key(i + 2)}
		b.UiTokenAmount.Amount = "1000"
		t.Meta.PreTokenBalances = append(t.Meta.PreTokenBalances, b)
		b.UiTokenAmount.Amount = []string{"900", "1100"}[i]
		t.Meta.PostTokenBalances = append(t.Meta.PostTokenBalances, b)
	}
	e.Trace = t
	return c, e
}
func instruction(kind string) string {
	d := sha256.Sum256([]byte("global:" + kind))
	return PublicKey(append(d[:8:8], make([]byte, 16)...))
}
func TestPassingSnapshotAndReplay(t *testing.T) {
	c, e := fixture()
	r := Evaluate(c, e)
	if r.Verdict != "PASS" || r.Features["walletOwners"] != 50 || r.Features["top10ObservedPct"] != 20 || math.Abs(r.Features["clusterHhiObserved"]-0.02) > 1e-12 || r.Features["organicBuyPct1h"] != 80 || r.Features["roundTripCostBps"] != 50 {
		t.Fatalf("incomplete passing screen: %+v", r)
	}
	var restored Evidence
	if err := json.Unmarshal(raw(e), &restored); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(r, Evaluate(c, restored)) {
		t.Fatal("archive replay differs")
	}
}
func TestHolderIndexReplaysBothArchivedRoundingModes(t *testing.T) {
	c, e := fixture()
	e.Holders.Rows = e.Holders.Rows[:4]
	e.Holders.Rows[2].Amount, e.Holders.Rows[3].Amount = "254", "246"
	r := Evaluate(c, e)
	const key = "clusterHhiObserved"
	if r.Features[key] != 0x1.0010c6f7a0b60p-1 || !VerifyReport(r, c, e) {
		t.Fatal("new reports must round the squared fraction before accumulation", r.Features[key])
	}
	r.Features[key] = 0x1.0010c6f7a0b5fp-1
	if !VerifyReport(r, c, e) {
		t.Fatal("could not replay the historical fused multiply-add result")
	}
	r.Features[key] = math.Nextafter(r.Features[key], 0)
	if VerifyReport(r, c, e) {
		t.Fatal("accepted a holder index never produced by either implementation")
	}
}

func TestReverseAtConservativeFill(t *testing.T) {
	c, e := fixture()
	e.ReverseAtMinimum = true
	if Evaluate(c, e).Verdict == "PASS" {
		t.Fatal("expected an exact minimum-sized reverse quote")
	}
	e.Quotes[1].Order.InAmount = e.Quotes[0].Order.OtherAmountThreshold
	if Evaluate(c, e).Verdict != "PASS" {
		t.Fatal("matched conservative reverse was rejected")
	}
	e.ReverseAtMinimum = false
	if Evaluate(c, e).Verdict == "PASS" {
		t.Fatal("legacy screen used the new size basis")
	}
}

func TestHardGateReasons(t *testing.T) {
	cases := []struct {
		code   string
		change func(*Candidate, *Evidence)
	}{
		{"MINT_AUTHORITY", func(c *Candidate, e *Evidence) { e.Chain.Values[key(2)] = mintAccount("1100", key(11)) }},
		{"FREEZE_AUTHORITY", func(c *Candidate, e *Evidence) {
			e.Chain.Values[key(2)] = account("mint", map[string]any{"decimals": 6, "supply": "1100", "isInitialized": true, "mintAuthority": nil, "freezeAuthority": key(11)})
		}},
		{"MINT_DATA", func(c *Candidate, e *Evidence) {
			e.Chain.Values[key(2)] = account("mint", map[string]any{"decimals": 0, "supply": "1100", "isInitialized": true})
		}},
		{"TOKEN_PROGRAM", func(c *Candidate, e *Evidence) { e.Chain.Values[key(2)].Owner = "other" }},
		{"POOL_PROGRAM", func(c *Candidate, e *Evidence) { e.Chain.Values[key(1)].Owner = key(2) }},
		{"POOL_IDENTITY", func(c *Candidate, e *Evidence) { c.Pair.QuoteToken.Address = key(15) }},
		{"UNSUPPORTED_DEX", func(c *Candidate, e *Evidence) { c.Pair.DexID = "raydium" }},
		{"REDEEMABLE_LP", func(c *Candidate, e *Evidence) { e.Chain.Values[key(4)] = mintAccount("1", key(1)) }},
		{"POOL_VAULTS", func(c *Candidate, e *Evidence) { e.Chain.Values[key(5)] = vaultAccount(key(2), key(9)) }},
		{"RPC_MINT_UNKNOWN", func(c *Candidate, e *Evidence) { e.ChainAt = e.DecisionAt.Add(time.Second) }},
		{"DEX_STALE", func(c *Candidate, e *Evidence) { e.PairAt = c.ObservedAt }},
		{"DISCOVERY_INVALID", func(c *Candidate, e *Evidence) { c.ObservedAt = e.DecisionAt.Add(time.Second) }},
		{"PAIR_MISMATCH", func(c *Candidate, e *Evidence) { e.Pair.BaseToken.Address = key(9) }},
		{"RESERVES_DOWN", func(c *Candidate, e *Evidence) { e.Pair.Liquidity.Base = ptr(50.0); e.Pair.Liquidity.Quote = ptr(50.0) }},
		{"SUPPLY_INCREASE", func(c *Candidate, e *Evidence) {
			e.Prior = &PriorSupply{Snapshot: 4, Slot: 98, AsOf: c.ObservedAt, Amount: "1099"}
		}},
		{"CREATOR_SELL", func(c *Candidate, e *Evidence) {
			ix := &e.Trace.Transaction.Message.Instructions[0]
			ix.Data = instruction("sell")
			ix.Accounts[1] = key(7)
			e.Trace.Meta.PostTokenBalances[0].UiTokenAmount.Amount = "1200"
			e.Trace.Meta.PostTokenBalances[1].UiTokenAmount.Amount = "900"
		}},
		{"RESERVE_WITHDRAWAL", func(c *Candidate, e *Evidence) {
			ix := &e.Trace.Transaction.Message.Instructions[0]
			ix.Data = instruction("withdraw")
			ix.Accounts = append(ix.Accounts, key(5), key(6))
			for i := range e.Trace.Meta.PostTokenBalances {
				e.Trace.Meta.PostTokenBalances[i].UiTokenAmount.Amount = "50"
			}
		}},
		{"ACTIVITY_UNRESOLVED", func(c *Candidate, e *Evidence) { e.Trace.Transaction.Message.Instructions[0].ProgramID = key(10) }},
		{"ACTIVITY_UNKNOWN", func(c *Candidate, e *Evidence) { e.Trace.Meta.Err = raw("failed") }},
		{"QUOTE_STALE", func(c *Candidate, e *Evidence) { e.Quotes[0].ReceivedAt = e.DecisionAt.Add(-2001 * time.Millisecond) }},
		{"QUOTE_MISMATCH", func(c *Candidate, e *Evidence) { e.Quotes[1].Parent = "unrelated" }},
		{"NO_ROUTE", func(c *Candidate, e *Evidence) { e.Quotes = e.Quotes[:1]; e.Issues["quotes"] = "NO_ROUTE" }},
		{"QUOTE_UNKNOWN", func(c *Candidate, e *Evidence) { e.Quotes = nil; e.Issues["quotes"] = "RATE_LIMITED" }},
		{"PRICE_IMPACT", func(c *Candidate, e *Evidence) { e.Quotes[1].Order.PriceImpact = ptr(-0.51) }},
		{"ROUND_TRIP_COST", func(c *Candidate, e *Evidence) { e.Quotes[1].Order.OtherAmountThreshold = "980000" }},
		{"VOLUME_UNKNOWN", func(c *Candidate, e *Evidence) { e.Stats.ID = key(999) }},
		{"ORGANIC_UNKNOWN", func(c *Candidate, e *Evidence) { e.Stats.Stats1h.BuyVolume = ptr(0.0) }},
		{"LOW_ORGANIC_BUYS", func(c *Candidate, e *Evidence) { e.Stats.Stats1h.BuyOrganicVolume = ptr(80.0) }},
		{"HOLDERS_INVALID", func(c *Candidate, e *Evidence) { e.Holders.Rows = append(e.Holders.Rows, e.Holders.Rows[0]) }},
		{"HOLDER_COVERAGE", func(c *Candidate, e *Evidence) { e.Holders.Rows = e.Holders.Rows[:4]; e.Holders.Mode = "largest" }},
		{"HOLDERS_UNKNOWN", func(c *Candidate, e *Evidence) { e.Holders.Slot = 90 }},
		{"TOP10_CONCENTRATION", func(c *Candidate, e *Evidence) {
			for i := 2; i < 16; i++ {
				e.Holders.Rows[i].Owner = key(10)
			}
		}},
		{"CREATOR_CONCENTRATION", func(c *Candidate, e *Evidence) {
			for i := 2; i < 8; i++ {
				e.Holders.Rows[i].Delegate = key(7)
				e.Holders.Rows[i].Delegated = "10"
			}
		}},
	}
	for _, tc := range cases {
		t.Run(tc.code, func(t *testing.T) {
			c, e := fixture()
			tc.change(&c, &e)
			r := Evaluate(c, e)
			for _, g := range r.Gates {
				if g.Code == tc.code && r.Verdict == "BLOCK" && g.Status != "PASS" {
					return
				}
			}
			t.Fatalf("missing block %s: %+v", tc.code, r.Gates)
		})
	}
}
func TestTokenExtensions(t *testing.T) {
	for _, ext := range []string{"metadataPointer", "permanentDelegate", "transferHook", "nonTransferable", "defaultAccountState", "pausable", "unknown"} {
		c, e := fixture()
		a := account("mint", map[string]any{"decimals": 6, "isInitialized": true, "supply": "1100", "mintAuthority": nil, "freezeAuthority": nil, "extensions": []any{map[string]any{"extension": ext, "state": map[string]string{"metadataAddress": key(2)}}}})
		a.Owner = Token2022
		e.Chain.Values[key(2)] = a
		if r := Evaluate(c, e); (ext == "metadataPointer") != (r.Verdict == "PASS") {
			t.Fatalf("extension %s: %s", ext, r.Verdict)
		}
	}
}
