package shield

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"

	solana "github.com/gagliardetto/solana-go"
)

const WhirlpoolProgram = "whirLbMiicVdio4qvUfM5KAg6Ct8VwpYzGff3uctyCc"

// DecodeWhirlpool checks the Anchor account and the PDA that owns its vaults.
// Orca's mint A/B order is independent of the pair's displayed base and quote.
func DecodeWhirlpool(a *Account, pair Pair) (PoolState, bool) {
	if a == nil || a.Executable || a.Owner != WhirlpoolProgram || pair.DexID != "orca" {
		return PoolState{}, false
	}
	var enc []string
	if json.Unmarshal(a.Data, &enc) != nil || len(enc) != 2 || enc[1] != "base64" {
		return PoolState{}, false
	}
	b, err := base64.StdEncoding.DecodeString(enc[0])
	disc := sha256.Sum256([]byte("account:Whirlpool"))
	if err != nil || len(b) != 653 || !bytes.Equal(b[:8], disc[:8]) || allZero(b[8:40]) || binary.LittleEndian.Uint16(b[41:43]) == 0 || allZero(b[65:81]) || bytes.Compare(b[101:133], b[181:213]) >= 0 {
		return PoolState{}, false
	}
	program := solana.MustPublicKeyFromBase58(WhirlpoolProgram)
	key, err := solana.CreateProgramAddress([][]byte{[]byte("whirlpool"), b[8:40], b[101:133], b[181:213], b[43:45], b[40:41]}, program)
	if err != nil || key.String() != pair.PairAddress {
		return PoolState{}, false
	}
	p := PoolState{Base: PublicKey(b[101:133]), Quote: PublicKey(b[181:213]), BaseVault: PublicKey(b[133:165]), QuoteVault: PublicKey(b[213:245])}
	if p.Quote == pair.BaseToken.Address {
		p.Base, p.Quote = p.Quote, p.Base
		p.BaseVault, p.QuoteVault = p.QuoteVault, p.BaseVault
	}
	if p.Base != pair.BaseToken.Address || p.Quote != pair.QuoteToken.Address || allZero(b[133:165]) || allZero(b[213:245]) || p.BaseVault == p.QuoteVault {
		return PoolState{}, false
	}
	return p, true
}

func whirlpoolChecks(r *Report, c Candidate, e Evidence) (PoolState, bool) {
	chain := e.Chain
	account := chain.Values[r.Pool]
	if account != nil && account.Owner != WhirlpoolProgram {
		r.gate("Pool", "RISK", "POOL_PROGRAM", "The pool account owner differs from the Orca Whirlpool program.")
		return PoolState{}, false
	}
	p, ok := DecodeWhirlpool(account, c.Pair)
	if !ok {
		r.gate("Pool", "UNKNOWN", "WHIRLPOOL_IDENTITY", "The Whirlpool layout, derived address or mint pair could not be verified.")
		return p, false
	}
	for _, side := range []struct{ mint, vault string }{{p.Base, p.BaseVault}, {p.Quote, p.QuoteVault}} {
		m, v := chain.Values[side.mint], chain.Values[side.vault]
		_, _, mintOK := readMint(m)
		_, vaultOK := Vault(v, side.mint, r.Pool)
		if !mintOK || !vaultOK || m.Owner != v.Owner {
			r.gate("Pool", "UNKNOWN", "POOL_VAULTS", "Both Whirlpool mints and funded vaults controlled by its PDA must verify at one finalized slot.")
			return p, false
		}
	}
	r.gate("Pool", "PASS", "WHIRLPOOL_VAULTS", "Both mints and their funded Whirlpool-controlled vaults verified at one finalized slot.")
	// Liquidity belongs to individual positions. The pool account does not
	// establish that every position's withdrawal rights are permanently locked.
	if r.RuleVersion == PositionLockVersion || r.RuleVersion == FeeOffsetVersion || UsesCapBands(r.RuleVersion) {
		positionChecks(r, e.WhirlpoolPositions, chain.Slot)
	} else {
		r.gate("Pool", "UNKNOWN", "WHIRLPOOL_POSITION_LOCKS", "Outstanding position withdrawal rights have no verified lock inventory.")
	}
	return p, true
}
