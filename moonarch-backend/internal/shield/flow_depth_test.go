package shield

import (
	"math/big"
	"slices"
	"testing"
)

func TestV6OrganicBuyWithMissingSellAttribution(t *testing.T) {
	c, e := fixture()
	e.Stats.Stats1h.SellOrganicVolume = nil
	if r := EvaluateVersion(CapBandVersion, c, e); r.Verdict != "BLOCK" {
		t.Fatal(r)
	}
	r := Evaluate(c, e)
	if _, present := r.Features["organicVolumePct1h"]; r.Verdict != "PASS" || r.Features["organicBuyPct1h"] != 80 || present {
		t.Fatal(r)
	}
	e.Stats.Stats1h.BuyOrganicVolume = ptr(100.0)
	r = Evaluate(c, e)
	if !slices.ContainsFunc(r.Gates, func(g Gate) bool { return g.Code == "LOW_ORGANIC_BUYS" }) {
		t.Fatal(r)
	}
}
func TestV6FundedVaultMarks(t *testing.T) {
	c, e := fixture()
	e.ReverseAtMinimum = true
	e.Quotes[1].Order.InAmount = e.Quotes[0].Order.OtherAmountThreshold
	r := Report{Verdict: "PASS", RuleVersion: Version, AsOf: e.DecisionAt, Mint: c.Pair.BaseToken.Address, Features: map[string]float64{"minLiquidityUsd": 100000}}
	base := baseMark(&r, 2_000_000_000, e)
	if base == nil || base.Sign() <= 0 {
		t.Fatal(base)
	}
	checkFundedDepth(&r, USDC, &Account{Owner: SPL}, 80_000_000_000, nil, base)
	if r.Verdict != "PASS" || r.Features["fundedDepthUsd"] != 160000 {
		t.Fatal(r)
	}
	r.Verdict = "PASS"
	checkFundedDepth(&r, USDC, &Account{Owner: SPL}, 49_999_999_999, nil, big.NewInt(1_000_000_000_000))
	if r.Verdict != "BLOCK" {
		t.Fatal("unbacked base value counted")
	}
	e.Quotes[1].Parent = "wrong"
	if baseMark(&r, 2_000_000_000, e) != nil {
		t.Fatal("unlinked quote used")
	}
}
