package paper

import (
	"math"
	"moonarch-backend/internal/shield"
)

// All five policies share risk, quotes, order size and exit settings. A version
// names immutable entry rules so historical results remain interpretable.
const (
	Blitz = "AR-Blitz/1"
	Sage  = "AR-Sage/1"
	Hype  = "AR-Hype/1"
	Hex   = "AR-Hex/1"
	Ghost = "AR-Ghost/1"
)

func IsAgent(policy string) bool {
	switch policy {
	case Blitz, Sage, Hype, Hex, Ghost:
		return true
	}
	return false
}

func AgentDecision(policy string, r shield.Report, e shield.Evidence, trending bool) Decision {
	m5, has5 := e.Pair.PriceChange["m5"]
	h1, has1 := e.Pair.PriceChange["h1"]
	flow, hasFlow := r.Features["netVolumeFlow1h"]
	organic, hasOrganic := r.Features["organicBuyPct1h"]
	top, hasTop := r.Features["top10ObservedPct"]
	coverage, hasCoverage := r.Features["holderCoveragePct"]
	recent, hour := e.Pair.Txns["m5"], e.Pair.Txns["h1"]
	pressure := recent.Buys != nil && recent.Sells != nil && *recent.Sells > 0 && *recent.Buys > *recent.Sells
	// Compare the recent trade rate with the hour's average (5m is 1/12 of 1h).
	accelerating := false
	if pressure && hour.Buys != nil && hour.Sells != nil && *hour.Buys >= *recent.Buys && *hour.Sells >= *recent.Sells {
		accelerating = (float64(*recent.Buys)+float64(*recent.Sells))*12 > (float64(*hour.Buys)+float64(*hour.Sells))*1.5
	}
	cost, hasCost := r.Features["roundTripCostBps"]
	momentum := hasCost && has5 && momentumCoversCost(m5, cost, Notional)
	cleanFlow := hasFlow && flow > 0 && hasOrganic && organic >= 60
	distributed := hasTop && top >= 0 && top <= 25 && hasCoverage && coverage >= 99
	trend := has1 && h1 > 0
	var tests []struct {
		name string
		pass bool
	}
	add := func(name string, pass bool) {
		tests = append(tests, struct {
			name string
			pass bool
		}{name, pass})
	}
	switch policy {
	case Blitz:
		add("momentumAfterCost", momentum)
		add("risingTradeRate", accelerating)
	case Sage:
		add("hourPullback", has1 && h1 < 0)
		add("reboundAfterCost", momentum)
		add("buyersLead", pressure)
	case Hype:
		add("recentJupiterTrend", trending)
		add("buyersLead", pressure)
		add("momentumAfterCost", momentum)
	case Hex:
		add("strictOnchainScreen", r.Verdict == "PASS" && e.Trace != nil)
		add("organicNetBuying", cleanFlow)
		add("distributedHolders", distributed)
	case Ghost:
		add("hourTrend", trend)
		add("momentumAfterCost", momentum)
		add("risingTradeRate", accelerating)
		add("organicNetBuying", cleanFlow)
		add("distributedHolders", distributed)
	default:
		return Decision{Reason: "UNKNOWN_POLICY"}
	}
	d := Decision{Reason: "QUALIFIED", Components: map[string]int{}}
	for _, t := range tests {
		d.Components[t.name] = 0
		if t.pass {
			d.Components[t.name] = 1
			d.Score++
		} else if d.Reason == "QUALIFIED" {
			d.Reason = t.name
		}
	}
	d.Score = int(math.Round(100 * float64(d.Score) / float64(len(tests))))
	return d
}
