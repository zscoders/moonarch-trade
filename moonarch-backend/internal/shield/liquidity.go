package shield

import "math"

const SmallCapLiquidityFloor = 20_000
const TargetCapMin = 100_000
const TargetCapMax = 50_000_000

func UsesCapBands(rule string) bool { return rule == CapBandVersion || usesFundedDepth(rule) }

func usesFundedDepth(rule string) bool { return rule == FundedDepthVersion || rule == Version }

func InTargetCapRange(cap *float64) bool {
	return cap != nil && *cap >= TargetCapMin && *cap <= TargetCapMax
}

// LiquidityFloor is the Paper experiment's USD depth requirement. Missing cap
// evidence and older replay versions keep the original 100,000 USD floor.
func LiquidityFloor(rule string, cap *float64) float64 {
	if !UsesCapBands(rule) || !InTargetCapRange(cap) {
		return 100_000
	}
	return min(100_000, max(SmallCapLiquidityFloor, math.Ceil(*cap/10)))
}
