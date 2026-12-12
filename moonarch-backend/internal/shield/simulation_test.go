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
