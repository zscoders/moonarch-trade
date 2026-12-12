package paper

import (
	"moonarch-backend/internal/shield"
	"testing"
)

func TestAgentSignals(t *testing.T) {
	ptr := func(n int64) *int64 { return &n }
	e := shield.Evidence{Trace: &shield.Trace{}}
	e.Pair.Txns = map[string]struct{ Buys, Sells *int64 }{"m5": {ptr(20), ptr(5)}, "h1": {ptr(70), ptr(30)}}
	e.Pair.PriceChange = map[string]float64{"h1": 3, "m5": 2}
	r := shield.Report{Verdict: "PASS", Features: map[string]float64{"roundTripCostBps": 20, "organicBuyPct1h": 70, "netVolumeFlow1h": 0.2, "holderCoveragePct": 100, "top10ObservedPct": 15}}
	test := func(pol string, trend, want bool) {
		t.Helper()
		d := AgentDecision(pol, r, e, trend)
		if (d.Reason == "QUALIFIED") != want {
			t.Fatalf("%s got %+v want entry %v", pol, d, want)
		}
	}
	for _, p := range []string{Blitz, Hype, Hex, Ghost} {
		test(p, true, true)
	}
	test(Sage, true, false)
	test(Hype, false, false)
	e.Pair.PriceChange["h1"] = -2
	test(Sage, true, true)
	test(Ghost, true, true)
	delete(e.Pair.Txns, "h1")
	test(Blitz, true, false)
	delete(r.Features, "top10ObservedPct")
	test(Hex, true, false)
	e.Pair.PriceChange["m5"] = 0.1
	test(Sage, true, true)
	test(Hype, true, true)
	for _, p := range []string{Blitz, Sage, Hype, Hex, Ghost} {
		if AgentDecision(p, shield.Report{}, shield.Evidence{}, false).Reason == "QUALIFIED" {
			t.Fatal("missing evidence bought", p)
		}
	}
}

func TestAgentV2SignalsAreIndependent(t *testing.T) {
	ptr := func(n int64) *int64 { return &n }
	var e shield.Evidence
	e.Pair.Txns = map[string]struct{ Buys, Sells *int64 }{"m5": {ptr(8), ptr(1)}, "h1": {ptr(40), ptr(60)}}
	e.Pair.PriceChange = map[string]float64{"h1": -1.53, "m5": 0.16}
	r := shield.Report{Verdict: "BLOCK", Features: map[string]float64{"roundTripCostBps": 64.6}}
	// Different strategies can match the same modest rebound. A strategy
	// match never substitutes for a security check or an executable quote.
	for policy, want := range map[string]int{Sage: 80, Hype: 65, Ghost: 75, Blitz: 15, Hex: 5} {
		d := AgentDecision(policy, r, e, true)
		if d.Score != want || (d.Reason == "QUALIFIED") != (want >= AgentThreshold(policy)) {
			t.Fatalf("%s: %+v", policy, d)
		}
		sum := 0
		for _, points := range d.Components {
			sum += points
		}
		if sum != d.Score {
			t.Fatalf("bad components %+v", d)
		}
	}
	e.Pair.PriceChange["m5"] = 3
	e.Pair.Volume = map[string]float64{"m5": 20, "h1": 100}
	if d := AgentDecision(Blitz, r, e, false); d.Score != 80 || d.Reason != "QUALIFIED" {
		t.Fatalf("breakout %+v", d)
	}
	if d := AgentDecision(Ghost, r, e, false); d.Reason != "earlyAccumulation" {
		t.Fatalf("chased breakout %+v", d)
	}
	if d := AgentDecision(Hype, r, e, false); d.Reason != "recentJupiterTrend" {
		t.Fatalf("missing trend %+v", d)
	}
}
