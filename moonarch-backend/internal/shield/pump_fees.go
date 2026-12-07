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

func checkFeeOffsetDepth(r *Report, p PoolState, vault *Account, units uint64, ref *NativeReference) {
	if units <= p.FeeOffset {
		r.gate("Pool", "RISK", "EFFECTIVE_QUOTE_EMPTY", "Accrued fees consume the entire verified quote vault.")
		return
	}
	usable := units - p.FeeOffset
	r.gate("Pool", "PASS", "VIRTUAL_FEE_OFFSET", fmt.Sprintf("The signed reserve offsets exactly %d protocol and creator fee units. %d quote units remain in the vault.", p.FeeOffset, usable))
	checkFundedDepth(r, p.Quote, vault, usable, ref)
}

func checkFundedDepth(r *Report, quote string, vault *Account, usable uint64, ref *NativeReference) {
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
			if threshold := r.Features["minLiquidityUsd"]; r.RuleVersion == Version && threshold > 0 {
				if floor.Cmp(big.NewInt(int64(threshold)*1_000_000)) >= 0 {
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
	if r.RuleVersion == Version && r.Features["minLiquidityUsd"] > 0 {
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
