package shield

import (
	"fmt"
	"math/big"
	"strconv"
	"time"
)

// NativeReference links an independent Phase 1 WSOL/USDC quote pair to the
// screen. The reference marks the quote vault; it is never an order to sell it.
type NativeReference struct {
	BuySequence  int64 `json:"buySequence,string"`
	SellSequence int64 `json:"sellSequence,string"`
	Buy          Quote `json:"buy"`
	Sell         Quote `json:"sell"`
}

func checkPumpDepth(r *Report, p PoolState, e Evidence, baseUnits, quoteUnits uint64) {
	// PumpSwap accrues its fees in the on-chain quote mint, which may be
	// the token displayed as the base asset by DEX Screener.
	nativeQuote := &quoteUnits
	if p.reversed {
		nativeQuote = &baseUnits
	}
	if p.Boost > 0 {
		if *nativeQuote <= p.PendingFees || p.Boost > *nativeQuote-p.PendingFees {
			r.gate("Pool", "RISK", "BOOST_EXCEEDS_FUNDED_RESERVES", "Pricing boost exceeds the fee-adjusted real quote vault.")
			return
		}
		*nativeQuote -= p.PendingFees
		r.gate("Pool", "PASS", "BOOST_BOUNDED", "Verified pricing boost is covered by the fee-adjusted quote vault.")
	} else {
		if *nativeQuote <= p.FeeOffset {
			r.gate("Pool", "RISK", "EFFECTIVE_QUOTE_EMPTY", "Accrued fees consume the entire verified quote vault.")
			return
		}
		*nativeQuote -= p.FeeOffset
		r.gate("Pool", "PASS", "VIRTUAL_FEE_OFFSET", fmt.Sprintf("The signed reserve offsets exactly %d protocol and creator fee units. %d quote units remain in the vault.", p.FeeOffset, *nativeQuote))
	}
	checkFundedDepth(r, p.Quote, e.Chain.Values[p.QuoteVault], quoteUnits, e.NativeReference, baseMark(r, baseUnits, e))
}

func checkFundedDepth(r *Report, quote string, vault *Account, usable uint64, ref *NativeReference, base *big.Int) {
	// Only the supported SPL quote assets have known atomic units. Requiring
	// the quote side alone to meet the floor gives a sufficient lower bound.
	if vault.Owner == SPL {
		var floor *big.Int
		switch quote {
		case USDC:
			floor = new(big.Int).SetUint64(usable)
		case WrappedSOL:
			floor = markSOLVault(usable, r.AsOf, ref)
		}
		if floor != nil {
			marked, _ := floor.Float64()
			r.Features["effectiveQuoteVaultUsd"] = marked / 1e6
			if threshold := r.Features["minLiquidityUsd"]; UsesCapBands(r.RuleVersion) && threshold > 0 {
				required := big.NewInt(int64(threshold) * 1_000_000)
				if usesFundedDepth(r.RuleVersion) && base != nil {
					// Limit the volatile side to the amount backed by the real quote side.
					credit := new(big.Int).Set(base)
					if credit.Cmp(floor) > 0 {
						credit.Set(floor)
					}
					total := new(big.Int).Add(floor, credit)
					marked, _ := total.Float64()
					r.Features["fundedDepthUsd"] = marked / 1e6
					if total.Cmp(required) >= 0 {
						r.gate("Pool", "PASS", "EFFECTIVE_DEPTH_CHECKED", fmt.Sprintf("Both funded vaults cover the $%.0f tier floor at verified quote marks.", threshold))
						return
					}
				}
				if floor.Cmp(required) >= 0 {
					r.gate("Pool", "PASS", "EFFECTIVE_DEPTH_CHECKED", fmt.Sprintf("Verified funded quote vault covers the $%.0f tier floor.", threshold))
				} else {
					r.gate("Pool", "UNKNOWN", "EFFECTIVE_DEPTH_UNVERIFIED", fmt.Sprintf("Funded quote vault alone does not establish the $%.0f tier floor.", threshold))
				}
				return
			}
			if floor.Cmp(big.NewInt(100_000_000_000)) >= 0 {
				r.gate("Pool", "PASS", "EFFECTIVE_DEPTH_CHECKED", "The fee-adjusted quote vault alone covers 100,000 USDC at the archived reference mark.")
				return
			}
		}
	}
	if UsesCapBands(r.RuleVersion) && r.Features["minLiquidityUsd"] > 0 {
		r.gate("Pool", "UNKNOWN", "EFFECTIVE_DEPTH_UNVERIFIED", "A verified quote-vault USD reference is unavailable.")
		return
	}
	r.gate("Pool", "UNKNOWN", "EFFECTIVE_DEPTH_UNVERIFIED", "The archived quote-side evidence does not establish 100,000 USDC of fee-adjusted depth.")
}

func markSOLVault(units uint64, at time.Time, ref *NativeReference) *big.Int {
	if ref == nil || ref.BuySequence <= 0 || ref.SellSequence <= ref.BuySequence ||
		!fresh(ref.Buy.ReceivedAt, at, 45*time.Second) || !fresh(ref.Sell.ReceivedAt, at, 45*time.Second) {
		return nil
	}
	r := Report{Mint: WrappedSOL, AsOf: ref.Sell.ReceivedAt, Verdict: "PASS", Features: map[string]float64{}}
	quoteChecks(&r, Evidence{Quotes: []Quote{ref.Buy, ref.Sell}, DecisionAt: ref.Sell.ReceivedAt})
	if r.Verdict != "PASS" {
		return nil
	}
	out, err := strconv.ParseUint(ref.Sell.Order.OtherAmountThreshold, 10, 64)
	input, parseErr := strconv.ParseUint(ref.Sell.Order.InAmount, 10, 64)
	if err != nil || parseErr != nil || input == 0 {
		return nil
	}
	// Cap the rate at the original one-USDC buy to avoid a favorable round-trip
	// inflating the valuation. Intermediate products may exceed 64 bits.
	value := new(big.Int).SetUint64(units)
	value.Mul(value, new(big.Int).SetUint64(min(out, 1_000_000)))
	return value.Quo(value, new(big.Int).SetUint64(input))
}

// baseMark values verified base-token atoms at the linked one-USDC sell floor.
// This is a TVL mark, not a quote to liquidate the vault.
func baseMark(r *Report, units uint64, e Evidence) *big.Int {
	if !usesFundedDepth(r.RuleVersion) || !e.ReverseAtMinimum || units == 0 {
		return nil
	}
	probe := Report{Mint: r.Mint, AsOf: r.AsOf, Verdict: "PASS", Features: map[string]float64{}}
	quoteChecks(&probe, e)
	if probe.Verdict != "PASS" {
		return nil
	}
	sell := e.Quotes[1].Order
	input, err := strconv.ParseUint(sell.InAmount, 10, 64)
	out, err2 := strconv.ParseUint(sell.OtherAmountThreshold, 10, 64)
	if err != nil || err2 != nil || input == 0 {
		return nil
	}
	total := new(big.Int).SetUint64(units)
	total.Mul(total, new(big.Int).SetUint64(min(out, 1_000_000)))
	return total.Quo(total, new(big.Int).SetUint64(input))
}
