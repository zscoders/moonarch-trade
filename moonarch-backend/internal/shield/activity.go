package shield

import (
	"crypto/sha256"
	"encoding/json"
	"math/big"
	"strconv"
	"strings"
	"time"
)

type Instruction struct {
	ProgramID string   `json:"programId"`
	Accounts  []string `json:"accounts"`
	Data      string   `json:"data"`
}
type Balance struct {
	AccountIndex  *int   `json:"accountIndex"`
	Mint          string `json:"mint"`
	UiTokenAmount struct {
		Amount string `json:"amount"`
	} `json:"uiTokenAmount"`
}
type Trace struct {
	Slot        uint64 `json:"slot"`
	BlockTime   int64  `json:"blockTime"`
	Transaction struct {
		Signatures []string `json:"signatures"`
		Message    struct {
			AccountKeys []struct {
				Pubkey string `json:"pubkey"`
			} `json:"accountKeys"`
			Instructions []Instruction `json:"instructions"`
		} `json:"message"`
	} `json:"transaction"`
	Meta struct {
		Err                                 json.RawMessage `json:"err"`
		PreTokenBalances, PostTokenBalances []Balance
		InnerInstructions                   []struct {
			Instructions []Instruction `json:"instructions"`
		} `json:"innerInstructions"`
	} `json:"meta"`
}

func instructionKind(data string) string {
	// PumpSwap's public IDL uses Anchor's first eight SHA-256 bytes.
	if len(data) < 10 || len(data) > 160 {
		return ""
	}
	n := new(big.Int)
	for _, c := range data {
		d := strings.IndexRune(digits, c)
		if d < 0 {
			return ""
		}
		n.Mul(n, big.NewInt(58))
		n.Add(n, big.NewInt(int64(d)))
	}
	b := n.Bytes()
	if len(b) < 8 || data[0] == '1' {
		return ""
	}
	for _, kind := range []string{"withdraw", "sell", "sell_v2", "buy", "buy_v2", "buy_exact_quote_in", "buy_exact_quote_in_v2"} {
		digest := sha256.Sum256([]byte("global:" + kind))
		if string(b[:8]) == string(digest[:8]) {
			return kind
		}
	}
	return ""
}
func balanceAt(t *Trace, rows []Balance, key, mint string) (uint64, bool) {
	for _, b := range rows {
		if b.Mint != mint || b.AccountIndex == nil || *b.AccountIndex < 0 || *b.AccountIndex >= len(t.Transaction.Message.AccountKeys) || t.Transaction.Message.AccountKeys[*b.AccountIndex].Pubkey != key {
			continue
		}
		n, err := strconv.ParseUint(b.UiTokenAmount.Amount, 10, 64)
		return n, err == nil
	}
	return 0, false
}
func activityChecks(r *Report, p PoolState, t *Trace) {
	if t == nil || t.Slot == 0 || len(t.Transaction.Signatures) == 0 || t.Transaction.Signatures[0] == "" || string(t.Meta.Err) != "null" || !fresh(time.Unix(t.BlockTime, 0), r.AsOf, 5*time.Minute) {
		r.gate("Pool", "UNKNOWN", "ACTIVITY_UNKNOWN", "A recent finalized pool transaction could not be verified.")
		return
	}
	base0, b0 := balanceAt(t, t.Meta.PreTokenBalances, p.BaseVault, p.Base)
	base1, b1 := balanceAt(t, t.Meta.PostTokenBalances, p.BaseVault, p.Base)
	quote0, q0 := balanceAt(t, t.Meta.PreTokenBalances, p.QuoteVault, p.Quote)
	quote1, q1 := balanceAt(t, t.Meta.PostTokenBalances, p.QuoteVault, p.Quote)
	all := append([]Instruction(nil), t.Transaction.Message.Instructions...)
	for _, group := range t.Meta.InnerInstructions {
		all = append(all, group.Instructions...)
	}
	seen, risk := false, false
	for _, ix := range all {
		baseMint, quoteMint := 3, 4
		if p.reversed {
			baseMint, quoteMint = quoteMint, baseMint
		}
		if ix.ProgramID != PumpSwap || len(ix.Accounts) < 9 || ix.Accounts[0] != r.Pool || ix.Accounts[baseMint] != p.Base || ix.Accounts[quoteMint] != p.Quote {
			continue
		}
		kind := instructionKind(ix.Data)
		if kind == "" {
			continue
		}
		a, b := 7, 8
		if kind == "withdraw" {
			a, b = 9, 10
		}
		if len(ix.Accounts) <= b {
			continue
		}
		if p.reversed {
			a, b = b, a
		}
		if ix.Accounts[a] != p.BaseVault || ix.Accounts[b] != p.QuoteVault || !b0 || !b1 || !q0 || !q1 {
			continue
		}
		seen = true
		if kind == "withdraw" && base0 > 0 && quote0 > 0 && base1 <= base0/2 && quote1 <= quote0/2 {
			risk = true
			r.gate("Pool", "RISK", "RESERVE_WITHDRAWAL", "A finalized withdrawal coincided with a drop of at least half in both vault balances.")
		}
		soldToken := strings.HasPrefix(kind, "sell")
		if p.reversed {
			soldToken = strings.HasPrefix(kind, "buy")
		}
		if soldToken && ix.Accounts[1] == p.Creator && base1 > base0 && quote1 < quote0 {
			risk = true
			r.gate("Wallets", "RISK", "CREATOR_SELL", "The disclosed creator sold in the sampled swap and the pool paid out quote reserves.")
		}
	}
	if !seen {
		r.gate("Pool", "UNKNOWN", "ACTIVITY_UNRESOLVED", "The sampled transaction lacks a supported pool instruction with matching vault balances.")
	} else if !risk {
		r.gate("Pool", "PASS", "ACTIVITY_CHECKED", "The sampled pool transaction shows no creator sale or large withdrawal.")
	}
}

// WalletSwap returns measured user-account deltas for a single supported pool swap.
// Ambiguous routed or multi-swap observations do not enter the paper wallet history.
type WalletSwap struct {
	Wallet, Signature string
	Slot, Base, Quote uint64
	Buy               bool
}

func SampleSwap(t *Trace, pool, base, quote string) (WalletSwap, bool) {
	var out WalletSwap
	if t == nil || t.Slot == 0 || len(t.Transaction.Signatures) == 0 || t.Transaction.Signatures[0] == "" || string(t.Meta.Err) != "null" {
		return out, false
	}
	all := append([]Instruction(nil), t.Transaction.Message.Instructions...)
	for _, group := range t.Meta.InnerInstructions {
		all = append(all, group.Instructions...)
	}
	for _, ix := range all {
		if ix.ProgramID != PumpSwap || len(ix.Accounts) < 9 || ix.Accounts[0] != pool {
			continue
		}
		kind := instructionKind(ix.Data)
		buy := strings.HasPrefix(kind, "buy")
		if kind == "" {
			continue
		}
		if out.Wallet != "" || (!buy && !strings.HasPrefix(kind, "sell")) || !ValidKey(ix.Accounts[1]) || base == quote {
			return WalletSwap{}, false
		}
		baseUser, quoteUser := 5, 6
		if ix.Accounts[3] == quote && ix.Accounts[4] == base {
			baseUser, quoteUser = quoteUser, baseUser
			buy = !buy
		} else if ix.Accounts[3] != base || ix.Accounts[4] != quote {
			return WalletSwap{}, false
		}
		b0, ok0 := balanceAt(t, t.Meta.PreTokenBalances, ix.Accounts[baseUser], base)
		b1, ok1 := balanceAt(t, t.Meta.PostTokenBalances, ix.Accounts[baseUser], base)
		q0, ok2 := balanceAt(t, t.Meta.PreTokenBalances, ix.Accounts[quoteUser], quote)
		q1, ok3 := balanceAt(t, t.Meta.PostTokenBalances, ix.Accounts[quoteUser], quote)
		if !ok0 || !ok1 || !ok2 || !ok3 {
			return WalletSwap{}, false
		}
		if !buy {
			b0, b1 = b1, b0
			q0, q1 = q1, q0
		}
		if b1 <= b0 || q0 <= q1 {
			return WalletSwap{}, false
		}
		out = WalletSwap{ix.Accounts[1], t.Transaction.Signatures[0], t.Slot, b1 - b0, q0 - q1, buy}
	}
	return out, out.Wallet != ""
}
