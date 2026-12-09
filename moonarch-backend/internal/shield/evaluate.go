package shield

import (
	"fmt"
	"math"
	"reflect"
	"slices"
	"strconv"
	"time"
)

const incinerator = "1nc1nerator11111111111111111111111111111111"

func Evaluate(c Candidate, e Evidence) Report {
	return EvaluateVersion(Version, c, e)
}

// EvaluateVersion reproduces historical decisions with their original rules.
func EvaluateVersion(version string, c Candidate, e Evidence) Report {
	return evaluateVersion(version, c, e, nil)
}

// VerifyReport also reproduces the fused multiply-add used by some CPUs to
// record the holder index before rounding was made explicit.
func VerifyReport(archived Report, c Candidate, e Evidence) bool {
	if !SupportsVersion(archived.RuleVersion) {
		return false
	}
	var fusedHHI float64
	replayed := evaluateVersion(archived.RuleVersion, c, e, &fusedHHI)
	if _, present := replayed.Features["clusterHhiObserved"]; present && archived.Features["clusterHhiObserved"] == fusedHHI {
		replayed.Features["clusterHhiObserved"] = fusedHHI
	}
	return reflect.DeepEqual(archived, replayed)
}

func evaluateVersion(version string, c Candidate, e Evidence, fusedHHI *float64) Report {
	r := Report{Mint: c.Pair.BaseToken.Address, Pool: c.Pair.PairAddress, Symbol: c.Pair.BaseToken.Symbol, DEX: c.Pair.DexID, Sequence: c.Sequence, RuleVersion: version, AsOf: e.DecisionAt, Verdict: "PASS", Features: map[string]float64{}}
	if c.Invalid || c.Sequence <= 0 || c.ObservedAt.IsZero() || c.ObservedAt.After(e.DecisionAt) || c.Pair.ChainID != "solana" || !ValidKey(r.Mint) || !ValidKey(r.Pool) || !ValidKey(c.Pair.QuoteToken.Address) {
		r.gate("Mint", "UNKNOWN", "DISCOVERY_INVALID", "A valid earlier Solana discovery record is required.")
		return r
	}
	if e.Issues["dex"] == "PAIR_NOT_FOUND" {
		r.gate("Pool", "UNKNOWN", "PAIR_NOT_FOUND", "DEX Screener could no longer locate the discovered pool.")
	}
	pair := e.Pair
	if pair.BaseToken.Address != r.Mint || pair.QuoteToken.Address != c.Pair.QuoteToken.Address || pair.PairAddress != r.Pool || pair.DexID != r.DEX || pair.ChainID != "solana" {
		r.gate("Pool", "RISK", "PAIR_MISMATCH", "The observed DEX pair differs from the archived discovery.")
	}
	if !fresh(e.PairAt, e.DecisionAt, 90*time.Second) {
		r.gate("Pool", "UNKNOWN", "DEX_STALE", "A DEX observation within 90 seconds is required.")
	}
	l := pair.Liquidity.USD
	floor := LiquidityFloor(version, pair.MarketCap)
	if UsesCapBands(version) {
		r.Features["minLiquidityUsd"] = floor
	}
	switch {
	case l == nil || *l < 0:
		r.gate("Pool", "UNKNOWN", "DEPTH_UNKNOWN", "USD liquidity is missing.")
	case UsesCapBands(version) && *l < floor:
		r.gate("Pool", "RISK", "LOW_LIQUIDITY", fmt.Sprintf("Pool liquidity $%.0f is below the $%.0f market-cap tier floor.", *l, floor))
	case UsesCapBands(version):
		r.gate("Pool", "PASS", "DEPTH_CHECKED", fmt.Sprintf("Pool liquidity $%.0f meets the $%.0f market-cap tier floor.", *l, floor))
	case *l < 100000:
		r.gate("Pool", "RISK", "LOW_LIQUIDITY", fmt.Sprintf("Pool liquidity is $%.0f, below the $100,000 research floor.", *l))
	default:
		r.gate("Pool", "PASS", "DEPTH_CHECKED", fmt.Sprintf("Pool liquidity is $%.0f and meets the $100,000 floor.", *l))
	}
	if l != nil && c.Pair.Liquidity.USD != nil && *c.Pair.Liquidity.USD > 0 {
		r.Features["liquidityChangePct"] = 100 * (*l / *c.Pair.Liquidity.USD - 1)
	}
	// A paired reserve decline is a risk signal. Dollar repricing alone cannot trigger it.
	base, quote := relative(pair.Liquidity.Base, c.Pair.Liquidity.Base), relative(pair.Liquidity.Quote, c.Pair.Liquidity.Quote)
	if base != nil && quote != nil {
		r.Features["baseReserveChangePct"] = *base
		r.Features["quoteReserveChangePct"] = *quote
		if *base <= -50 && *quote <= -50 {
			r.gate("Pool", "RISK", "RESERVES_DOWN", "Both reported token reserves fell at least 50% since discovery.")
		}
	}
	chainOK := e.Chain.Slot > 0 && fresh(e.ChainAt, e.DecisionAt, 90*time.Second)
	var p PoolState
	var validPool, validMint bool
	var supply uint64
	if chainOK {
		supply, validMint = mintChecks(&r, r.Mint, e.Chain.Values[r.Mint])
		if version != LegacyVersion && c.Pair.DexID == "orca" {
			p, validPool = whirlpoolChecks(&r, c, e)
		} else {
			p, validPool = poolChecks(&r, c, e)
		}
		if validPool {
			if (version == PositionLockVersion || version == FeeOffsetVersion || UsesCapBands(version)) && c.Pair.DexID == "orca" {
				whirlpoolActivity(&r, p, e.Trace, e.Chain.Slot)
			} else if version == WhirlpoolVersion && c.Pair.DexID == "orca" {
				r.gate("Pool", "UNKNOWN", "WHIRLPOOL_ACTIVITY_UNVERIFIED", "Whirlpool position and creator activity have no verified transaction classification.")
			} else {
				activityChecks(&r, p, e.Trace)
			}
		}
		if prior := e.Prior; validMint && prior != nil && prior.Slot > 0 && prior.Slot <= e.Chain.Slot && !prior.AsOf.After(r.AsOf) {
			if units, err := strconv.ParseUint(prior.Amount, 10, 64); err == nil && units > 0 && supply > units {
				r.gate("Mint", "RISK", "SUPPLY_INCREASE", "Finalized mint supply increased since the previous screening.")
			}
		}
	} else {
		r.gate("Mint", "UNKNOWN", "RPC_MINT_UNKNOWN", "Fresh finalized mint evidence is unavailable.")
		r.gate("Pool", "UNKNOWN", "RPC_POOL_UNKNOWN", "Fresh finalized pool control evidence is unavailable.")
	}
	if version != LegacyVersion && r.Mint == "So11111111111111111111111111111111111111112" {
		r.gate("Wallets", "UNKNOWN", "NATIVE_SUPPLY_UNAVAILABLE", "Wrapped SOL has no token-mint supply denominator for holder concentration.")
	} else if version != LegacyVersion && e.Holders.MintSupply != "" && (e.Holders.MintSupply != strconv.FormatUint(supply, 10) || e.Holders.MintSupplySlot == 0 || e.Holders.MintSupplySlot > e.Holders.Slot || e.Holders.MintSupplySlot < e.Chain.Slot) {
		r.gate("Wallets", "UNKNOWN", "HOLDER_SUPPLY_MISMATCH", "The archived holder supply does not match the verified mint or finalized slot range.")
	} else if version != LegacyVersion && !validPool && len(e.Holders.Rows) > 0 {
		r.gate("Wallets", "UNKNOWN", "HOLDER_VAULT_UNVERIFIED", "Holder accounts were observed, but the pool vault exclusion could not be verified.")
	} else if !validMint || !validPool || e.Holders.Slot < e.Chain.Slot || !fresh(e.HoldersAt, e.DecisionAt, 90*time.Second) {
		r.gate("Wallets", "UNKNOWN", "HOLDERS_UNKNOWN", "Verified vaults, supply and a finalized holder snapshot are required.")
	} else {
		walletChecks(&r, e.Holders, p, supply, fusedHHI)
	}
	flowChecks(&r, pair, e)
	quoteChecks(&r, e)
	return r
}

func relative(current, previous *float64) *float64 {
	if current == nil || previous == nil || *previous <= 0 || *current < 0 {
		return nil
	}
	v := 100 * (*current / *previous - 1)
	return &v
}

func walletChecks(r *Report, h Holdings, p PoolState, supply uint64, fusedHHI *float64) {
	owners := map[string]uint64{}
	links := controlLinks{}
	accounts := map[string]bool{}
	var seen, excluded uint64
	vaultSeen := false
	for _, row := range h.Rows {
		n, err := strconv.ParseUint(row.Amount, 10, 64)
		if err != nil || !ValidKey(row.Owner) || !ValidKey(row.Address) || accounts[row.Address] || n > supply-seen || (row.Address == p.BaseVault && row.Owner != r.Pool) {
			r.gate("Wallets", "UNKNOWN", "HOLDERS_INVALID", "Holder identities or balances disagree with mint supply.")
			return
		}
		accounts[row.Address] = true
		seen += n
		if row.Address == p.BaseVault {
			vaultSeen = true
		}
		if row.Address == p.BaseVault || row.Owner == incinerator {
			excluded += n
			continue
		}
		if n > 0 {
			owners[row.Owner] += n
			if row.Delegate != "" && row.Delegate != row.Owner {
				allowance, err := strconv.ParseUint(row.Delegated, 10, 64)
				if !ValidKey(row.Delegate) || err != nil {
					r.gate("Wallets", "UNKNOWN", "DELEGATION_INVALID", "Delegated spending authority could not be resolved.")
					return
				}
				if allowance >= n {
					links.join(row.Owner, row.Delegate)
				} else if allowance > 0 {
					r.gate("Wallets", "UNKNOWN", "PARTIAL_DELEGATION", "Partial spending delegation requires further review.")
				}
			}
		}
	}
	denom := supply - excluded
	if denom == 0 {
		r.gate("Wallets", "UNKNOWN", "NO_ADJUSTED_SUPPLY", "No measurable supply remains after pool and burn exclusions.")
		return
	}
	pct := func(n uint64) float64 { return 100 * float64(n) / float64(denom) }
	clusters := map[string]uint64{}
	for owner, n := range owners {
		clusters[links.root(owner)] += n
	}
	var balances []uint64
	var hhi float64
	for _, n := range clusters {
		balances = append(balances, n)
	}
	slices.Sort(balances)
	slices.Reverse(balances)
	for _, n := range balances {
		fraction := pct(n) / 100
		// Round the product before adding, on both arm64 and amd64.
		hhi += float64(fraction * fraction)
		if fusedHHI != nil {
			*fusedHHI = math.FMA(fraction, fraction, *fusedHHI)
		}
	}
	var top uint64
	for _, n := range balances[:min(10, len(balances))] {
		top += n
	}
	creatorUnits := clusters[links.root(p.Creator)]
	topPct, devPct := pct(top), pct(creatorUnits)
	topRisk, creatorRisk := top > denom/4, creatorUnits > denom/20
	r.Features["top10ObservedPct"] = topPct
	r.Features["controlClusters"] = float64(len(clusters))
	r.Features["clusterHhiObserved"] = hhi
	r.Features["walletOwners"] = float64(len(owners))
	if r.RuleVersion == LegacyVersion || ValidKey(p.Creator) {
		r.Features["creatorObservedPct"] = devPct
	}
	r.Features["holderCoveragePct"] = pct(seen - excluded)
	if topRisk {
		r.gate("Wallets", "RISK", "TOP10_CONCENTRATION", fmt.Sprintf("The ten largest observed control clusters hold %.2f%% of adjusted supply (limit 25%%).", topPct))
	}
	if creatorRisk {
		r.gate("Wallets", "RISK", "CREATOR_CONCENTRATION", fmt.Sprintf("The disclosed creator cluster holds %.2f%% of adjusted supply (limit 5%%).", devPct))
	}
	creatorKnown := ValidKey(p.Creator) && p.Creator != "11111111111111111111111111111111"
	if r.RuleVersion != LegacyVersion && !creatorKnown {
		r.gate("Wallets", "UNKNOWN", "CREATOR_UNKNOWN", "No verified creator identity is available for the five-percent creator gate.")
	}
	if seen != supply || !vaultSeen || h.Mode != "complete" || (r.RuleVersion == LegacyVersion && !creatorKnown) {
		r.gate("Wallets", "UNKNOWN", "HOLDER_COVERAGE", "The owner graph or creator identity is incomplete. Concentration figures are observed lower bounds.")
		return
	}
	if !creatorKnown {
		return
	}
	if !topRisk && !creatorRisk {
		r.gate("Wallets", "PASS", "OWNER_CLUSTERS", fmt.Sprintf("%d control clusters after vault and burn exclusions. Top ten %.2f%%, creator %.2f%%.", len(clusters), topPct, devPct))
	}
}

func flowChecks(r *Report, p Pair, e Evidence) {
	counts := p.Txns["m5"]
	if counts.Buys != nil && counts.Sells != nil && *counts.Buys >= 0 && *counts.Sells >= 0 {
		b, s := float64(*counts.Buys), float64(*counts.Sells)
		if b+s > 0 {
			r.Features["countImbalance5m"] = (b - s) / (b + s)
		}
	}
	s := e.Stats.Stats1h
	if e.Stats.ID != r.Mint || !fresh(e.Stats.UpdatedAt, e.DecisionAt, 5*time.Minute) || s.BuyVolume == nil || s.SellVolume == nil || *s.BuyVolume < 0 || *s.SellVolume < 0 || *s.BuyVolume+*s.SellVolume == 0 {
		r.gate("Flow", "UNKNOWN", "VOLUME_UNKNOWN", "Fresh, directional one-hour token volume is unavailable.")
		return
	}
	b, v := *s.BuyVolume, *s.SellVolume
	r.Features["netVolumeFlow1h"] = (b - v) / (b + v)
	missingSell := s.SellOrganicVolume == nil
	invalidSell := !missingSell && (*s.SellOrganicVolume < 0 || *s.SellOrganicVolume > v)
	if s.BuyOrganicVolume == nil || *s.BuyOrganicVolume < 0 || *s.BuyOrganicVolume > b || b == 0 || invalidSell || (!usesFundedDepth(r.RuleVersion) && missingSell) {
		r.gate("Flow", "UNKNOWN", "ORGANIC_UNKNOWN", "Organic volume by side or a positive buy denominator is missing.")
		return
	}
	ratio := 100 * *s.BuyOrganicVolume / b
	if !missingSell {
		r.Features["organicVolumePct1h"] = 100 * (*s.BuyOrganicVolume + *s.SellOrganicVolume) / (b + v)
	}
	r.Features["organicBuyPct1h"] = ratio
	if ratio < 60 {
		r.gate("Flow", "RISK", "LOW_ORGANIC_BUYS", fmt.Sprintf("Jupiter classified %.1f%% of one-hour buy volume as organic (floor 60%%).", ratio))
		return
	}
	r.gate("Flow", "PASS", "FLOW_CHECKED", fmt.Sprintf("Jupiter classified %.1f%% of one-hour buy volume as organic.", ratio))
}

func quoteChecks(r *Report, e Evidence) {
	if len(e.Quotes) != 2 {
		if e.Issues["quotes"] == "NO_ROUTE" {
			r.gate("Sellability", "RISK", "NO_ROUTE", "Jupiter returned no route for the requested round trip.")
			return
		}
		r.gate("Sellability", "UNKNOWN", "QUOTE_UNKNOWN", "A matched buy and reverse quote for this mint is missing.")
		return
	}
	b, s := e.Quotes[0], e.Quotes[1]
	bo, so := b.Order, s.Order
	buy, err1 := strconv.ParseUint(bo.OutAmount, 10, 64)
	reverse, err2 := strconv.ParseUint(so.OutAmount, 10, 64)
	floor, err3 := strconv.ParseUint(so.OtherAmountThreshold, 10, 64)
	buyFloor, err4 := strconv.ParseUint(bo.OtherAmountThreshold, 10, 64)
	expectedInput := bo.OutAmount
	if e.ReverseAtMinimum {
		expectedInput = bo.OtherAmountThreshold
	}
	if bo.InputMint != USDC || bo.OutputMint != r.Mint || so.InputMint != r.Mint || so.OutputMint != USDC || bo.InAmount != "1000000" || expectedInput != so.InAmount || err1 != nil || err2 != nil || err3 != nil || err4 != nil || buy == 0 || buyFloor == 0 || buyFloor > buy || floor == 0 || floor > reverse || bo.RequestID == "" || so.RequestID == "" || so.RequestID == bo.RequestID || s.Parent != bo.RequestID || so.SwapMode != "ExactIn" || bo.SwapMode != "ExactIn" || s.ReceivedAt.Before(b.ReceivedAt) {
		r.gate("Sellability", "UNKNOWN", "QUOTE_MISMATCH", "Quote identity, linkage or atomic amounts failed validation.")
		return
	}
	if !fresh(b.ReceivedAt, e.DecisionAt, 2*time.Second) || !fresh(s.ReceivedAt, e.DecisionAt, 2*time.Second) {
		r.gate("Sellability", "UNKNOWN", "QUOTE_STALE", "The quote pair exceeded its two-second limit at evaluation.")
		return
	}
	if bo.PriceImpact == nil || so.PriceImpact == nil {
		r.gate("Sellability", "UNKNOWN", "IMPACT_UNKNOWN", "One or both quotes omit price impact.")
		return
	}
	impact := 100 * math.Max(math.Abs(*bo.PriceImpact), math.Abs(*so.PriceImpact))
	cost := (1000000 - float64(floor)) / 100 // USDC atomic units to bps of the one-USDC probe
	r.Features["maxImpactBps"] = impact
	r.Features["roundTripCostBps"] = cost
	if impact > MaxEntryImpactBps {
		r.gate("Sellability", "RISK", "PRICE_IMPACT", fmt.Sprintf("Peak quote impact %.1f bps exceeds 50 bps.", impact))
	}
	if cost > 150 {
		r.gate("Sellability", "RISK", "ROUND_TRIP_COST", fmt.Sprintf("Reverse minimum implies %.1f bps of quoted cost (limit 150 bps).", cost))
	}
	if impact <= 50 && cost <= 150 {
		r.gate("Sellability", "PASS", "ROUTE_CHECKED", fmt.Sprintf("Linked one-USDC probe, %.1f bps peak impact and %.1f bps quoted cost.", impact, cost))
	}
}
