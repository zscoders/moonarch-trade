package shield

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"math/big"
	"math/bits"
	"slices"
	"strconv"
	"strings"
)

const digits = "123456789ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz"

func PublicKey(b []byte) string {
	n := new(big.Int).SetBytes(b)
	var out []byte
	rem := new(big.Int)
	for n.Sign() > 0 {
		n.QuoRem(n, big.NewInt(58), rem)
		out = append(out, digits[rem.Int64()])
	}
	for _, v := range b {
		if v != 0 {
			break
		}
		out = append(out, '1')
	}
	slices.Reverse(out)
	return string(out)
}
func ValidKey(s string) bool {
	if len(s) < 32 || len(s) > 44 {
		return false
	}
	n := new(big.Int)
	for _, c := range s {
		i := strings.IndexRune(digits, c)
		if i < 0 {
			return false
		}
		n.Mul(n, big.NewInt(58))
		n.Add(n, big.NewInt(int64(i)))
	}
	return len(s)-len(strings.TrimLeft(s, "1"))+len(n.Bytes()) == 32
}

func tokenProgram(p string) bool { return p == SPL || p == Token2022 }
func parsed(a *Account, kind string, target any) bool {
	if a == nil || a.Executable || !tokenProgram(a.Owner) {
		return false
	}
	var d struct {
		Parsed struct {
			Type string
			Info json.RawMessage
		}
	}
	return json.Unmarshal(a.Data, &d) == nil && d.Parsed.Type == kind && len(d.Parsed.Info) > 0 && json.Unmarshal(d.Parsed.Info, target) == nil
}

type mintInfo struct {
	MintAuthority, FreezeAuthority json.RawMessage
	IsInitialized                  bool
	Decimals                       *uint8
	Supply                         string
	Extensions                     []struct {
		Extension string
		State     struct{ Mint, MetadataAddress string }
	}
}

func readMint(a *Account) (mintInfo, uint64, bool) {
	var m mintInfo
	if !parsed(a, "mint", &m) || !m.IsInitialized || m.Decimals == nil || len(m.MintAuthority) == 0 || len(m.FreezeAuthority) == 0 {
		return m, 0, false
	}
	n, err := strconv.ParseUint(m.Supply, 10, 64)
	return m, n, err == nil
}

// PublicMintSupply excludes mints whose circulating supply cannot be established
// from the ordinary token-account amount field.
func PublicMintSupply(addr string, a *Account) (uint64, bool) {
	m, n, ok := readMint(a)
	if !ok || n == 0 || addr == "So11111111111111111111111111111111111111112" {
		return 0, false
	}
	for _, ext := range m.Extensions {
		if !metadataExtension(a.Owner, addr, ext.Extension, ext.State.Mint, ext.State.MetadataAddress) {
			return 0, false
		}
	}
	return n, true
}

func metadataExtension(program, addr, name, mint, metadata string) bool {
	return program == Token2022 && ((name == "metadataPointer" && metadata == addr) || (name == "tokenMetadata" && mint == addr))
}

func mintChecks(r *Report, addr string, a *Account) (uint64, bool) {
	if a != nil && !tokenProgram(a.Owner) {
		r.gate("Mint", "RISK", "TOKEN_PROGRAM", "The account belongs to an unsupported token program.")
		return 0, false
	}
	m, n, ok := readMint(a)
	if !ok || n == 0 {
		r.gate("Mint", "UNKNOWN", "MINT_DATA", "An initialized mint with explicit authority fields and positive supply is required.")
		return 0, false
	}
	before := len(r.Gates)
	if string(m.MintAuthority) != "null" {
		r.gate("Mint", "RISK", "MINT_AUTHORITY", "The mint authority can issue additional supply.")
	}
	if string(m.FreezeAuthority) != "null" {
		r.gate("Mint", "RISK", "FREEZE_AUTHORITY", "The freeze authority can lock token accounts.")
	}
	for _, e := range m.Extensions {
		if metadataExtension(a.Owner, addr, e.Extension, e.State.Mint, e.State.MetadataAddress) {
			continue
		}
		r.gate("Mint", "RISK", "TOKEN_EXTENSION", "Unapproved token extension: "+e.Extension+".")
	}
	if len(r.Gates) == before {
		r.gate("Mint", "PASS", "MINT_CHECKED", "Mint and freeze authorities are revoked. All reported extensions are allowed.")
	}
	return n, true
}

type PoolState struct {
	Base, Quote, LP, BaseVault, QuoteVault, Creator string
	Issued                                          uint64
	Unsupported                                     bool
	UnprovenReserves                                bool
	FeeOffset                                       uint64
	Boost, PendingFees                              uint64
	reversed                                        bool // Vaults follow the displayed pair; fees and instruction order remain native.
}

func DecodePool(a *Account) (PoolState, bool) {
	var p PoolState
	if a == nil || a.Executable || a.Owner != PumpSwap {
		return p, false
	}
	var enc []string
	if json.Unmarshal(a.Data, &enc) != nil || len(enc) != 2 || enc[1] != "base64" {
		return p, false
	}
	b, err := base64.StdEncoding.DecodeString(enc[0])
	if err != nil || (len(b) != 243 && len(b) != 301 && len(b) != 245) || !bytes.Equal(b[:8], []byte{241, 154, 109, 4, 17, 177, 109, 188}) {
		return p, false
	}
	p = PoolState{Base: PublicKey(b[43:75]), Quote: PublicKey(b[75:107]), LP: PublicKey(b[107:139]), BaseVault: PublicKey(b[139:171]), QuoteVault: PublicKey(b[171:203]), Issued: binary.LittleEndian.Uint64(b[203:211]), Creator: PublicKey(b[211:243])}
	// Reject unmodeled layouts, mayhem mode or virtual quote reserves.
	p.Unsupported = len(b) > 301 || (len(b) > 243 && b[243] != 0) || (len(b) > 245 && !allZero(b[245:min(261, len(b))])) || (len(b) > 270 && b[270] != 0)
	p.UnprovenReserves = p.Unsupported
	if len(b) == 301 {
		fees, carry := bits.Add64(binary.LittleEndian.Uint64(b[271:279]), binary.LittleEndian.Uint64(b[279:287]), 0)
		virtualLo, virtualHi := binary.LittleEndian.Uint64(b[245:253]), binary.LittleEndian.Uint64(b[253:261])
		// In the signed i128 layout, -fees has all high bits set and a low
		// limb of 0-fees. A sum too large for the u64 quote vault cannot qualify.
		// A plain operating layout may carry a documented pricing boost.
		// Keep this separate from funded vault units and from legacy decoding.
		if carry == 0 && allZero(b[243:245]) && allZero(b[261:271]) && allZero(b[287:]) {
			boost, addCarry := bits.Add64(virtualLo, fees, 0)
			if (virtualHi == 0 && addCarry == 0) || (virtualHi == ^uint64(0) && addCarry == 1) {
				p.Boost, p.PendingFees = boost, fees
			}
		}
		p.UnprovenReserves = p.Unsupported || fees != 0 || carry != 0 || b[244] > 1 || b[269] > 1 || !allZero(b[287:])
		if fees > 0 && carry == 0 && virtualHi == ^uint64(0) && virtualLo == 0-fees &&
			allZero(b[243:245]) && allZero(b[261:271]) && allZero(b[287:]) {
			p.FeeOffset, p.UnprovenReserves = fees, false
		}
	}
	return p, true
}

// ForPair aligns mint and vault identities with the token being screened.
func (p PoolState) ForPair(pair Pair) (PoolState, bool) {
	if p.Quote == pair.BaseToken.Address && p.Base == pair.QuoteToken.Address {
		p.Base, p.Quote = p.Quote, p.Base
		p.BaseVault, p.QuoteVault = p.QuoteVault, p.BaseVault
		p.reversed = true
	}
	return p, p.Base == pair.BaseToken.Address && p.Quote == pair.QuoteToken.Address && p.Base != p.Quote && p.BaseVault != p.QuoteVault
}

func allZero(b []byte) bool {
	for _, x := range b {
		if x != 0 {
			return false
		}
	}
	return true
}

type tokenAccount struct {
	Mint, Owner, State, Delegate, CloseAuthority string
	TokenAmount                                  struct{ Amount string }
	Extensions                                   []struct{ Extension string }
}

func Vault(a *Account, mint, owner string) (uint64, bool) {
	var t tokenAccount
	if !parsed(a, "account", &t) || t.Mint != mint || t.Owner != owner || t.State != "initialized" || t.Delegate != "" || (t.CloseAuthority != "" && t.CloseAuthority != owner) {
		return 0, false
	}
	for _, e := range t.Extensions {
		if e.Extension != "immutableOwner" {
			return 0, false
		}
	}
	n, err := strconv.ParseUint(t.TokenAmount.Amount, 10, 64)
	return n, err == nil && n > 0
}
func poolChecks(r *Report, c Candidate, e Evidence) (PoolState, bool) {
	chain := e.Chain
	a := chain.Values[r.Pool]
	if c.Pair.DexID != "pumpswap" {
		r.gate("Pool", "UNKNOWN", "UNSUPPORTED_DEX", "Withdrawal control has no decoder for this DEX.")
		return PoolState{}, false
	}
	if a != nil && a.Owner != PumpSwap {
		r.gate("Pool", "RISK", "POOL_PROGRAM", "The on-chain owner differs from the expected PumpSwap program.")
		return PoolState{}, false
	}
	p, ok := DecodePool(a)
	if !ok {
		r.gate("Pool", "UNKNOWN", "POOL_LAYOUT", "The pool layout or reserve model could not be verified.")
		return p, false
	}
	usesFeeModel := r.RuleVersion == FeeOffsetVersion || UsesCapBands(r.RuleVersion)
	fundedBoost := UsesCapBands(r.RuleVersion) && p.Boost > 0
	if (usesFeeModel && p.UnprovenReserves && !fundedBoost) || (!usesFeeModel && p.Unsupported) {
		r.gate("Pool", "UNKNOWN", "POOL_VARIANT", "This Pool uses a virtual reserve or an unsupported operating mode.")
	}
	if r.RuleVersion == Version {
		p, _ = p.ForPair(c.Pair)
	}
	if p.Base != r.Mint || p.Quote != c.Pair.QuoteToken.Address || p.Base == p.Quote || p.BaseVault == p.QuoteVault {
		r.gate("Pool", "RISK", "POOL_IDENTITY", "Pool mints or vault identities disagree with the discovery record.")
		return p, false
	}
	baseUnits, baseOK := Vault(chain.Values[p.BaseVault], p.Base, r.Pool)
	quoteUnits, quoteOK := Vault(chain.Values[p.QuoteVault], p.Quote, r.Pool)
	if !baseOK || !quoteOK {
		r.gate("Pool", "UNKNOWN", "POOL_VAULTS", "Both funded, pool-controlled vaults must be verified.")
		return p, false
	}
	if fundedBoost || (usesFeeModel && p.FeeOffset != 0) {
		checkPumpDepth(r, p, e, baseUnits, quoteUnits)
	}
	lp, supply, lpOK := readMint(chain.Values[p.LP])
	if !lpOK || p.Issued == 0 || supply > p.Issued || string(lp.MintAuthority) != strconv.Quote(r.Pool) || string(lp.FreezeAuthority) != "null" || len(lp.Extensions) > 0 {
		r.gate("Pool", "UNKNOWN", "LP_CONTROL", "The LP mint authority, supply or withdrawal accounting could not be verified.")
	} else if supply != 0 {
		r.Features["redeemableLpPct"] = 100 * float64(supply) / float64(p.Issued)
		r.gate("Pool", "RISK", "REDEEMABLE_LP", "Outstanding LP tokens retain a claim on pool reserves.")
	} else {
		r.gate("Pool", "PASS", "LP_BURNED", "Both vaults are pool-controlled and the LP mint has zero redeemable supply.")
	}
	return p, true
}
