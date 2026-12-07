package shield

import (
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"math"
	"slices"
	"testing"
	"time"
)

func TestPumpSwapFeeReserveClassification(t *testing.T) {
	for _, tc := range []struct {
		name                      string
		lo, hi, protocol, creator uint64
		flag                      int
		want                      uint64
		block                     bool
	}{
		{"Buttcoin 6504", ^uint64(63145973), math.MaxUint64, 7016223, 56129751, 0, 63145974, false},
		{"HODL 6505", ^uint64(155980423), math.MaxUint64, 6295388, 149685036, 0, 155980424, false},
		{"positive boost", 1, 0, 0, 0, 0, 0, true},
		{"fees conceal positive boost", ^uint64(3), math.MaxUint64, 2, 3, 0, 0, true},
		{"zero virtual with fees", 0, 0, 1, 0, 0, 0, true},
		{"full u64", 1, math.MaxUint64, math.MaxUint64, 0, 0, math.MaxUint64, false},
		{"fee addition overflow", 0, math.MaxUint64, math.MaxUint64, 1, 0, 0, true},
		{"negative outside u64", 0, math.MaxUint64 - 1, 1, 0, 0, 0, true},
		{"mayhem", math.MaxUint64, math.MaxUint64, 1, 0, 243, 0, true},
		{"cashback", math.MaxUint64, math.MaxUint64, 1, 0, 244, 0, true},
		{"custom creator fee", math.MaxUint64, math.MaxUint64, 1, 0, 261, 0, true},
		{"editable fee", math.MaxUint64, math.MaxUint64, 1, 0, 269, 0, true},
		{"holder reward", math.MaxUint64, math.MaxUint64, 1, 0, 270, 0, true},
		{"unmodeled bytes", math.MaxUint64, math.MaxUint64, 1, 0, 287, 0, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := make([]byte, 301)
			copy(b, []byte{241, 154, 109, 4, 17, 177, 109, 188})
			binary.LittleEndian.PutUint64(b[245:], tc.lo)
			binary.LittleEndian.PutUint64(b[253:], tc.hi)
			binary.LittleEndian.PutUint64(b[271:], tc.protocol)
			binary.LittleEndian.PutUint64(b[279:], tc.creator)
			if tc.flag != 0 {
				b[tc.flag] = 1
			}
			p, ok := DecodePool(&Account{Owner: PumpSwap, Data: raw([]string{base64.StdEncoding.EncodeToString(b), "base64"})})
			if !ok || p.FeeOffset != tc.want || p.UnprovenReserves != tc.block {
				t.Fatalf("classification %+v %v", p, ok)
			}
		})
	}
}

func TestFeeOffsetVersionHistoryAndDepth(t *testing.T) {
	has := func(r Report, code string) bool {
		return slices.ContainsFunc(r.Gates, func(g Gate) bool { return g.Code == code })
	}
	c, e := fixture()
	a := e.Chain.Values[c.Pair.PairAddress]
	var data []string
	if err := json.Unmarshal(a.Data, &data); err != nil {
		t.Fatal(err)
	}
	b, err := base64.StdEncoding.DecodeString(data[0])
	if err != nil {
		t.Fatal(err)
	}
	binary.LittleEndian.PutUint64(b[245:], math.MaxUint64)
	binary.LittleEndian.PutUint64(b[253:], math.MaxUint64)
	binary.LittleEndian.PutUint64(b[271:], 1)
	a.Data = raw([]string{base64.StdEncoding.EncodeToString(b), "base64"})
	for _, rule := range []string{LegacyVersion, WhirlpoolVersion, PositionLockVersion} {
		if r := EvaluateVersion(rule, c, e); !has(r, "POOL_VARIANT") || has(r, "VIRTUAL_FEE_OFFSET") {
			t.Fatal("historical report changed", rule, r)
		}
	}
	r := Evaluate(c, e)
	if !has(r, "VIRTUAL_FEE_OFFSET") || !has(r, "EFFECTIVE_DEPTH_UNVERIFIED") || r.Verdict != "BLOCK" {
		t.Fatal(r)
	}
	_, sample := fixture()
	buy, sell := sample.Quotes[0], sample.Quotes[1]
	buy.Order.OutputMint, sell.Order.InputMint = WrappedSOL, WrappedSOL
	ref := &NativeReference{BuySequence: 1, SellSequence: 2, Buy: buy, Sell: sell}
	for _, tc := range []struct {
		mint  string
		units uint64
		ref   *NativeReference
		gate  string
	}{
		{USDC, 1, nil, "EFFECTIVE_QUOTE_EMPTY"},
		{USDC, 100_000_000_000, nil, "EFFECTIVE_DEPTH_UNVERIFIED"},
		{USDC, 100_000_000_001, nil, "EFFECTIVE_DEPTH_CHECKED"},
		{WrappedSOL, math.MaxUint64, nil, "EFFECTIVE_DEPTH_UNVERIFIED"},
		{WrappedSOL, math.MaxUint64, ref, "EFFECTIVE_DEPTH_CHECKED"},
		{c.Pair.BaseToken.Address, math.MaxUint64, ref, "EFFECTIVE_DEPTH_UNVERIFIED"},
	} {
		r := Report{AsOf: sample.DecisionAt, Verdict: "PASS", Features: map[string]float64{}}
		checkFeeOffsetDepth(&r, PoolState{FeeOffset: 1, Quote: tc.mint}, &Account{Owner: SPL}, tc.units, tc.ref, nil)
		if !has(r, tc.gate) {
			t.Fatal(tc, r)
		}
	}
	invalid := *ref
	invalid.Sell.Parent = "unlinked"
	if markSOLVault(100, sample.DecisionAt, &invalid) != nil || markSOLVault(100, sample.DecisionAt.Add(time.Minute), ref) != nil {
		t.Fatal("invalid or stale reference accepted")
	}
}

func TestSmallCapPaperDepthAndHistoricalReplay(t *testing.T) {
	c, e := fixture()
	e.Pair.MarketCap = ptr(150000.0)
	e.Pair.Liquidity.USD = ptr(20000.0)
	if r := Evaluate(c, e); r.Verdict != "PASS" || r.Features["minLiquidityUsd"] != 20000 {
		t.Fatal(r)
	}
	if r := EvaluateVersion(FeeOffsetVersion, c, e); r.Verdict != "BLOCK" {
		t.Fatal("v4 liquidity floor changed")
	}
	for _, tc := range []struct{ cap, want float64 }{{99999, 100000}, {100000, 20000}, {300001, 30001}, {1000000, 100000}, {50000000, 100000}} {
		if got := LiquidityFloor(Version, &tc.cap); got != tc.want {
			t.Fatal(tc, got)
		}
	}
	var data []string
	a := e.Chain.Values[c.Pair.PairAddress]
	if err := json.Unmarshal(a.Data, &data); err != nil {
		t.Fatal(err)
	}
	b, err := base64.StdEncoding.DecodeString(data[0])
	if err != nil {
		t.Fatal(err)
	}
	binary.LittleEndian.PutUint64(b[245:], 10)
	binary.LittleEndian.PutUint64(b[271:], 3)
	a.Data = raw([]string{base64.StdEncoding.EncodeToString(b), "base64"})
	has := func(r Report, code string) bool {
		return slices.ContainsFunc(r.Gates, func(g Gate) bool { return g.Code == code })
	}
	if r := Evaluate(c, e); !has(r, "BOOST_BOUNDED") || !has(r, "EFFECTIVE_DEPTH_UNVERIFIED") || r.Verdict != "BLOCK" {
		t.Fatal(r)
	}
	if r := EvaluateVersion(FeeOffsetVersion, c, e); !has(r, "POOL_VARIANT") {
		t.Fatal(r)
	}
	binary.LittleEndian.PutUint64(b[245:], math.MaxUint64)
	a.Data = raw([]string{base64.StdEncoding.EncodeToString(b), "base64"})
	if r := Evaluate(c, e); !has(r, "POOL_VARIANT") {
		t.Fatal(r)
	}
}
