package shield

import "testing"

func TestSimulationIssueMatchesPaperGate(t *testing.T) {
	r := Report{RuleVersion: Version, Features: map[string]float64{"maxImpactBps": 100, "roundTripCostBps": 150},
		Gates: []Gate{{Code: "MINT_CHECKED", Status: "PASS"}, {Code: "LP_BURNED", Status: "PASS"}, {Code: "DEPTH_CHECKED", Status: "PASS"}, {Code: "LOW_ORGANIC_BUYS", Status: "RISK"}, {Code: "HOLDER_COVERAGE", Status: "UNKNOWN"}}}
	check := func(want string) {
		t.Helper()
		if got := SimulationIssue(r); got != want || SimulationScreen(r) != (want == "") {
			t.Fatalf("got %q want %q", got, want)
		}
	}
	check("")
	r.Features["maxImpactBps"] = 101
	check("PRICE_IMPACT")
	r.Features["maxImpactBps"] = 50
	r.Features["roundTripCostBps"] = 151
	check("ROUND_TRIP_COST")
	r.Gates = append(r.Gates, Gate{Code: "MINT_AUTHORITY", Status: "RISK"})
	check("MINT_AUTHORITY")
	r.Gates[len(r.Gates)-1] = Gate{}
	check("SECURITY_GATE")
}

func TestBlitzRequoteRequiresIntactSecurityGates(t *testing.T) {
	c, e := fixture()
	e.Quotes = nil
	r := Evaluate(c, e)
	if !BlitzRequoteAllowed(r, "RATE_LIMITED") || BlitzRequoteAllowed(r, "") || BlitzRequoteAllowed(r, "NO_ROUTE") || SimulationScreen(r) {
		t.Fatal(r.Gates)
	}
	for _, code := range []string{"TOP10_CONCENTRATION", "REDEEMABLE_LP", "MINT_AUTHORITY", "NO_ROUTE", "QUOTE_MISMATCH", "IMPACT_UNKNOWN", "QUOTE_STALE"} {
		blocked := r
		blocked.Gates = append(append([]Gate{}, r.Gates...), Gate{Code: code, Status: "RISK"})
		if BlitzRequoteAllowed(blocked, "RATE_LIMITED") {
			t.Fatal("accepted", code)
		}
	}
}
