// Phantom signs in the user's browser. The API can only relay a previously signed message.
package execution

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"math"
	"net/url"
	"strconv"

	sol "github.com/gagliardetto/solana-go"
	budget "github.com/gagliardetto/solana-go/programs/compute-budget"
	"moonarch-backend/internal/shield"
)

type PhantomMarket struct{ provider localProvider }
type SwapTerms struct {
	Wallet, Input, Output, Pool string
	USDCWallet                  string // For delegated trades only. Wallet owns the position token.
	Amount, Floor               int64
}
type PhantomOrder struct {
	Wire            []byte
	Height, Minimum int64
}

const MainnetGenesis = "5eykt4UsFv8P8NJdTREpY1vzqKqZKvdpKuc147dw2N9d"
const phantomFeeLimit = 20_000

func NewPhantomMarket(key, endpoint string) (*PhantomMarket, error) {
	if endpoint == "" {
		endpoint = "https://solana-rpc.publicnode.com"
	}
	u, err := url.Parse(endpoint)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.Fragment != "" {
		return nil, ErrPolicy
	}
	c := newHTTP()
	return &PhantomMarket{localProvider{transport{c, "https://api.jup.ag", key}, transport{c, endpoint, ""}}}, nil
}

func (p *PhantomMarket) mainnet(ctx context.Context) error {
	var genesis string
	if err := p.provider.rpcCall(ctx, "getGenesisHash", nil, &genesis); err != nil {
		return err
	}
	if genesis != MainnetGenesis {
		return ErrPolicy
	}
	return nil
}

type routedBuild struct {
	buildResponse
	RoutePlan []struct {
		SwapInfo struct{ AmmKey, InputMint, OutputMint string }
	}
}

// Accept only sequential, exact-in Whirlpool and PumpSwap hops. The V2 route
// fixes the source, recipient and minimum in the instruction Phantom signs.
func routeSteps(data []byte, hops int) bool {
	if len(data) < 4 || hops < 1 || hops > 3 || int(binary.LittleEndian.Uint32(data)) != hops {
		return false
	}
	data = data[4:]
	for i := 0; i < hops; i++ {
		if len(data) < 5 {
			return false
		}
		kind := data[0]
		data = data[1:]
		switch kind {
		case 17, 193, 194: // Whirlpool direction or PumpSwap V4 close-accumulator flag
			if len(data) < 5 || data[0] > 1 {
				return false
			}
			data = data[1:]
		case 47: // WhirlpoolSwapV2 without transfer-hook accounts
			if len(data) < 6 || data[0] > 1 || data[1] != 0 {
				return false
			}
			data = data[2:]
		case 72, 73, 92, 93, 99, 100: // PumpSwap buy/sell generations
		default:
			return false
		}
		if binary.LittleEndian.Uint16(data) != 10_000 || int(data[2]) != i || int(data[3]) != i+1 {
			return false
		}
		data = data[4:]
	}
	return len(data) == 0
}

func ata(wallet, mint, program sol.PublicKey) (sol.PublicKey, error) {
	a, _, err := sol.FindProgramAddress([][]byte{wallet[:], program[:], mint[:]}, sol.SPLAssociatedTokenAccountProgramID)
	return a, err
}

func phantomRoute(b routedBuild, t SwapTerms) (sol.Instruction, sol.Instruction, int64, error) {
	ix := b.SwapInstruction
	if t.Amount <= 0 || t.Floor <= 0 || t.Input == t.Output || (t.Input != USDC && t.Output != USDC) || b.InputMint != t.Input || b.OutputMint != t.Output || b.InAmount != strconv.FormatInt(t.Amount, 10) || b.SwapMode != "ExactIn" || b.SlippageBps < 0 || b.SlippageBps > 50 || ix == nil || ix.ProgramID != router || len(ix.Accounts) < 11 || len(ix.Accounts) > 100 {
		return nil, nil, 0, ErrPolicy
	}
	traded := t.Output
	if t.Output == USDC {
		traded = t.Input
	}
	path := t.Input
	poolFound := false
	for _, hop := range b.RoutePlan {
		if hop.SwapInfo.InputMint != path {
			return nil, nil, 0, ErrPolicy
		}
		path = hop.SwapInfo.OutputMint
		if hop.SwapInfo.AmmKey == t.Pool && (hop.SwapInfo.InputMint == traded || hop.SwapInfo.OutputMint == traded) {
			poolFound = true
		}
	}
	if !poolFound || path != t.Output {
		return nil, nil, 0, ErrPolicy
	}
	a := ix.Accounts
	data, err := base64.StdEncoding.DecodeString(ix.Data)
	if err != nil || len(data) < 34 {
		return nil, nil, 0, ErrPolicy
	}
	direct := sha256.Sum256([]byte("global:route_v2"))
	shared := sha256.Sum256([]byte("global:shared_accounts_route_v2"))
	auth, source, destination, mints, programs, eventIndex := 0, 1, 2, 3, 5, 8
	args := data[8:]
	switch {
	case bytes.Equal(data[:8], direct[:8]):
		if a[7].Pubkey != router {
			return nil, nil, 0, ErrPolicy
		}
	case bytes.Equal(data[:8], shared[:8]) && len(a) > 12:
		auth, source, destination, mints, programs, eventIndex = 1, 2, 5, 6, 8, 10
		authority, _, e := sol.FindProgramAddress([][]byte{[]byte("authority"), {args[0]}}, router)
		if e != nil || a[0].Pubkey != authority {
			return nil, nil, 0, ErrPolicy
		}
		args = args[1:]
	default:
		return nil, nil, 0, ErrPolicy
	}
	payer, err := sol.PublicKeyFromBase58(t.Wallet)
	if err != nil || !payer.IsOnCurve() || a[auth].Pubkey != payer || !a[auth].IsSigner || a[auth].IsWritable || a[mints].Pubkey.String() != t.Input || a[mints+1].Pubkey.String() != t.Output || a[eventIndex+1].Pubkey != router {
		return nil, nil, 0, ErrPolicy
	}
	event, _, err := sol.FindProgramAddress([][]byte{[]byte("__event_authority")}, router)
	if err != nil || a[eventIndex].Pubkey != event {
		return nil, nil, 0, ErrPolicy
	}
	for _, i := range []int{programs, programs + 1} {
		if a[i].Pubkey != sol.TokenProgramID && a[i].Pubkey != sol.Token2022ProgramID {
			return nil, nil, 0, ErrPolicy
		}
	}
	src, err := ata(payer, a[mints].Pubkey, a[programs].Pubkey)
	if err != nil {
		return nil, nil, 0, err
	}
	dest, err := ata(payer, a[mints+1].Pubkey, a[programs+1].Pubkey)
	if err != nil {
		return nil, nil, 0, err
	}
	if a[source].Pubkey != src || a[destination].Pubkey != dest || !a[source].IsWritable || !a[destination].IsWritable {
		return nil, nil, 0, ErrPolicy
	}
	quoted, e1 := strconv.ParseInt(b.OutAmount, 10, 64)
	advertised, e2 := strconv.ParseInt(b.OtherAmountThreshold, 10, 64)
	if err != nil || e1 != nil || e2 != nil || quoted <= 0 || advertised <= 0 || len(args) < 26 || binary.LittleEndian.Uint64(args) != uint64(t.Amount) || binary.LittleEndian.Uint64(args[8:]) != uint64(quoted) || int(binary.LittleEndian.Uint16(args[16:])) != b.SlippageBps || binary.LittleEndian.Uint32(args[18:]) != 0 || !routeSteps(args[22:], len(b.RoutePlan)) {
		return nil, nil, 0, ErrPolicy
	}
	floor := int64(minimumOutput(uint64(quoted), uint16(b.SlippageBps)))
	if floor < t.Floor || advertised < floor || advertised-floor > 1 {
		return nil, nil, 0, ErrPolicy
	}
	var metas sol.AccountMetaSlice
	hasPool := false
	for i, m := range a {
		if (i != auth && m.IsSigner && m.Pubkey != payer) || (m.Pubkey == payer && m.IsWritable) {
			return nil, nil, 0, ErrPolicy
		}
		if m.Pubkey.String() == t.Pool && m.IsWritable {
			hasPool = true
		}
		metas = append(metas, sol.NewAccountMeta(m.Pubkey, m.IsWritable, m.IsSigner))
	}
	if !hasPool {
		return nil, nil, 0, ErrPolicy
	}
	// Create only the user's destination ATA. All Jupiter-supplied setup, tip
	// and cleanup instructions are discarded.
	setup := sol.NewInstruction(sol.SPLAssociatedTokenAccountProgramID, sol.AccountMetaSlice{
		sol.Meta(payer).WRITE().SIGNER(), sol.Meta(dest).WRITE(), sol.Meta(payer), sol.Meta(a[mints+1].Pubkey), sol.Meta(sol.SystemProgramID), sol.Meta(a[programs+1].Pubkey),
	}, []byte{1})
	return sol.NewInstruction(router, metas, data), setup, floor, nil
}

func (p *PhantomMarket) Prepare(ctx context.Context, t SwapTerms) (PhantomOrder, error) {
	return p.prepare(ctx, t, 50)
}

func (p *PhantomMarket) prepare(ctx context.Context, t SwapTerms, slippage int) (PhantomOrder, error) {
	var out PhantomOrder
	if slippage < 1 || slippage > 50 {
		return out, ErrPolicy
	}
	if err := p.mainnet(ctx); err != nil {
		return out, err
	}
	args := url.Values{"inputMint": {t.Input}, "outputMint": {t.Output}, "amount": {strconv.FormatInt(t.Amount, 10)}, "taker": {t.Wallet}, "slippageBps": {strconv.Itoa(slippage)}, "dexes": {"Whirlpool,Pump.fun Amm"}, "maxAccounts": {"48"}}
	var b routedBuild
	if err := p.provider.jupiter.call(ctx, "GET", "/swap/v2/build?"+args.Encode(), nil, &b); err != nil {
		return out, err
	}
	if b.SlippageBps > slippage {
		return out, ErrPolicy
	}
	swap, setup, floor, err := phantomRoute(b, t)
	if err != nil {
		return out, err
	}
	if err = p.checkRouteAccounts(ctx, swap, t); err != nil {
		return out, err
	}
	// Read lookup table contents from finalized RPC independently of the builder.
	var tables sol.Message
	if len(b.AddressesByLookupTableAddress) > 5 {
		return out, ErrPolicy
	}
	for key := range b.AddressesByLookupTableAddress {
		tables.AddressTableLookups = append(tables.AddressTableLookups, sol.MessageAddressTableLookup{AccountKey: key})
	}
	if err = p.provider.resolve(ctx, &tables); err != nil {
		return out, err
	}
	var recent struct {
		Value struct {
			Blockhash            sol.Hash
			LastValidBlockHeight int64
		}
	}
	if err = p.provider.rpcCall(ctx, "getLatestBlockhash", []any{map[string]string{"commitment": "confirmed"}}, &recent); err != nil {
		return out, err
	}
	if recent.Value.Blockhash.IsZero() || recent.Value.LastValidBlockHeight <= 0 {
		return out, ErrPolicy
	}
	ins := []sol.Instruction{budget.NewSetComputeUnitLimitInstruction(700_000).Build(), budget.NewSetComputeUnitPriceInstruction(10_000).Build(), setup, swap}
	tx, err := sol.NewTransaction(ins, recent.Value.Blockhash, sol.TransactionPayer(setup.Accounts()[0].PublicKey), sol.TransactionAddressTables(tables.GetAddressTables()))
	if err != nil {
		return out, err
	}
	wire, err := tx.MarshalBinary()
	if err != nil {
		return out, err
	}
	encoded := base64.StdEncoding.EncodeToString(wire)
	if _, _, err = decode(encoded); err != nil {
		return out, err
	}
	if err = p.provider.checkFeeAndBlockhash(ctx, phantomFeeLimit, uint64(recent.Value.LastValidBlockHeight), tx); err != nil {
		return out, err
	}
	sourceIndex := 1
	if swap.Accounts()[0].PublicKey != setup.Accounts()[0].PublicKey {
		sourceIndex = 2
	}
	err = p.simulateWallet(ctx, encoded, t, floor, swap.Accounts()[sourceIndex].PublicKey.String(), setup.Accounts()[1].PublicKey.String())
	return PhantomOrder{wire, recent.Value.LastValidBlockHeight, floor}, err
}

// Reject unrelated accounts controlled by the signer and unrecognized executable
// programs, including programs supplied in the router's remaining accounts.
func (p *PhantomMarket) checkRouteAccounts(ctx context.Context, ix sol.Instruction, t SwapTerms) error {
	a := ix.Accounts()
	keys := make([]string, len(a))
	for i, m := range a {
		keys[i] = m.PublicKey.String()
	}
	var bank struct {
		Value []*struct {
			Owner      string
			Executable bool
			Data       []string
		}
	}
	if err := p.provider.rpcCall(ctx, "getMultipleAccounts", []any{keys, map[string]any{"commitment": "confirmed", "encoding": "base64", "dataSlice": map[string]int{"offset": 0, "length": 165}}}, &bank); err != nil {
		return err
	}
	if len(bank.Value) != len(keys) {
		return ErrPolicy
	}
	payer, _ := sol.PublicKeyFromBase58(t.Wallet)
	sourceMint, _ := sol.PublicKeyFromBase58(t.Input)
	destMint, _ := sol.PublicKeyFromBase58(t.Output)
	owned := map[sol.PublicKey]bool{}
	for _, program := range []sol.PublicKey{sol.TokenProgramID, sol.Token2022ProgramID} {
		src, _ := ata(payer, sourceMint, program)
		dst, _ := ata(payer, destMint, program)
		owned[src], owned[dst] = true, true
	}
	for i, v := range bank.Value {
		if v == nil {
			continue
		}
		if v.Executable {
			switch keys[i] {
			case router.String(), shield.WhirlpoolProgram, shield.PumpSwap, shield.SPL, shield.Token2022, sol.SystemProgramID.String(), sol.SPLAssociatedTokenAccountProgramID.String(), sol.MemoProgramID.String(), "pfeeUxB6jkeY1Hxd7CsFCAjcbHA9rWtchMGdZ6VojVZ":
			default:
				return ErrPolicy
			}
		}
		if !a[i].IsWritable || (v.Owner != shield.SPL && v.Owner != shield.Token2022) || owned[a[i].PublicKey] {
			continue
		}
		if len(v.Data) != 2 || v.Data[1] != "base64" {
			return ErrPolicy
		}
		data, err := base64.StdEncoding.DecodeString(v.Data[0])
		if err != nil {
			return ErrPolicy
		}
		if len(data) >= 165 && (bytes.Equal(data[32:64], payer[:]) || bytes.Equal(data[76:108], payer[:]) || bytes.Equal(data[133:165], payer[:])) {
			return ErrPolicy
		}
	}
	return nil
}

func VerifyPhantomSignature(wallet string, unsigned, signed []byte) (string, error) {
	if len(unsigned) < 70 || len(unsigned) > 1232 || len(signed) != len(unsigned) || signed[0] != 1 || unsigned[0] != 1 || !bytes.Equal(unsigned[65:], signed[65:]) {
		return "", ErrPolicy
	}
	k, err := sol.PublicKeyFromBase58(wallet)
	if err != nil || !ed25519.Verify(k[:], signed[65:], signed[1:65]) {
		return "", ErrPolicy
	}
	return sol.SignatureFromBytes(signed[1:65]).String(), nil
}

type PhantomReceipt struct {
	State         string
	Received, Fee int64
}

func (p *PhantomMarket) Settle(ctx context.Context, t SwapTerms, wire []byte, sig string, lastHeight int64) (PhantomReceipt, error) {
	return p.settleSigned(ctx, t, wire, sig, lastHeight, true)
}

func (p *PhantomMarket) settleSigned(ctx context.Context, t SwapTerms, wire []byte, sig string, lastHeight int64, broadcast bool) (PhantomReceipt, error) {
	var pending PhantomReceipt
	if err := p.mainnet(ctx); err != nil {
		return pending, err
	}
	var record chainRecord
	err := p.provider.rpcCall(ctx, "getTransaction", []any{sig, map[string]any{"encoding": "base64", "commitment": "finalized", "maxSupportedTransactionVersion": 0}}, &record)
	if err == nil {
		return phantomReceipt(t, wire, record), nil
	}
	if !errors.Is(err, ErrPending) {
		return pending, err
	}
	var height int64
	if err = p.provider.rpcCall(ctx, "getBlockHeight", []any{map[string]string{"commitment": "finalized"}}, &height); err != nil {
		return pending, err
	}
	if height > lastHeight {
		var s struct {
			Value []*struct{ ConfirmationStatus string }
		}
		if err = p.provider.rpcCall(ctx, "getSignatureStatuses", []any{[]string{sig}, map[string]bool{"searchTransactionHistory": true}}, &s); err != nil {
			return pending, err
		}
		if len(s.Value) == 1 && s.Value[0] == nil {
			return PhantomReceipt{State: "UNCONFIRMED"}, nil
		}
		return pending, nil
	}
	if !broadcast {
		return pending, nil
	}
	var got string
	err = p.provider.rpcCall(ctx, "sendTransaction", []any{base64.StdEncoding.EncodeToString(wire), map[string]any{"encoding": "base64", "skipPreflight": false, "preflightCommitment": "confirmed", "maxRetries": 2}}, &got)
	if err == nil && got != sig {
		return pending, ErrPolicy
	}
	return pending, err
}

func phantomReceipt(t SwapTerms, wire []byte, r chainRecord) PhantomReceipt {
	bad := PhantomReceipt{State: "MISMATCH"}
	if r.Slot <= 0 || len(r.Transaction) != 2 || r.Transaction[1] != "base64" || r.Meta == nil || r.Meta.Err == 0 || r.Meta.Fee == nil || *r.Meta.Fee < 0 || *r.Meta.Fee > phantomFeeLimit {
		return bad
	}
	raw, err := base64.StdEncoding.DecodeString(r.Transaction[0])
	if err != nil || !bytes.Equal(raw, wire) {
		return bad
	}
	if r.Meta.Err != explicitNull {
		return PhantomReceipt{State: "FAILED", Fee: *r.Meta.Fee}
	}
	balances := func(rows []tokenBalance) (int64, int64, bool) {
		var in, out int64
		for _, v := range rows {
			owner := t.Wallet
			if v.Mint == USDC && t.USDCWallet != "" {
				owner = t.USDCWallet
			}
			if v.Owner != owner {
				continue
			}
			n, err := strconv.ParseInt(v.UiTokenAmount.Amount, 10, 64)
			if err != nil || n < 0 {
				return 0, 0, false
			}
			switch v.Mint {
			case t.Input:
				if n > math.MaxInt64-in {
					return 0, 0, false
				}
				in += n
			case t.Output:
				if n > math.MaxInt64-out {
					return 0, 0, false
				}
				out += n
			}
		}
		return in, out, true
	}
	i0, o0, ok0 := balances(r.Meta.PreTokenBalances)
	i1, o1, ok1 := balances(r.Meta.PostTokenBalances)
	if !ok0 || !ok1 || i0-i1 != t.Amount || o1-o0 < t.Floor {
		return bad
	}
	return PhantomReceipt{State: "FILLED", Received: o1 - o0, Fee: *r.Meta.Fee}
}

type walletBankAccount struct {
	Owner    string
	Lamports uint64
	Data     []string
}

func walletTokenBalance(a *walletBankAccount, wallet, mint string) (uint64, []byte, bool) {
	if a == nil || (a.Owner != shield.SPL && a.Owner != shield.Token2022) || len(a.Data) != 2 || a.Data[1] != "base64" {
		return 0, nil, false
	}
	data, err := base64.StdEncoding.DecodeString(a.Data[0])
	if err != nil || len(data) < 165 || sol.PublicKeyFromBytes(data[:32]).String() != mint || sol.PublicKeyFromBytes(data[32:64]).String() != wallet || data[108] != 1 {
		return 0, nil, false
	}
	return binary.LittleEndian.Uint64(data[64:72]), data[72:165], true
}

func verifyWalletChanges(t SwapTerms, floor int64, before, after []*walletBankAccount) error {
	if len(before) != 3 || len(after) != 3 || before[0] == nil || after[0] == nil || before[0].Owner != sol.SystemProgramID.String() || after[0].Owner != before[0].Owner {
		return ErrPolicy
	}
	i0, auth0, ok0 := walletTokenBalance(before[1], t.Wallet, t.Input)
	i1, auth1, ok1 := walletTokenBalance(after[1], t.Wallet, t.Input)
	got, auth2, ok2 := walletTokenBalance(after[2], t.Wallet, t.Output)
	if !ok0 || !ok1 || !ok2 || before[1].Owner != after[1].Owner || !bytes.Equal(auth0, auth1) || i1 > i0 || i0-i1 != uint64(t.Amount) {
		return ErrPolicy
	}
	var prior uint64
	maxDebit := uint64(phantomFeeLimit)
	if before[2] != nil {
		var ok bool
		var old []byte
		prior, old, ok = walletTokenBalance(before[2], t.Wallet, t.Output)
		if !ok || before[2].Owner != after[2].Owner || !bytes.Equal(old, auth2) {
			return ErrPolicy
		}
	} else {
		// A freshly created ATA belongs exclusively to the connected address.
		if binary.LittleEndian.Uint32(auth2[:4]) != 0 || binary.LittleEndian.Uint32(auth2[57:61]) != 0 || after[2].Lamports > 3_000_000 {
			return ErrPolicy
		}
		maxDebit += after[2].Lamports
	}
	if got < prior || got-prior < uint64(floor) || (before[0].Lamports > after[0].Lamports && before[0].Lamports-after[0].Lamports > maxDebit) {
		return ErrPolicy
	}
	return nil
}

func (p *PhantomMarket) simulateWallet(ctx context.Context, wire string, t SwapTerms, floor int64, source, destination string) error {
	keys := []string{t.Wallet, source, destination}
	var before struct {
		Context struct{ Slot uint64 }
		Value   []*walletBankAccount
	}
	if err := p.provider.rpcCall(ctx, "getMultipleAccounts", []any{keys, map[string]string{"commitment": "confirmed", "encoding": "base64"}}, &before); err != nil {
		return err
	}
	if before.Context.Slot == 0 {
		return ErrPolicy
	}
	var sim struct {
		Value *struct {
			Err      jsonNull
			Accounts []*walletBankAccount
		}
	}
	config := map[string]any{"encoding": "base64", "commitment": "confirmed", "sigVerify": false, "replaceRecentBlockhash": false, "minContextSlot": before.Context.Slot, "accounts": map[string]any{"encoding": "base64", "addresses": keys}}
	if err := p.provider.rpcCall(ctx, "simulateTransaction", []any{wire, config}, &sim); err != nil {
		return err
	}
	if sim.Value == nil || sim.Value.Err != explicitNull {
		return ErrPolicy
	}
	return verifyWalletChanges(t, floor, before.Value, sim.Value.Accounts)
}
