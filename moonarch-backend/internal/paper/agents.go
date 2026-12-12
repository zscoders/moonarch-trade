package paper

import (
	"moonarch-backend/internal/shield"
)

// All five policies share risk, quotes, order size and exit settings. A version
// names immutable entry rules so historical results remain interpretable.
const (
	Blitz   = "AR-Blitz/2"
	Blitz24 = "AR-Blitz/24h-1"
	Sage    = "AR-Sage/2"
	Hype    = "AR-Hype/2"
	Hex     = "AR-Hex/2"
	Ghost   = "AR-Ghost/2"
)

func IsAgent(policy string) bool {
	switch policy {
	case Blitz24, Blitz, Sage, Hype, Hex, Ghost:
		return true
	}
	return false
}

// Signal scores are points, not probabilities. The common execution checks
// (including both minimum fills, impact and fees) are applied separately.
func AgentThreshold(policy string) int {
	switch policy {
	case Blitz24:
		return 40
	case Blitz:
		return 65
	case Sage:
		return 70
	case Hype:
		return 65
	case Hex:
		return 80
	case Ghost:
		return 65
	}
	return 101
}

func AgentDecision(policy string, r shield.Report, e shield.Evidence, trending bool) Decision {
	p := e.Pair
	m5, has5 := p.PriceChange["m5"]
	h1, has1 := p.PriceChange["h1"]
	recent, hour := p.Txns["m5"], p.Txns["h1"]
	pressure, accelerating, shift := false, false, false
	if recent.Buys != nil && recent.Sells != nil && *recent.Buys > 0 && *recent.Sells >= 0 {
		b, s := float64(*recent.Buys), float64(*recent.Sells)
		pressure = b > s && b >= 2
		if hour.Buys != nil && hour.Sells != nil && *hour.Buys >= *recent.Buys && *hour.Sells >= *recent.Sells {
			hb, hs := float64(*hour.Buys), float64(*hour.Sells)
			accelerating = (b+s)*12 > (hb+hs)*1.5
			// Compare the buyer share with the preceding 55 minutes, without
			// counting the most recent five minutes in both windows.
			prior := hb + hs - b - s
			shift = prior > 0 && b/(b+s) >= (hb-b)/prior+0.10
		}
	}
	vol, base := p.Volume["m5"], p.Volume["h1"]
	spike := vol > 0 && base >= vol && vol*12 > base*1.5
	cost, quoted := r.Features["roundTripCostBps"]
	momentum := has5 && quoted && momentumCoversCost(m5, cost, Notional)
	flow := r.Features["netVolumeFlow1h"] > 0
	organic := r.Features["organicBuyPct1h"] >= 60
	top, observed := r.Features["top10ObservedPct"]
	distributed := observed && top >= 0 && top <= 25 && r.Features["holderCoveragePct"] >= 99
	d := Decision{Components: map[string]int{}, Reason: "QUALIFIED"}
	add := func(key string, weight int, pass bool) {
		d.Components[key] = 0
		if pass {
			d.Components[key] = weight
			d.Score += weight
		}
	}
	require := func(key string, pass bool) {
		if !pass && d.Reason == "QUALIFIED" {
			d.Reason = key
		}
	}
	switch policy {
	case Blitz24:
		// A faster paper variant can enter on either observed momentum or
		// sustained buying pressure. Early pools still need cost coverage.
		rising := has5 && m5 > 0
		add("risingPrice", 40, rising)
		add("buyersLead", 40, pressure)
		add("risingTradeRate", 10, accelerating)
		add("volumeSpike", 10, spike)
		require("momentumOrBuyingPressure", rising || pressure)
	case Blitz:
		add("momentumAfterCost", 40, momentum)
		add("volumeSpike", 25, spike)
		add("risingTradeRate", 20, accelerating)
		add("buyersLead", 15, pressure)
		require("momentumAfterCost", momentum)
	case Sage:
		pullback := has1 && h1 < 0
		rebound := has5 && m5 > 0
		add("hourPullback", 35, pullback)
		add("rebound", 25, rebound)
		add("buyersLead", 20, pressure)
		add("reboundAfterCost", 10, momentum)
		add("organicBuying", 10, organic)
		require("hourPullback", pullback)
		require("rebound", rebound)
	case Hype:
		add("recentJupiterTrend", 40, trending)
		add("buyersLead", 25, pressure)
		add("momentumAfterCost", 20, momentum)
		add("risingTradeRate", 15, accelerating)
		require("recentJupiterTrend", trending)
	case Hex:
		add("verifiedOnchain", 30, e.Trace != nil && r.Verdict == "PASS")
		add("distributedHolders", 30, distributed)
		add("positiveNetFlow", 20, flow)
		add("organicBuying", 15, organic)
		add("buyersLead", 5, pressure)
		require("strictOnchainScreen", e.Trace != nil && r.Verdict == "PASS")
		require("distributedHolders", distributed)
	case Ghost:
		quiet := has5 && m5 >= -1 && m5 <= 2
		add("buyerShareShift", 30, shift)
		add("buyersLead", 25, pressure)
		add("earlyAccumulation", 20, quiet)
		add("positiveNetFlow", 15, flow)
		add("organicBuying", 10, organic)
		require("buyersLead", pressure)
		require("earlyAccumulation", quiet)
		require("accumulationUnconfirmed", shift || flow)
	default:
		return Decision{Reason: "UNKNOWN_POLICY"}
	}
	require("SCORE_BELOW_THRESHOLD", d.Score >= AgentThreshold(policy))
	return d
}
