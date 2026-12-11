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
	test(Ghost, true, false)
	delete(e.Pair.Txns, "h1")
	test(Blitz, true, false)
	delete(r.Features, "top10ObservedPct")
	test(Hex, true, false)
	e.Pair.PriceChange["m5"] = 0.1
	test(Sage, true, false)
	test(Hype, true, false)
	for _, p := range []string{Blitz, Sage, Hype, Hex, Ghost} {
		if AgentDecision(p, shield.Report{}, shield.Evidence{}, false).Reason == "QUALIFIED" {
			t.Fatal("missing evidence bought", p)
		}
	}
}
