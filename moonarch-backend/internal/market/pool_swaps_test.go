package market

import (
	"encoding/base64"
	"math"
	"testing"

	solkey "github.com/gagliardetto/solana-go"
	"moonarch-backend/internal/shield"
)

// Public mainnet event prefixes, in the native order emitted by each AMM.
func TestConfirmedPoolSwapEvents(t *testing.T) {
	const pumpPool = "Ho1aSG6WGH1FfXdEHrK2f4Ggt1Hoxo9s5jcLMDqeyeBz"
	const buy = "Z/RSHyz1d3fRaRxrAAAAADgxwCsDAAAAD/ASJwAAAACbKagGFwAAAA/wEicAAAAAuKBirtwgAABxVZZKjgEAAA/wEicAAAAAFAAAAAAAAAD24hMAAAAAAAUAAAAAAAAAvvgEAAAAAAAjKusmAAAAAC1H1yYAAAAA+YRcH9gE3+b4KvFrOFcSuDvi3oCtmZqcj/ZWaBDwGME="
	const orca = "4cpJr5MroJayNpDX0HWNHV2LiVDOx6m018ea6P+1xroNvWKhmDeTWwDMJhLVXHnaPAAAAAAAAAAANZSFknl52jwAAAAAAAAAAMlpHAAAAAAAv6P2AQAAAAAAAAAAAAAAAAAAAAAAAAAAiQIAAAAAAABgAAAAAAAAAA=="
	sell, _ := base64.StdEncoding.DecodeString(buy)
	copy(sell[:8], sellEvent[:8])
	for _, tc := range []struct {
		name, pool, program, encoded string
		price, scale                 float64
		native                       bool
	}{
		{"pump buy", pumpPool, shield.PumpSwap, buy, 655552527.0 / 13618917688 * 0.001, 0.001, true},
		{"reversed pump sell", pumpPool, shield.PumpSwap, base64.StdEncoding.EncodeToString(sell), 13618917688.0 / 655552527 * 1000, 1000, false},
		{"whirlpool B to A", Pool, shield.WhirlpoolProgram, orca, 1862089.0 / 32940991 * 1000, 1000, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := swapDecoder{solkey.MustPublicKeyFromBase58(tc.pool), tc.program, tc.native, tc.scale}
			invoke := "Program " + tc.program + " invoke [2]"
			success := "Program " + tc.program + " success"
			row := "Program data: " + tc.encoded
			logs := []string{"Program router invoke [1]", invoke, row, success, "Program router success"}
			out := d.trades(logs, "sig", 123, 1797024214)
			if len(out) != 1 || math.Abs(out[0].Price/tc.price-1) > 1e-12 || out[0].ID != "sig.2" || out[0].Slot != 123 {
				t.Fatal(out)
			}
			logs[4] = "Program router failed: cancelled"
			if got := d.trades(logs, "sig", 123, 1797024214); len(got) != 0 {
				t.Fatal(got)
			}
			if got := d.trades([]string{"Program unrelated invoke [1]", row, "Program unrelated success"}, "sig", 123, 1797024214); len(got) != 0 {
				t.Fatal(got)
			}
			d.pool = solkey.PublicKey{}
			if _, ok := d.event(tc.encoded, 1797024214); ok {
				t.Fatal("other pool accepted")
			}
		})
	}
}
