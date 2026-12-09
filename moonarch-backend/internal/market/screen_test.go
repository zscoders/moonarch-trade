package market

import (
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"net/http"
	"testing"
	"time"

	"moonarch-backend/internal/shield"
)

func TestMintHolderRPCShapeAndDelegation(t *testing.T) {
	mintBytes, owner, delegate := make([]byte, 32), make([]byte, 32), make([]byte, 32)
	mintBytes[31] = 1
	owner[31] = 2
	delegate[31] = 3
	mint := shield.PublicKey(mintBytes)
	b := make([]byte, 129)
	copy(b, mintBytes)
	copy(b[32:], owner)
	binary.LittleEndian.PutUint64(b[64:], 12)
	binary.LittleEndian.PutUint32(b[72:], 1)
	copy(b[76:], delegate)
	b[108] = 1
	binary.LittleEndian.PutUint64(b[121:], 12)
	var mismatch bool
	client := &http.Client{Transport: transport(func(r *http.Request) (*http.Response, error) {
		var request struct {
			Method string
			Params []json.RawMessage
		}
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Fatal(err)
		}
		var cfg struct {
			Filters        []json.RawMessage
			Commitment     string
			MinContextSlot uint64
			DataSlice      struct{ Offset, Length int }
			WithContext    bool
		}
		if request.Method != "getProgramAccounts" || json.Unmarshal(request.Params[1], &cfg) != nil || len(cfg.Filters) != 2 || string(cfg.Filters[0]) != `"tokenAccountState"` || cfg.Commitment != "finalized" || !cfg.WithContext || cfg.MinContextSlot != 10 || cfg.DataSlice.Length != 129 {
			t.Fatal("invalid finalized holder request")
		}
		var f struct {
			Memcmp struct {
				Offset int
				Bytes  string
			}
		}
		if json.Unmarshal(cfg.Filters[1], &f) != nil || f.Memcmp.Offset != 0 || f.Memcmp.Bytes != mint {
			t.Fatal("wrong mint filter")
		}
		if mismatch {
			b[0] = 1
		}
		return providerResponse(map[string]any{"jsonrpc": "2.0", "id": 1, "result": map[string]any{"context": map[string]any{"slot": 10}, "value": []any{map[string]any{"pubkey": Pool, "account": map[string]any{"owner": shield.Token2022, "data": []string{base64.StdEncoding.EncodeToString(b), "base64"}}}}}}), nil
	})}
	s, _ := NewSolana(client, "")
	h, err := s.holders(context.Background(), publicRPC, mint, shield.Token2022, 10)
	if err != nil || len(h.Rows) != 1 || h.Rows[0].Delegate != shield.PublicKey(delegate) || h.Rows[0].Owner != shield.PublicKey(owner) || h.Rows[0].Delegated != "12" || h.Mode != "complete" {
		t.Fatalf("%+v %v", h, err)
	}
	mismatch = true
	if _, err = s.holders(context.Background(), publicRPC, mint, shield.Token2022, 10); err == nil {
		t.Fatal("wrong mint accepted")
	}
}

func TestScreenRPCFailoverAfterDeniedPrimary(t *testing.T) {
	const primary = "https://primary.example/tenant"
	const mainnetSlot = 12345
	candidate := shield.Candidate{}
	candidate.Pair.PairAddress = Pool
	candidate.Pair.BaseToken.Address = sol
	for _, tc := range []struct {
		name, genesis string
		wantAccounts  bool
	}{
		{"verified mainnet", mainnetGenesis, true},
		{"wrong genesis", "another-network", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var denied, genesisChecks, accountReads int
			client := &http.Client{Transport: transport(func(req *http.Request) (*http.Response, error) {
				switch "https://" + req.URL.Host + req.URL.Path {
				case primary:
					denied++
					res := providerResponse(nil)
					res.StatusCode = http.StatusForbidden
					return res, nil
				case publicRPC:
					var call struct{ Method string }
					if err := json.NewDecoder(req.Body).Decode(&call); err != nil {
						t.Fatal(err)
					}
					var result any
					switch call.Method {
					case "getGenesisHash":
						genesisChecks++
						result = tc.genesis
					case "getMultipleAccounts":
						accountReads++
						result = map[string]any{"context": map[string]int{"slot": mainnetSlot}, "value": []any{nil, nil}}
					default:
						t.Fatalf("unexpected RPC method %s", call.Method)
					}
					return providerResponse(map[string]any{"jsonrpc": "2.0", "id": 1, "result": result}), nil
				default:
					res := providerResponse(nil)
					res.StatusCode = http.StatusServiceUnavailable
					return res, nil
				}
			})}
			reader, err := NewSolana(client, primary)
			if err != nil {
				t.Fatal(err)
			}
			s := Screener{Solana: reader, Jupiter: Jupiter{Client: client}}
			e := s.Capture(context.Background(), candidate)
			if denied != 1 || genesisChecks != 1 {
				t.Fatalf("primary=%d fallback genesis=%d", denied, genesisChecks)
			}
			if tc.wantAccounts {
				if accountReads != 1 || e.Chain.Slot != mainnetSlot || e.ChainProvider != "publicnode-mainnet" || e.Issues["chain"] != "" {
					t.Fatalf("chain provider=%q slot=%d issues=%v", e.ChainProvider, e.Chain.Slot, e.Issues)
				}
			} else if accountReads != 0 || e.Chain.Slot != 0 || e.ChainProvider != "" || e.Issues["chain"] != "WRONG_NETWORK" {
				t.Fatalf("wrong-network evidence: %+v", e)
			}
		})
	}
}

func TestCaptureOverlapsSlowDEXAndKeepsQuotesLast(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	flow := make(chan struct{})
	dexDone := make(chan struct{})
	dexClient := &http.Client{Transport: transport(func(req *http.Request) (*http.Response, error) {
		if req.URL.Host != "api.dexscreener.com" {
			return nil, errors.New("unexpected provider on DEX client")
		}
		select {
		case <-flow:
		case <-req.Context().Done():
			return nil, req.Context().Err()
		}
		close(dexDone)
		return providerResponse(map[string]any{"pairs": []any{map[string]string{"pairAddress": Pool}}}), nil
	})}
	var quoted bool
	client := &http.Client{Transport: transport(func(req *http.Request) (*http.Response, error) {
		switch req.URL.Path {
		case "/tokens/v2/search":
			close(flow)
		case "/swap/v2/order":
			select {
			case <-dexDone:
				quoted = true
			default:
				t.Error("quote preceded DEX observation")
			}
		}
		res := providerResponse(nil)
		res.StatusCode = http.StatusServiceUnavailable
		return res, nil
	})}
	reader := Screener{Solana: &Solana{}, Jupiter: Jupiter{Client: client, DEXClient: dexClient}}
	candidate := shield.Candidate{Pair: shield.Pair{PairAddress: Pool, BaseToken: shield.Token{Address: sol}}}
	e := reader.Capture(ctx, candidate)
	if e.Issues["dex"] != "" || e.PairAt.IsZero() || e.Pair.PairAddress != Pool || !quoted {
		t.Fatalf("pair=%s time=%v quoted=%v issues=%v", e.Pair.PairAddress, e.PairAt, quoted, e.Issues)
	}
}
