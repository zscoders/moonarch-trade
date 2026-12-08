package market

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"net/http"
	"strconv"
	"testing"

	"moonarch-backend/internal/shield"
)

func TestIndexedPageAtCapacityUsesIndependentFinalizedInventory(t *testing.T) {
	raw := make([]byte, 129)
	raw[0], raw[32], raw[64], raw[108] = 1, 2, 1, 1
	mint := shield.PublicKey(raw[:32])
	rows := make([]programAccount, 4975)
	for i := range rows {
		key := make([]byte, 32)
		binary.LittleEndian.PutUint32(key, uint32(i+1))
		rows[i].Pubkey = shield.PublicKey(key)
		rows[i].Account.Owner = shield.Token2022
		rows[i].Account.Data = []string{base64.StdEncoding.EncodeToString(raw), "base64"}
	}
	var calls int
	client := &http.Client{Transport: transport(func(req *http.Request) (*http.Response, error) {
		calls++
		var call struct {
			Method string
			Params []json.RawMessage
		}
		if err := json.NewDecoder(req.Body).Decode(&call); err != nil {
			t.Fatal(err)
		}
		var cfg struct {
			MinContextSlot uint64
			Commitment     string
		}
		if len(call.Params) != 2 || json.Unmarshal(call.Params[1], &cfg) != nil || cfg.Commitment != "finalized" {
			t.Fatal("invalid inventory request")
		}
		var result any
		switch {
		case calls == 1 && call.Method == "getProgramAccountsV2" && cfg.MinContextSlot == 100:
			result = map[string]any{"context": map[string]int{"slot": 105}, "value": map[string]any{"accounts": rows[:4096], "paginationKey": "more"}}
		case calls == 2 && call.Method == "getProgramAccounts" && cfg.MinContextSlot == 105:
			result = map[string]any{"context": map[string]int{"slot": 110}, "value": rows}
		default:
			t.Fatal("unexpected request", calls, call.Method, cfg)
		}
		return providerResponse(map[string]any{"jsonrpc": "2.0", "id": 1, "result": result}), nil
	})}
	rpc, _ := NewSolana(client, "")
	h, err := rpc.heliusHolders(context.Background(), publicRPC, mint, shield.Token2022, 100)
	if err != nil || calls != 2 || h.Slot != 110 || h.Mode != "complete" || len(h.Rows) != len(rows) || h.AddressSource != "getProgramAccounts" {
		t.Fatalf("full finalized inventory: calls=%d slot=%d mode=%s rows=%d err=%v", calls, h.Slot, h.Mode, len(h.Rows), err)
	}
}

func TestIndexedHolderContinuesAcrossEmptyFilteredPages(t *testing.T) {
	raw := make([]byte, 129)
	raw[0], raw[32], raw[64], raw[108] = 1, 2, 10, 1
	mint := shield.PublicKey(raw[:32])
	for _, program := range []string{shield.SPL, shield.Token2022} {
		for _, final := range []bool{true, false} {
			calls, fullReads := 0, 0
			client := &http.Client{Transport: transport(func(req *http.Request) (*http.Response, error) {
				var body struct {
					Method string
					Params []json.RawMessage
				}
				if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
					t.Fatal(err)
				}
				if body.Method == "getProgramAccounts" {
					fullReads++
					return providerResponse(map[string]any{"jsonrpc": "2.0", "id": 1, "error": map[string]int{"code": -32000}}), nil
				}
				var cfg struct {
					PaginationKey string
					Limit         int
				}
				if len(body.Params) != 2 || json.Unmarshal(body.Params[1], &cfg) != nil || cfg.Limit != 4096 ||
					(calls == 0 && cfg.PaginationKey != "") || (calls > 0 && cfg.PaginationKey != strconv.Itoa(calls)) {
					t.Fatal("incorrect continuation")
				}
				calls++
				if calls > 3 {
					t.Fatal("excessive empty-page reads")
				}
				rows := []any{}
				cursor := strconv.Itoa(calls)
				if final && calls == 3 {
					cursor = ""
					rows = append(rows, map[string]any{"pubkey": Pool, "account": map[string]any{"owner": program, "data": []string{base64.StdEncoding.EncodeToString(raw), "base64"}}})
				}
				result := map[string]any{"context": map[string]any{"slot": 100}, "value": map[string]any{"accounts": rows, "paginationKey": cursor}}
				return providerResponse(map[string]any{"jsonrpc": "2.0", "id": 1, "result": result}), nil
			})}
			rpc, _ := NewSolana(client, "")
			h, err := rpc.heliusHolders(context.Background(), publicRPC, mint, program, 100)
			if calls != 3 || (final && (fullReads != 0 || err != nil || h.Mode != "complete" || len(h.Rows) != 1)) ||
				(!final && (fullReads != 1 || IssueCode(err) != "HOLDER_SCAN_INCOMPLETE")) {
				t.Fatalf("empty filtered pages: final=%v calls=%d holdings=%+v err=%v", final, calls, h, err)
			}
		}
	}
}

func TestHolderRefreshRequiresOneBankAndAllPublicSupply(t *testing.T) {
	for _, program := range []string{shield.SPL, shield.Token2022} {
		for _, tc := range []struct {
			name, amount, mode string
			slot               uint64
			duplicate          bool
		}{
			{"all", "12", "complete", 100, false},
			{"missing positive account", "11", "partial", 100, false},
			{"too much", "13", "", 100, false},
			{"stale bank", "12", "", 99, false},
			{"duplicate candidate", "12", "", 100, true},
		} {
			t.Run(program+"/"+tc.name, func(t *testing.T) {
				keys := []string{Pool, sol}
				if tc.duplicate {
					keys[1] = Pool
				}
				client := &http.Client{Transport: transport(func(req *http.Request) (*http.Response, error) {
					var call struct {
						Method string
						Params []json.RawMessage
					}
					if err := json.NewDecoder(req.Body).Decode(&call); err != nil {
						t.Fatal(err)
					}
					var requested []string
					var cfg struct {
						Commitment     string
						MinContextSlot uint64
					}
					if call.Method != "getMultipleAccounts" || len(call.Params) != 2 ||
						json.Unmarshal(call.Params[0], &requested) != nil || len(requested) != 3 ||
						requested[0] != shield.USDC || requested[1] != Pool || requested[2] != sol ||
						json.Unmarshal(call.Params[1], &cfg) != nil || cfg.Commitment != "finalized" || cfg.MinContextSlot != 100 {
						t.Fatal("mint and candidates must share one finalized read")
					}
					m := shield.Account{Owner: program, Data: json.RawMessage(`{"parsed":{"type":"mint","info":{"mintAuthority":null,"freezeAuthority":null,"decimals":6,"isInitialized":true,"supply":"12"}}}`)}
					raw, _ := json.Marshal(map[string]any{"parsed": map[string]any{"type": "account", "info": map[string]any{"mint": shield.USDC, "owner": Pool, "state": "initialized", "delegate": sol, "delegatedAmount": map[string]string{"amount": "12"}, "tokenAmount": map[string]string{"amount": tc.amount}}}})
					v := shield.Account{Owner: program, Data: raw}
					return providerResponse(map[string]any{"jsonrpc": "2.0", "id": 1, "result": map[string]any{"context": map[string]uint64{"slot": tc.slot}, "value": []any{m, v, nil}}}), nil
				})}
				rpc, _ := NewSolana(client, "")
				h, err := rpc.refreshHolders(context.Background(), publicRPC, shield.USDC, program, 100, 7, keys)
				if tc.mode == "" {
					if err == nil {
						t.Fatal("invalid holder proof accepted")
					}
					return
				}
				if err != nil || h.Mode != tc.mode || h.MintSupply != "12" || h.SeedSnapshot != 7 || len(h.Rows) != 1 || h.Rows[0].Delegate != sol || h.Rows[0].Delegated != "12" {
					t.Fatalf("holdings %+v, err %v", h, err)
				}
			})
		}
	}
}

func TestIndexedHolderPages(t *testing.T) {
	for _, program := range []string{shield.SPL, shield.Token2022} {
		for _, tc := range []struct {
			name            string
			secondSlot      uint64
			secondKey, next string
			ok              bool
		}{
			{"end of inventory", 100, sol, "", true},
			{"new bank with full inventory", 101, sol, "", true},
			{"mixed slots", 101, sol, "", false},
			{"duplicate account", 100, Pool, "", false},
			{"repeated cursor", 100, sol, Pool, false},
		} {
			t.Run(program+"/"+tc.name, func(t *testing.T) {
				const testKey = "unit-test-only"
				raw := make([]byte, 129)
				raw[0], raw[32], raw[64], raw[108] = 1, 2, 10, 1
				mint := shield.PublicKey(raw[:32])
				c := shield.Candidate{}
				c.Pair.BaseToken.Address = mint
				mintAccount := &shield.Account{Owner: program, Data: json.RawMessage(`{"parsed":{"type":"mint","info":{"mintAuthority":null,"freezeAuthority":null,"decimals":6,"isInitialized":true,"supply":"20"}}}`)}
				e := shield.Evidence{Chain: shield.Accounts{Slot: 100, Values: map[string]*shield.Account{mint: mintAccount}}, Issues: map[string]string{}}
				pages := 0
				client := &http.Client{Transport: transport(func(req *http.Request) (*http.Response, error) {
					var call struct {
						Method string
						Params []json.RawMessage
					}
					if req.URL.Host == "mainnet.helius-rpc.com" && req.URL.Query().Get("api-key") != testKey {
						t.Fatal("missing configured credential")
					}
					if req.URL.Host != "mainnet.helius-rpc.com" {
						if req.URL.RawQuery != "" {
							t.Fatal("credential sent to fallback")
						}
						res := providerResponse(nil)
						res.StatusCode = http.StatusServiceUnavailable
						return res, nil
					}
					if err := json.NewDecoder(req.Body).Decode(&call); err != nil {
						t.Fatal(err)
					}
					var result any
					account := map[string]any{"owner": program, "data": []string{base64.StdEncoding.EncodeToString(raw), "base64"}}
					switch call.Method {
					case "getGenesisHash":
						result = mainnetGenesis
					case "getProgramAccountsV2":
						var cfg struct {
							Limit                     int
							Commitment, PaginationKey string
							MinContextSlot            uint64
							WithContext               bool
						}
						var requested string
						if len(call.Params) != 2 || json.Unmarshal(call.Params[0], &requested) != nil || requested != program || json.Unmarshal(call.Params[1], &cfg) != nil ||
							cfg.Limit != 4096-pages || cfg.Commitment != "finalized" || cfg.MinContextSlot != 100 || !cfg.WithContext || (pages == 1 && cfg.PaginationKey != Pool) {
							t.Fatal("incorrect holder query")
						}
						pages++
						key, cursor, slot := Pool, Pool, uint64(100)
						if pages == 2 {
							key, cursor, slot = tc.secondKey, tc.next, tc.secondSlot
						} else if pages > 2 {
							t.Fatal("unbounded cursor")
						}
						result = map[string]any{"context": map[string]any{"slot": slot}, "value": map[string]any{"accounts": []any{map[string]any{"pubkey": key, "account": account}}, "paginationKey": cursor}}
					case "getProgramAccounts":
						var cfg struct {
							MinContextSlot uint64
							Commitment     string
						}
						if tc.secondSlot != 101 || pages != 2 || len(call.Params) != 2 || json.Unmarshal(call.Params[1], &cfg) != nil || cfg.MinContextSlot != 101 || cfg.Commitment != "finalized" {
							t.Fatal("full read must start at the newer finalized bank")
						}
						slot := uint64(102)
						if !tc.ok {
							slot = 100
						}
						result = map[string]any{"context": map[string]any{"slot": slot}, "value": []any{map[string]any{"pubkey": usdc, "account": account}, map[string]any{"pubkey": sol, "account": account}}}
					case "getTokenLargestAccounts":
						return providerResponse(map[string]any{"jsonrpc": "2.0", "id": 1, "error": map[string]int{"code": -32000}}), nil
					default:
						t.Fatalf("unexpected method %s", call.Method)
					}
					return providerResponse(map[string]any{"jsonrpc": "2.0", "id": 1, "result": result}), nil
				})}
				rpc, _ := NewSolana(client, "")
				s := Screener{HeliusKey: testKey, Solana: rpc}
				h, err := s.captureHolders(context.Background(), publicRPC, c, &e, program)
				if tc.ok {
					wantSlot, wantKey, wantSource := uint64(100), Pool, ""
					if tc.secondSlot != 100 {
						wantSlot, wantKey, wantSource = 102, usdc, "getProgramAccounts"
					}
					if err != nil || h.Mode != "complete" || h.Slot != wantSlot || len(h.Rows) != 2 || h.Rows[0].Address != wantKey || h.AddressSource != wantSource || h.Provider != "helius-mainnet" || h.MintSupply != "20" || h.MintSupplySlot != 100 {
						t.Fatalf("inventory %+v err %v", h, err)
					}
				} else if err == nil || h.Mode == "complete" {
					t.Fatal("invalid page accepted")
				}
				encoded, _ := json.Marshal(e)
				if pages != 2 || bytes.Contains(encoded, []byte(testKey)) {
					t.Fatal("pagination or redaction failure")
				}
			})
		}
	}
}

func TestPublicHolderSamplesUseBoundedFinalizedBank(t *testing.T) {
	for _, src := range []string{"screen-archive", "rugcheck"} {
		t.Run(src, func(t *testing.T) {
			mint := usdc
			keys := make([]string, 20)
			for i := range keys {
				b := make([]byte, 32)
				b[31] = byte(i + 1)
				keys[i] = shield.PublicKey(b)
			}
			m := &shield.Account{Owner: shield.SPL, Data: json.RawMessage(`{"parsed":{"type":"mint","info":{"decimals":6,"supply":"1000","mintAuthority":null,"freezeAuthority":null,"isInitialized":true}}}`)}
			c := shield.Candidate{}
			c.Pair.BaseToken.Address = mint
			e := shield.Evidence{Chain: shield.Accounts{Slot: 100, Values: map[string]*shield.Account{mint: m}}, Issues: map[string]string{}}
			var gets, banks int
			client := &http.Client{Transport: transport(func(req *http.Request) (*http.Response, error) {
				if req.Method == "GET" {
					gets++
					if req.URL.Host != "api.rugcheck.xyz" || req.URL.Path != "/v1/tokens/"+mint+"/report" {
						t.Fatal(req.URL)
					}
					holders := []map[string]any{}
					for _, key := range keys {
						holders = append(holders, map[string]any{"address": key, "amount": 999999, "owner": "untrusted"})
					}
					return providerResponse(map[string]any{"mint": mint, "tokenProgram": shield.SPL, "topHolders": holders}), nil
				}
				var q struct {
					Method string
					Params []json.RawMessage
				}
				if err := json.NewDecoder(req.Body).Decode(&q); err != nil {
					t.Fatal(err)
				}
				if q.Method == "getProgramAccounts" {
					resp := providerResponse(nil)
					resp.StatusCode = 403
					return resp, nil
				}
				if q.Method != "getMultipleAccounts" {
					t.Fatal(q.Method)
				}
				banks++
				var reqKeys []string
				var cfg struct {
					MinContextSlot uint64
					Commitment     string
				}
				if json.Unmarshal(q.Params[0], &reqKeys) != nil || json.Unmarshal(q.Params[1], &cfg) != nil || len(reqKeys) != 10 || reqKeys[0] != mint || reqKeys[9] != keys[8] || cfg.Commitment != "finalized" || cfg.MinContextSlot != 100 {
					t.Fatal("unexpected batch", reqKeys, cfg)
				}
				values := []*shield.Account{m}
				for range reqKeys[1:] {
					data, _ := json.Marshal(map[string]any{"parsed": map[string]any{"type": "account", "info": map[string]any{"mint": mint, "owner": Pool, "state": "initialized", "tokenAmount": map[string]string{"amount": "30"}}}})
					values = append(values, &shield.Account{Owner: shield.SPL, Data: data})
				}
				return providerResponse(map[string]any{"jsonrpc": "2.0", "id": 1, "result": map[string]any{"context": map[string]uint64{"slot": 101}, "value": values}}), nil
			})}
			rpc, _ := NewSolana(client, "")
			s := Screener{Solana: rpc}
			if src == "screen-archive" {
				s.KnownHolders = func(context.Context, string) (int64, []string, error) { return 23, keys, nil }
			}
			h, err := s.captureHolders(context.Background(), publicRPC, c, &e, shield.SPL)
			if err != nil || (src == "rugcheck") != (gets == 1) || banks != 1 || h.MintSupplySlot != 101 || h.Slot != 101 || h.MintSupply != "1000" || h.Mode != "partial" || h.AddressSource != src || len(h.Rows) != 9 || h.Rows[0].Amount != "30" || h.Rows[0].Owner != Pool {
				t.Fatalf("%+v: %v", h, err)
			}
		})
	}
}
