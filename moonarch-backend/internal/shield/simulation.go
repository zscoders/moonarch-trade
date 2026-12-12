package shield

// SimulationScreen allows two-sided virtual fills to measure outcomes on
// incomplete flow and ownership evidence. It never changes the security verdict.
func SimulationScreen(r Report) bool {
	return SimulationIssue(r) == ""
}

// SimulationIssue reports the first blocking check under the same rules used
// for paper entry and exit. An empty string means the screen passed.
func SimulationIssue(r Report) string {
	return simulationIssue(r, false, false)
}

// BlitzRequoteAllowed permits a new, sized paper probe only. It cannot
// authorize a fill or change the archived one-USDC verdict.
func BlitzRequoteAllowed(r Report, quoteIssue string) bool {
	if quoteIssue != "" && quoteIssue != "RATE_LIMITED" {
		return false
	}
	return simulationIssue(r, true, quoteIssue == "RATE_LIMITED") == ""
}

func simulationIssue(r Report, requote, limited bool) string {
	if !SupportsVersion(r.RuleVersion) || len(r.Gates) == 0 {
		return "SCREEN_UNVERIFIED"
	}
	deferred := false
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
		if requote && g.Group == "Sellability" {
			if (limited && g.Code == "QUOTE_UNKNOWN" && g.Status == "UNKNOWN") ||
				(!limited && (g.Code == "PRICE_IMPACT" || g.Code == "ROUND_TRIP_COST") && g.Status == "RISK") {
				deferred = true
				continue
			}
		}
		switch g.Code {
		case "ACTIVITY_UNKNOWN", "ACTIVITY_UNRESOLVED", "HOLDER_COVERAGE", "CREATOR_UNKNOWN",
			"WHIRLPOOL_LOCK_UNPROVEN", "WHIRLPOOL_ACTIVITY_UNVERIFIED", "EFFECTIVE_DEPTH_UNVERIFIED",
			"VOLUME_UNKNOWN", "ORGANIC_UNKNOWN":
			if g.Status != "UNKNOWN" {
				return g.Code
			}
		case "LOW_ORGANIC_BUYS", "PRICE_IMPACT":
			if g.Status != "RISK" {
				return g.Code
			}
		default:
			if g.Code == "" {
				return "SECURITY_GATE"
			}
			return g.Code
		}
	}
	impact, hasImpact := r.Features["maxImpactBps"]
	cost, hasCost := r.Features["roundTripCostBps"]
	switch {
	case !mint:
		return "MINT_UNVERIFIED"
	case !pool:
		return "POOL_UNVERIFIED"
	case !depth:
		return "DEPTH_UNVERIFIED"
	case requote && !deferred:
		return "PROBE_NOT_DEFERRED"
	case limited && deferred:
		return ""
	case !hasImpact || !(impact >= 0 && (deferred || impact <= SimulationImpactBps)):
		return "PRICE_IMPACT"
	case !hasCost || (!deferred && !(cost <= 150)):
		return "ROUND_TRIP_COST"
	}
	return ""
}

const SimulationImpactBps = 100
const MaxEntryImpactBps = 50
