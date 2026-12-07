package execution

import (
	"context"
	"encoding/base64"
	"net/url"
	"strconv"

	sol "github.com/gagliardetto/solana-go"
)

type buildInstruction struct {
	ProgramID sol.PublicKey
	Accounts  []struct {
		Pubkey               sol.PublicKey
		IsWritable, IsSigner bool
	}
	Data string
}
type buildResponse struct {
	InputMint, OutputMint, InAmount, OutAmount, OtherAmountThreshold, SwapMode string
	SlippageBps                                                                int
	TransactionVersion                                                         *int
	ComputeBudgetInstructions, SetupInstructions, OtherInstructions            []buildInstruction
	SwapInstruction, CleanupInstruction, TipInstruction                        *buildInstruction
	AddressesByLookupTableAddress                                              map[sol.PublicKey]sol.PublicKeySlice
	BlockhashWithMetadata                                                      struct {
		Blockhash            []byte
		LastValidBlockHeight uint64
	}
}

// An unfunded watch account may still inspect a swap assembled from /build.
// All provider tables here are advisory. The local signer resolves its own tables from RPC.
func buildPreview(ctx context.Context, t transport, address string, order Order, reason string) Preview {
	denied := Preview{Status: "BLOCKED", Reason: reason, Request: order.RequestID}
	query := url.Values{"inputMint": {USDC}, "outputMint": {WSOL}, "amount": {"1000000"}, "taker": {address}, "slippageBps": {"50"}, "maxAccounts": {"32"}}
	var b buildResponse
	if err := t.call(ctx, "GET", "/swap/v2/build?"+query.Encode(), nil, &b); err != nil {
		return denied
	}
	min, e1 := strconv.ParseInt(b.OtherAmountThreshold, 10, 64)
	out, e2 := strconv.ParseInt(b.OutAmount, 10, 64)
	payer, e3 := sol.PublicKeyFromBase58(address)
	if e1 != nil || e2 != nil || e3 != nil || min <= 0 || min > out || b.InputMint != USDC || b.OutputMint != WSOL || b.InAmount != "1000000" || b.SwapMode != "ExactIn" || b.SlippageBps != 50 || b.TransactionVersion == nil || *b.TransactionVersion != 0 || len(b.BlockhashWithMetadata.Blockhash) != 32 || b.BlockhashWithMetadata.LastValidBlockHeight == 0 || b.SwapInstruction == nil {
		return denied
	}
	seq := append(b.ComputeBudgetInstructions, b.SetupInstructions...)
	seq = append(seq, b.OtherInstructions...)
	seq = append(seq, *b.SwapInstruction)
	if b.CleanupInstruction != nil {
		seq = append(seq, *b.CleanupInstruction)
	}
	if b.TipInstruction != nil {
		seq = append(seq, *b.TipInstruction)
	}
	if len(seq) > 32 {
		return denied
	}
	var ins []sol.Instruction
	for _, ix := range seq {
		data, err := base64.StdEncoding.DecodeString(ix.Data)
		if err != nil || len(data) > 1232 || len(ix.Accounts) > 256 {
			return denied
		}
		var metas sol.AccountMetaSlice
		for _, a := range ix.Accounts {
			if a.IsSigner && a.Pubkey != payer {
				return denied
			}
			metas = append(metas, sol.NewAccountMeta(a.Pubkey, a.IsWritable, a.IsSigner))
		}
		ins = append(ins, sol.NewInstruction(ix.ProgramID, metas, data))
	}
	for _, table := range b.AddressesByLookupTableAddress {
		if len(table) > 256 {
			return denied
		}
	}
	tx, err := sol.NewTransaction(ins, sol.HashFromBytes(b.BlockhashWithMetadata.Blockhash), sol.TransactionPayer(payer), sol.TransactionAddressTables(b.AddressesByLookupTableAddress))
	if err != nil {
		return denied
	}
	wire, err := tx.MarshalBinary()
	if err != nil {
		return denied
	}
	tx, raw, err := decode(base64.StdEncoding.EncodeToString(wire))
	if err != nil || tx.Message.AccountKeys[0] != payer {
		return denied
	}
	version := "legacy"
	if tx.Message.IsVersioned() {
		version = "v0"
	}
	return Preview{Status: "UNSIGNED_BUILD", Reason: reason, Request: order.RequestID, Hash: hashBytes(raw[65:]), Minimum: b.OtherAmountThreshold, Format: version}
}
