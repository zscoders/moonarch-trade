package shield

// SimulationScreen allows two-sided virtual fills to measure outcomes on
// incomplete flow and ownership evidence. It never changes the security verdict.
func SimulationScreen(r Report) bool {
	if !SupportsVersion(r.RuleVersion) || len(r.Gates) == 0 {
		return false
	}
	mint, pool, depth := false, false, false
	for _, g := range r.Gates {
		if g.Status == "PASS" {
			switch g.Code {
			case "MINT_CHECKED":
				mint = true
			case "LP_BURNED", "WHIRLPOOL_VAULTS":
				pool = true
			case "DEPTH_CHECKED":
				depth = true
			}
			continue
		}
		switch g.Code {
		case "ACTIVITY_UNKNOWN", "ACTIVITY_UNRESOLVED", "HOLDER_COVERAGE", "CREATOR_UNKNOWN",
			"WHIRLPOOL_LOCK_UNPROVEN", "WHIRLPOOL_ACTIVITY_UNVERIFIED", "EFFECTIVE_DEPTH_UNVERIFIED",
			"VOLUME_UNKNOWN", "ORGANIC_UNKNOWN":
			if g.Status != "UNKNOWN" {
				return false
			}
		case "LOW_ORGANIC_BUYS", "PRICE_IMPACT":
			if g.Status != "RISK" {
				return false
			}
		default:
			return false
		}
	}
	impact, hasImpact := r.Features["maxImpactBps"]
	cost, hasCost := r.Features["roundTripCostBps"]
	return mint && pool && depth && hasImpact && impact >= 0 && impact <= SimulationImpactBps && hasCost && cost <= 150
}

const SimulationImpactBps = 100
const MaxEntryImpactBps = 50
