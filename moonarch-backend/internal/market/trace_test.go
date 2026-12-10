package market

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
)

func TestLastTraceReadsVersionedTransactions(t *testing.T) {
	for _, version := range []any{"legacy", 0, 1} {
		t.Run(fmt.Sprint(version), func(t *testing.T) {
			client := &http.Client{Transport: transport(func(req *http.Request) (*http.Response, error) {
				var call struct {
					Method string
					Params []json.RawMessage
				}
				if err := json.NewDecoder(req.Body).Decode(&call); err != nil {
					t.Fatal(err)
				}
				var result any
				switch call.Method {
				case "getSignaturesForAddress":
					result = []any{map[string]any{"signature": "fixture-signature", "slot": 42, "confirmationStatus": "finalized", "err": nil}}
				case "getTransaction":
					var cfg struct {
						Encoding, Commitment           string
						MaxSupportedTransactionVersion int
					}
					if len(call.Params) != 2 || json.Unmarshal(call.Params[1], &cfg) != nil || cfg.Encoding != "jsonParsed" || cfg.Commitment != "finalized" {
						t.Fatal("expected finalized parsed transaction request")
					}
					if version == 1 && cfg.MaxSupportedTransactionVersion < 1 {
						return providerResponse(map[string]any{"jsonrpc": "2.0", "id": 1, "error": map[string]int{"code": -32015}}), nil
					}
					result = map[string]any{
						"version": version, "slot": 42, "blockTime": 1800000000,
						"transaction": map[string]any{"signatures": []string{"fixture-signature"}, "message": map[string]any{
							"transactionConfig": map[string]int{"computeUnitLimit": 200000, "priorityFee": 0},
							"accountKeys":       []any{map[string]string{"pubkey": Pool}},
							"instructions":      []any{map[string]any{"programId": "fixture-program", "accounts": []string{Pool}, "data": "fixture-data"}},
						}},
						"meta": map[string]any{"err": nil, "preTokenBalances": []any{map[string]any{"accountIndex": 0, "mint": "fixture-mint", "uiTokenAmount": map[string]string{"amount": "100"}}}},
					}
				default:
					t.Fatalf("unexpected method %s", call.Method)
				}
				return providerResponse(map[string]any{"jsonrpc": "2.0", "id": 1, "result": result}), nil
			})}
			rpc, err := NewSolana(client, "")
			if err != nil {
				t.Fatal(err)
			}
			trace, err := rpc.lastTrace(context.Background(), publicRPC, Pool)
			if err != nil {
				t.Fatal(err)
			}
			if trace.Transaction.Message.AccountKeys[0].Pubkey != Pool || trace.Transaction.Message.Instructions[0].Accounts[0] != Pool || trace.Meta.PreTokenBalances[0].UiTokenAmount.Amount != "100" || string(trace.Meta.Err) != "null" {
				t.Fatal("activity evidence was not preserved")
			}
		})
	}
}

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
