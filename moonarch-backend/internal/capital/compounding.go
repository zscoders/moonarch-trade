// Package capital defines the settlement policy for a single trading account.
package capital

// ProfitAllocation allocates a reconciled net gain above the account's prior
// realized high-water mark. The active allocation retains rounding remainders.
func ProfitAllocation(realizedBefore, realizedHigh, net int64) (active, reserve, fees int64) {
	if net <= 0 {
		return 0, 0, 0
	}
	recovered := max(int64(0), realizedHigh-realizedBefore)
	gain := max(int64(0), net-recovered)
	reserve, fees = gain/5, gain/10
	return gain - reserve - fees, reserve, fees
}
