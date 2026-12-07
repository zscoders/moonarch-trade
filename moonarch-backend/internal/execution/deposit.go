package execution

import (
	"context"
	"encoding/json"
	"strconv"

	sol "github.com/gagliardetto/solana-go"
)

// DepositBalance is a single finalized bank observation on the explicitly
// configured private genesis. The web application needs only public addresses.
type DepositBalance struct {
	Address  string `json:"address"`
	Genesis  string `json:"genesis"`
	Slot     uint64 `json:"slot"`
	Lamports string `json:"lamports"`
	USDC     string `json:"usdcAtoms"`
}

func PrivateDepositBalance(ctx context.Context, ep, genesis, payer string) (DepositBalance, error) {
	var result DepositBalance
	address, err := sol.PublicKeyFromBase58(payer)
	if err != nil || address.IsZero() || !address.IsOnCurve() || !privateGenesis(genesis) {
		return result, ErrPolicy
	}
	p, err := newLocalProvider(ep, ep)
	if err != nil {
		return result, err
	}
	var actual string
	if err = p.rpcCall(ctx, "getGenesisHash", nil, &actual); err != nil {
		return result, err
	}
	if actual != genesis {
		return result, ErrPolicy
	}
	ata, _, err := sol.FindAssociatedTokenAddress(address, sol.MustPublicKeyFromBase58(USDC))
	if err != nil {
		return result, err
	}
	type account struct {
		Owner      string
		Executable bool
		Lamports   *uint64
		Data       json.RawMessage
	}
	var response struct {
		Context struct{ Slot uint64 }
		Value   []*account
	}
	if err = p.rpcCall(ctx, "getMultipleAccounts", []any{[]string{payer, ata.String()}, map[string]string{"commitment": "finalized", "encoding": "jsonParsed"}}, &response); err != nil {
		return result, err
	}
	if response.Context.Slot == 0 || len(response.Value) != 2 {
		return result, ErrPolicy
	}
	result = DepositBalance{Address: payer, Genesis: actual, Slot: response.Context.Slot, Lamports: "0", USDC: "0"}
	if a := response.Value[0]; a != nil {
		if a.Executable || a.Owner != sol.SystemProgramID.String() || a.Lamports == nil {
			return DepositBalance{}, ErrPolicy
		}
		result.Lamports = strconv.FormatUint(*a.Lamports, 10)
	}
	if a := response.Value[1]; a != nil {
		var parsed struct {
			Parsed struct {
				Type string
				Info struct {
					Mint, Owner, State string
					TokenAmount        struct {
						Amount   string
						Decimals *int
					}
				}
			}
		}
		if a.Executable || a.Owner != sol.TokenProgramID.String() || json.Unmarshal(a.Data, &parsed) != nil {
			return DepositBalance{}, ErrPolicy
		}
		v := parsed.Parsed.Info
		if parsed.Parsed.Type != "account" || v.Owner != payer || v.Mint != USDC || v.State != "initialized" || v.TokenAmount.Decimals == nil || *v.TokenAmount.Decimals != 6 {
			return DepositBalance{}, ErrPolicy
		}
		n, err := strconv.ParseUint(v.TokenAmount.Amount, 10, 64)
		if err != nil {
			return DepositBalance{}, ErrPolicy
		}
		result.USDC = strconv.FormatUint(n, 10)
	}
	return result, nil
}
