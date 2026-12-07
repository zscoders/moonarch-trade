package shield

import (
	"bytes"
	"crypto/sha256"
	"slices"
	"time"

	"github.com/mr-tron/base58"
)

// Attribute only a single recognized Whirlpool instruction to the two measured
// vault deltas. Routed and bundled instructions that cannot be isolated stay unknown.
func whirlpoolActivity(r *Report, p PoolState, t *Trace, chainSlot uint64) {
	unknown := func() {
		r.gate("Pool", "UNKNOWN", "WHIRLPOOL_ACTIVITY_UNVERIFIED", "The sampled transaction does not isolate a recent Whirlpool swap or withdrawal with verified vault deltas.")
	}
	if t == nil || t.Slot == 0 || len(t.Transaction.Signatures) == 0 || t.Transaction.Signatures[0] == "" || string(t.Meta.Err) != "null" || !fresh(time.Unix(t.BlockTime, 0), r.AsOf, 5*time.Minute) {
		unknown()
		return
	}
	if t.Slot > chainSlot && t.Slot-chainSlot > 200 {
		unknown()
		return
	}
	var ix *Instruction
	scan := func(group []Instruction) bool {
		for j := range group {
			v := &group[j]
			if v.ProgramID != WhirlpoolProgram || !slices.Contains(v.Accounts, r.Pool) {
				continue
			}
			if ix != nil {
				return false
			}
			ix = v
		}
		return true
	}
	if !scan(t.Transaction.Message.Instructions) {
		unknown()
		return
	}
	for _, group := range t.Meta.InnerInstructions {
		if !scan(group.Instructions) {
			unknown()
			return
		}
	}
	if ix == nil || len(ix.Data) > 512 {
		unknown()
		return
	}
	raw, err := base58.Decode(ix.Data)
	if err != nil || len(raw) < 8 {
		unknown()
		return
	}
	b0, b0ok := balanceAt(t, t.Meta.PreTokenBalances, p.BaseVault, p.Base)
	b1, b1ok := balanceAt(t, t.Meta.PostTokenBalances, p.BaseVault, p.Base)
	q0, q0ok := balanceAt(t, t.Meta.PreTokenBalances, p.QuoteVault, p.Quote)
	q1, q1ok := balanceAt(t, t.Meta.PostTokenBalances, p.QuoteVault, p.Quote)
	if !b0ok || !b1ok || !q0ok || !q1ok || b0 == 0 || q0 == 0 {
		unknown()
		return
	}
	for _, layout := range []struct {
		name               string
		pool, a, b, signer int
		withdraw           bool
	}{
		{"swap", 2, 4, 6, 1, false}, {"swap_v2", 4, 8, 10, 3, false}, {"decrease_liquidity", 0, 7, 8, 2, true}, {"decrease_liquidity_v2", 0, 11, 12, 4, true},
	} {
		disc := sha256.Sum256([]byte("global:" + layout.name))
		if !bytes.Equal(raw[:8], disc[:8]) {
			continue
		}
		acc := ix.Accounts
		if len(acc) <= layout.b || acc[layout.pool] != r.Pool || !ValidKey(acc[layout.signer]) {
			break
		}
		direct := acc[layout.a] == p.BaseVault && acc[layout.b] == p.QuoteVault
		if !direct && !(acc[layout.a] == p.QuoteVault && acc[layout.b] == p.BaseVault) {
			break
		}
		if layout.withdraw {
			if b1 <= b0/2 && q1 <= q0/2 {
				r.gate("Pool", "RISK", "RESERVE_WITHDRAWAL", "A finalized Whirlpool withdrawal removed at least half of each vault balance.")
				return
			}
			if b1 > b0 || q1 > q0 || (b1 == b0 && q1 == q0) {
				break
			}
			r.gate("Pool", "PASS", "WHIRLPOOL_WITHDRAWAL_CHECKED", "The sampled Whirlpool withdrawal stayed below the two-vault drain threshold.")
			return
		}
		// swap and swap_v2 carry amount, threshold, sqrt-price limit and two bools.
		if len(raw) < 42 || raw[40] > 1 || raw[41] > 1 {
			break
		}
		sell := (raw[41] == 1) == direct
		if sell && b1 > b0 && q1 < q0 {
			if !ValidKey(p.Creator) {
				r.gate("Wallets", "UNKNOWN", "WHIRLPOOL_SELL_CREATOR_UNKNOWN", "A finalized sell was measured. The creator identity for this pool is unverified.")
				return
			}
			if acc[layout.signer] == p.Creator {
				r.gate("Wallets", "RISK", "CREATOR_SELL", "The verified creator authority sold into this Whirlpool.")
				return
			}
			r.gate("Pool", "PASS", "WHIRLPOOL_SWAP_CHECKED", "The measured Whirlpool sell authority differs from the verified creator.")
			return
		}
		if !sell && b1 < b0 && q1 > q0 {
			r.gate("Pool", "PASS", "WHIRLPOOL_SWAP_CHECKED", "The sampled finalized Whirlpool swap bought base tokens and increased the quote vault.")
			return
		}
		break
	}
	unknown()
}
