package market

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
)

func TestPoolTraceFallbackRequiresFinalizedMatch(t *testing.T) {
	for _, tc := range []struct {
		name, genesis, signature string
		want                     bool
	}{
		{"valid", mainnetGenesis, "fixture-signature", true},
		{"wrong genesis", "other", "fixture-signature", false},
		{"different transaction", mainnetGenesis, "other", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := &http.Client{Transport: transport(func(req *http.Request) (*http.Response, error) {
				var call struct{ Method string }
				if err := json.NewDecoder(req.Body).Decode(&call); err != nil {
					t.Fatal(err)
				}
				if req.URL.Host != "mainnet.helius-rpc.com" {
					return providerResponse(map[string]any{"id": 1, "jsonrpc": "2.0", "error": map[string]int{"code": -32000}}), nil
				}
				var result any
				switch call.Method {
				case "getGenesisHash":
					result = tc.genesis
				case "getSignaturesForAddress":
					result = []any{map[string]any{"signature": "fixture-signature", "slot": 42, "confirmationStatus": "finalized", "err": nil}}
				case "getTransaction":
					result = map[string]any{"slot": 42, "transaction": map[string]any{"signatures": []string{tc.signature}}}
				default:
					t.Fatalf("unexpected method %s", call.Method)
				}
				return providerResponse(map[string]any{"jsonrpc": "2.0", "id": 1, "result": result}), nil
			})}
			rpc, err := NewSolana(client, "")
			if err != nil {
				t.Fatal(err)
			}
			s := Screener{Solana: rpc, HeliusKey: "fixture"}
			trace, provider, err := s.poolTrace(context.Background(), publicRPC, Pool)
			if (err == nil) != tc.want || (trace != nil) != tc.want || (tc.want && provider != "helius-mainnet") {
				t.Fatal("unexpected fallback result", provider, err)
			}
		})
	}
}
