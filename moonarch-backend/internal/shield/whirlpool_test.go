package shield

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"testing"

	solana "github.com/gagliardetto/solana-go"
)

func TestWhirlpoolIdentityVaultsAndHistoricalReplay(t *testing.T) {
	c, e := fixture()
	b := make([]byte, 653)
	disc := sha256.Sum256([]byte("account:Whirlpool"))
	copy(b, disc[:])
	copy(b[8:40], keyBytes(50))
	b[41], b[43], b[65] = 8, 8, 1
	mintA, mintB := keyBytes(2), keyBytes(3)
	if bytes.Compare(mintA, mintB) > 0 {
		mintA, mintB = mintB, mintA
	}
	copy(b[101:133], mintA)
	copy(b[181:213], mintB)
	copy(b[133:165], keyBytes(505))
	copy(b[213:245], keyBytes(606))
	pk, bump, err := solana.FindProgramAddress([][]byte{[]byte("whirlpool"), b[8:40], mintA, mintB, b[43:45]}, solana.MustPublicKeyFromBase58(WhirlpoolProgram))
	if err != nil {
		t.Fatal(err)
	}
	b[40] = bump
	c.Pair.DexID = "orca"
	c.Pair.PairAddress = pk.String()
	e.Pair = c.Pair
	encoded := func(b []byte) json.RawMessage { return raw([]string{base64.StdEncoding.EncodeToString(b), "base64"}) }
	a := &Account{Owner: WhirlpoolProgram, Data: encoded(b)}
	e.Chain.Values[pk.String()] = a
	e.Chain.Values[PublicKey(mintA)] = mintAccount("1000", nil)
	e.Chain.Values[PublicKey(mintB)] = mintAccount("1000", nil)
	e.Chain.Values[key(505)] = vaultAccount(PublicKey(mintA), pk.String())
	e.Chain.Values[key(606)] = vaultAccount(PublicKey(mintB), pk.String())
	has := func(r Report, code string) bool {
		for _, g := range r.Gates {
			if g.Code == code {
				return true
			}
		}
		return false
	}
	if !has(EvaluateVersion(LegacyVersion, c, e), "UNSUPPORTED_DEX") {
		t.Fatal("legacy replay changed")
	}
	for range 2 {
		p, ok := DecodeWhirlpool(a, c.Pair)
		if !ok || p.Base != c.Pair.BaseToken.Address || p.Quote != c.Pair.QuoteToken.Address {
			t.Fatal("incorrect orientation")
		}
		report := Evaluate(c, e)
		if !has(report, "WHIRLPOOL_VAULTS") || !has(report, "WHIRLPOOL_POSITION_LOCKS") || report.Verdict == "PASS" {
			t.Fatal(report.Gates)
		}
		old := e.Chain.Values[p.BaseVault]
		e.Chain.Values[p.BaseVault] = vaultAccount(p.Quote, pk.String())
		if !has(Evaluate(c, e), "POOL_VAULTS") {
			t.Fatal("foreign mint accepted")
		}
		e.Chain.Values[p.BaseVault] = vaultAccount(p.Base, key(55))
		if !has(Evaluate(c, e), "POOL_VAULTS") {
			t.Fatal("foreign owner accepted")
		}
		e.Chain.Values[p.BaseVault] = old
		c.Pair.BaseToken, c.Pair.QuoteToken = c.Pair.QuoteToken, c.Pair.BaseToken
		e.Pair = c.Pair
	}
	for _, tc := range []struct {
		name   string
		modify func([]byte) []byte
	}{
		{"length", func(b []byte) []byte { return b[:245] }},
		{"discriminator", func(b []byte) []byte { b[0] ^= 1; return b }},
		{"PDA seed", func(b []byte) []byte { b[8] ^= 1; return b }},
		{"bump", func(b []byte) []byte { b[40]++; return b }},
		{"repeated vault", func(b []byte) []byte { copy(b[213:245], b[133:165]); return b }},
	} {
		a.Data = encoded(tc.modify(bytes.Clone(b)))
		if _, ok := DecodeWhirlpool(a, c.Pair); ok {
			t.Fatal(tc.name)
		}
	}
	a.Data = encoded(b)
	a.Owner = PumpSwap
	if !has(Evaluate(c, e), "POOL_PROGRAM") {
		t.Fatal("wrong program accepted")
	}
}

func TestHolderSupplyMismatchReplaysByRuleVersion(t *testing.T) {
	c, e := fixture()
	e.Holders.MintSupply = "999"
	e.Holders.MintSupplySlot = e.Holders.Slot
	previous := EvaluateVersion(LegacyVersion, c, e)
	current := Evaluate(c, e)
	if previous.Verdict != "PASS" || current.Verdict != "BLOCK" {
		t.Fatal(previous.Verdict, current.Verdict)
	}
	for _, g := range current.Gates {
		if g.Code == "HOLDER_SUPPLY_MISMATCH" && g.Status == "UNKNOWN" {
			return
		}
	}
	t.Fatal("missing supply mismatch finding")
}
