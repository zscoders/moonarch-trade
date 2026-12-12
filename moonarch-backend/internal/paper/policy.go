// Package paper implements the versioned, deterministic AR-S1 simulation policy.
package paper

import (
	"math"
	"math/big"
	"sort"
	"strconv"
	"time"

	"moonarch-backend/internal/shield"
)

const Policy = "AR-S1/micro-1"
const CandidatePolicy = "AR-S2/micro-candidate-1"
const Notional int64 = 1_000_000
const Fee int64 = 1_000
const Hold = 180 * time.Second
const MinPoolAge = 30 * time.Minute
const MinLiquidityUSD = 100_000

func InMarketCapRange(capUSD *float64) bool {
	return shield.InTargetCapRange(capUSD)
}

type Decision struct {
	Score      int            `json:"score"`
	Components map[string]int `json:"components"`
	Reason     string         `json:"reason"`
}

func (d Decision) InProfile() bool {
	return d.Reason == "QUALIFIED" || d.Reason == "SCORE_BELOW_85"
}

func Fresh(at, now time.Time, ttl time.Duration) bool {
	return !at.IsZero() && !at.After(now) && now.Sub(at) <= ttl
}
func FreshScreen(e shield.Evidence, now time.Time) bool {
	return Fresh(e.DecisionAt, now, 90*time.Second) && Fresh(e.PairAt, now, 90*time.Second) && Fresh(e.ChainAt, now, 90*time.Second) && Fresh(e.HoldersAt, now, 90*time.Second) && Fresh(e.Stats.UpdatedAt, now, 5*time.Minute) && e.Trace != nil && Fresh(time.Unix(e.Trace.BlockTime, 0), now, 5*time.Minute)
}

// Only matched, observed inventory cycles contribute. An unmatched exit clears
// the sample. Outcomes from the current trade or a later slot are excluded.
func QualifiedBuyer(current shield.WalletSwap, history []shield.WalletSwap) bool {
	if !current.Buy {
		return false
	}
	cycles, wins := BuyerHistory(current, history)
	return QualifyingCycles(cycles, wins)
}

func QualifyingCycles(cycles, wins int) bool { return cycles >= 3 && wins*4 >= cycles*3 }

// BuyerHistory measures matched inventory cycles before the sampled slot.
// Its caller supplies the history of one pool so quote units are comparable.
func BuyerHistory(current shield.WalletSwap, history []shield.WalletSwap) (cycles, wins int) {
	sort.SliceStable(history, func(i, j int) bool { return history[i].Slot < history[j].Slot })
	seen := map[string]bool{}
	var held, cost, receipts big.Int
	for _, v := range history {
		if v.Slot >= current.Slot || v.Wallet != current.Wallet || seen[v.Signature] {
			continue
		}
		seen[v.Signature] = true
		base := new(big.Int).SetUint64(v.Base)
		quote := new(big.Int).SetUint64(v.Quote)
		if v.Buy {
			held.Add(&held, base)
			cost.Add(&cost, quote)
			continue
		}
		if held.Cmp(base) < 0 {
			held.SetInt64(0)
			cost.SetInt64(0)
			receipts.SetInt64(0)
			wins, cycles = 0, 0
			continue
		}
		held.Sub(&held, base)
		receipts.Add(&receipts, quote)
		if held.Sign() == 0 {
			cycles++
			if receipts.Cmp(&cost) > 0 {
				wins++
			}
			cost.SetInt64(0)
			receipts.SetInt64(0)
		}
	}
	return cycles, wins
}
func Assess(r shield.Report, e shield.Evidence, smart bool, now time.Time) Decision {
	f := r.Features
	d := Decision{Components: map[string]int{"smartMoney": 0, "security": 0, "liquidity": 0, "flow": 0, "momentum": 0, "holders": 0, "structure": 0, "narrative": 0}}
	if r.Verdict != "PASS" || !shield.SupportsVersion(r.RuleVersion) {
		d.Reason = "SCREEN_BLOCKED"
		return d
	}
	if !FreshScreen(e, now) {
		d.Reason = "SCREEN_STALE"
		return d
	}
	if !InMarketCapRange(e.Pair.MarketCap) || (!shield.UsesCapBands(r.RuleVersion) && *e.Pair.MarketCap < 200_000) || e.Pair.PairCreatedAt <= 0 || EarlyPool(e) || e.Stats.OrganicScore == nil || *e.Stats.OrganicScore < 60 || f["controlClusters"] < 300 {
		d.Reason = "ENTRY_PROFILE_INCOMPLETE_OR_OUTSIDE_LIMITS"
		return d
	}
	d.Components["security"] = 20
	if smart {
		d.Components["smartMoney"] = 20
	}
	if e.Pair.Liquidity.USD != nil && *e.Pair.Liquidity.USD >= shield.LiquidityFloor(r.RuleVersion, e.Pair.MarketCap) {
		d.Components["liquidity"] = 15
	}
	if f["netVolumeFlow1h"] > 0 && f["organicBuyPct1h"] >= 60 {
		d.Components["flow"] = 15
	}
	if e.Pair.PriceChange["h1"] > 0 && e.Pair.PriceChange["m5"] > 0 {
		d.Components["momentum"] = 10
	}
	if f["holderCoveragePct"] >= 99.999999 && f["top10ObservedPct"] <= 25 {
		d.Components["holders"] = 10
	}
	if f["countImbalance5m"] > 0 {
		d.Components["structure"] = 5
	}
	for _, v := range d.Components {
		d.Score += v
	}
	if d.Score < 85 {
		d.Reason = "SCORE_BELOW_85"
	} else {
		d.Reason = "QUALIFIED"
	}
	return d
}
func Minimum(q shield.Quote, in, out, amount string, now time.Time) (string, bool) {
	o := q.Order
	n, err := strconv.ParseUint(o.OtherAmountThreshold, 10, 64)
	est, err2 := strconv.ParseUint(o.OutAmount, 10, 64)
	if err != nil || err2 != nil || n == 0 || n > est || est-n > est/100 || o.InputMint != in || o.OutputMint != out || o.InAmount != amount || o.SwapMode != "ExactIn" || o.RequestID == "" || !Fresh(q.ReceivedAt, now, 2*time.Second) {
		return "", false
	}
	return strconv.FormatUint(n, 10), true
}
func EntryQuotes(b, s shield.Quote, mint string, now time.Time) (string, bool) {
	return SizedEntryQuotes(b, s, mint, Notional, now)
}

func SizedEntryQuotes(b, s shield.Quote, mint string, cost int64, now time.Time) (string, bool) {
	return entryQuotes(b, s, shield.USDC, mint, cost, Fee, now, shield.MaxEntryImpactBps)
}

func SimulationQuotes(b, s shield.Quote, mint string, cost int64, now time.Time) (string, bool) {
	return entryQuotes(b, s, shield.USDC, mint, cost, Fee, now, shield.SimulationImpactBps)
}

func entryQuotes(b, s shield.Quote, base, mint string, cost, fee int64, now time.Time, impactBps float64) (string, bool) {
	if fee < 0 || fee > math.MaxInt64/2 || cost <= 0 || cost > math.MaxInt64-2*fee {
		return "", false
	}
	qty, ok := Minimum(b, base, mint, strconv.FormatInt(cost, 10), now)
	if !ok {
		return "", false
	}
	cash, ok := Minimum(s, mint, base, qty, now)
	if !ok {
		return "", false
	}
	n, err := strconv.ParseInt(cash, 10, 64)
	for _, q := range []shield.Quote{b, s} {
		if q.Order.PriceImpact == nil || !(100*math.Abs(*q.Order.PriceImpact) <= impactBps) {
			return "", false
		}
	}
	// 150 bps of the actual order size, rounded down in atomic units.
	maxCost := cost/200*3 + cost%200*3/200
	return qty, err == nil && n >= cost+2*fee-maxCost && b.Order.RequestID != s.Order.RequestID && !s.ReceivedAt.Before(b.ReceivedAt)
}

// SamplePolicy measures executable outcomes separately from model-directed buys.
const SamplePolicy = "AR-Sample/1"

// SOL execution quotes and network fees both use lamports. The public dollar-sized
// security screen is independent of the user's wallet balance and execution pair.
func SOLEntryQuotes(b, s shield.Quote, mint string, cost, fee int64, now time.Time, momentum bool, fiveMinuteChange float64) (string, bool) {
	qty, ok := entryQuotes(b, s, shield.WrappedSOL, mint, cost, fee, now, shield.MaxEntryImpactBps)
	if !ok || !momentum {
		return qty, ok
	}
	proceeds, _ := strconv.ParseInt(s.Order.OtherAmountThreshold, 10, 64)
	frictionBps := (math.Max(0, float64(cost-proceeds)) + 2*float64(fee)) * 10_000 / float64(cost)
	return qty, 100*fiveMinuteChange > frictionBps
}

// EarlyPool measures age when DEX observed the pair, including on a fill retry.
func EarlyPool(e shield.Evidence) bool {
	return e.Pair.PairCreatedAt > 0 && e.PairAt.Sub(time.UnixMilli(e.Pair.PairCreatedAt)) < MinPoolAge
}

func momentumCoversCost(changePct, quotedCostBps float64, cost int64) bool {
	return 100*changePct > math.Max(0, quotedCostBps)+float64(2*Fee)*10_000/float64(cost)
}

// Recheck the five-minute signal against the fresh reverse minimum at the
// account's actual order size, which can differ from the one-USDC screen.
func MomentumEntryQuotes(b, s shield.Quote, mint string, cost int64, now time.Time, changePct float64) (string, bool) {
	qty, ok := SizedEntryQuotes(b, s, mint, cost, now)
	if !ok {
		return "", false
	}
	cash, _ := strconv.ParseInt(s.Order.OtherAmountThreshold, 10, 64) // validated by SizedEntryQuotes
	costBps := float64(cost-cash) * 10_000 / float64(cost)
	return qty, momentumCoversCost(changePct, costBps, cost)
}

func SampleReady(r shield.Report, e shield.Evidence, now time.Time) bool {
	return shield.SimulationScreen(r) && sampleMarketReady(r, e, now)
}

// BlitzRequoteReady keeps early pools on the original momentum and cost gates.
// A complete probe must still be linked. Only throttling can explain a missing leg.
func BlitzRequoteReady(r shield.Report, e shield.Evidence, now time.Time) bool {
	if EarlyPool(e) || !sampleMarketReady(r, e, now) || !shield.BlitzRequoteAllowed(r, e.Issues["quotes"]) {
		return false
	}
	if e.Issues["quotes"] == "RATE_LIMITED" {
		return len(e.Quotes) < 2
	}
	return len(e.Quotes) == 2 && SampleSignal(e) != "" && e.Quotes[1].Parent == SampleSignal(e)
}

func sampleMarketReady(r shield.Report, e shield.Evidence, now time.Time) bool {
	if !InMarketCapRange(e.Pair.MarketCap) || e.Issues["dex"] != "" ||
		!Fresh(e.DecisionAt, now, 90*time.Second) || !Fresh(e.PairAt, now, 90*time.Second) ||
		!Fresh(e.ChainAt, now, 90*time.Second) || e.Pair.PairCreatedAt <= 0 {
		return false
	}
	flow := e.Pair.Txns["m5"]
	if EarlyPool(e) {
		age := e.PairAt.Sub(time.UnixMilli(e.Pair.PairCreatedAt))
		return age >= 5*time.Minute && e.Pair.ChainID == "solana" && r.DEX == "pumpswap" && e.Pair.DexID == r.DEX &&
			e.Pair.PairAddress == r.Pool && e.Pair.BaseToken.Address == r.Mint &&
			flow.Buys != nil && flow.Sells != nil && *flow.Sells > 0 && *flow.Buys > *flow.Sells &&
			r.Features["maxImpactBps"] <= shield.MaxEntryImpactBps &&
			momentumCoversCost(e.Pair.PriceChange["m5"], r.Features["roundTripCostBps"], Notional)
	}
	return flow.Buys != nil && flow.Sells != nil && *flow.Buys > 0 && *flow.Sells >= 0
}

func SampleSignal(e shield.Evidence) string {
	if len(e.Quotes) == 2 {
		return e.Quotes[0].Order.RequestID
	}
	return ""
}

func SampleProbe(r shield.Report, e shield.Evidence) bool {
	if !SampleReady(r, e, e.DecisionAt) || len(e.Quotes) != 2 || e.Quotes[1].Parent != e.Quotes[0].Order.RequestID {
		return false
	}
	if EarlyPool(e) {
		_, ok := MomentumEntryQuotes(e.Quotes[0], e.Quotes[1], r.Mint, Notional, e.DecisionAt, e.Pair.PriceChange["m5"])
		return ok
	}
	_, ok := SimulationQuotes(e.Quotes[0], e.Quotes[1], r.Mint, Notional, e.DecisionAt)
	return ok
}
