package execution

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"net/url"
	"os"
	"strconv"
	"sync/atomic"
	"time"

	sol "github.com/gagliardetto/solana-go"
	budget "github.com/gagliardetto/solana-go/programs/compute-budget"
)

const VaultSize = 192
const legacyVaultSize = 584

// Release hash of programs/vault built with Agave 2.3.13 and platform-tools v1.52.
const vaultCodeSHA256 = "d3f844f221ba609ba7c8183faa49a9b491068f6127fbd53568139970bc430cf1"
const vaultCodeBytes = 19024
const legacyCodeHash = "924f7141e2bb3fbd07b301c994987989d65bdf7256fcfaf787793814959ad237"

type VaultMarket struct {
	*PhantomMarket
	Program, Keeper sol.PublicKey
	key             sol.PrivateKey
	verified        atomic.Bool
	legacy          atomic.Bool
}

// Only the VPS fee payer is loaded. Owner keys remain in Phantom.
func VaultFromEnv(withSigner bool) (*VaultMarket, error) {
	program := os.Getenv("MOONARCH_VAULT_PROGRAM")
	if program == "" {
		return nil, nil
	}
	id, err := sol.PublicKeyFromBase58(program)
	if err != nil || id.IsZero() {
		return nil, ErrPolicy
	}
	venue, err := NewPhantomMarket(os.Getenv("JUPITER_API_KEY"), os.Getenv("MOONARCH_SOLANA_RPC_URL"))
	if err != nil {
		return nil, err
	}
	v := &VaultMarket{PhantomMarket: venue, Program: id}
	if k := os.Getenv("MOONARCH_VAULT_KEEPER"); k != "" {
		v.Keeper, err = sol.PublicKeyFromBase58(k)
		if err != nil || !v.Keeper.IsOnCurve() || v.Keeper.IsZero() {
			if withSigner {
				return nil, ErrPolicy
			}
			// Recovery requires the program and the owner, independently of the keeper.
			v.Keeper = sol.PublicKey{}
		}
	}
	if withSigner {
		key, err := sol.PrivateKeyFromSolanaKeygenFile(os.Getenv("MOONARCH_VAULT_KEEPER_FILE"))
		if err != nil || len(key) != ed25519.PrivateKeySize || !bytes.Equal(ed25519.NewKeyFromSeed(key[:32]), key) || key.PublicKey() != v.Keeper {
			return nil, errors.New("vault keeper file does not match configured public key")
		}
		v.key = key
	}
	return v, nil
}

func VaultAddress(program, owner sol.PublicKey) (sol.PublicKey, uint8, error) {
	return sol.FindProgramAddress([][]byte{[]byte("moonarch-vault"), owner[:]}, program)
}

type VaultState struct {
	Owner                            string `json:"owner"`
	Legacy                           bool   `json:"legacy"`
	Remaining                        int64  `json:"remainingAtoms,string"`
	Balance                          uint64 `json:"usdcAtoms,string"`
	Allowance                        uint64 `json:"allowanceAtoms,string"`
	Delegate                         string `json:"delegate,omitempty"`
	Frozen                           bool   `json:"frozen"`
	USDCUnavailable                  bool   `json:"usdcUnavailable"`
	Address                          string `json:"address"`
	Exists                           bool   `json:"exists"`
	Enabled                          bool   `json:"enabled"`
	Keeper                           string `json:"keeper,omitempty"`
	Strategy                         uint8  `json:"strategy"`
	Sequence                         int64  `json:"sequence,string"`
	Screen, Quantity, Opened, Budget int64  `json:"-"`
	Mint                             string `json:"mint,omitempty"`
	Pool                             string `json:"-"`
}

func (v *VaultMarket) State(ctx context.Context, owner sol.PublicKey) (VaultState, error) {
	addr, bump, err := VaultAddress(v.Program, owner)
	s := VaultState{Address: addr.String(), Owner: owner.String(), Legacy: v.legacy.Load()}
	if err != nil {
		return s, err
	}
	usdcOwner := owner
	if s.Legacy {
		usdcOwner = addr
	}
	usd, err := ata(usdcOwner, sol.MustPublicKeyFromBase58(USDC), sol.TokenProgramID)
	if err != nil {
		return s, err
	}
	var bank struct{ Value []*walletBankAccount }
	err = v.provider.rpcCall(ctx, "getMultipleAccounts", []any{[]sol.PublicKey{addr, usd}, map[string]string{"commitment": "finalized", "encoding": "base64"}}, &bank)
	if err != nil {
		return s, err
	}
	if len(bank.Value) != 2 {
		return s, ErrPolicy
	}
	if err := s.readUSDC(bank.Value[1], usdcOwner); err != nil {
		return s, err
	}
	a := bank.Value[0]
	if a == nil {
		return s, nil
	}
	// A system transfer to the PDA before enrollment does not initialize it.
	if a.Owner == sol.SystemProgramID.String() && len(a.Data) == 2 && a.Data[0] == "" {
		return s, nil
	}
	if a.Owner != v.Program.String() || len(a.Data) != 2 || a.Data[1] != "base64" {
		return s, ErrPolicy
	}
	d, err := base64.StdEncoding.DecodeString(a.Data[0])
	size, magic := VaultSize, "MVLT0002"
	if s.Legacy {
		size, magic = legacyVaultSize, "MVLT0001"
	}
	if err != nil || len(d) != size || string(d[:8]) != magic || !bytes.Equal(d[8:40], owner[:]) || d[178] != bump || d[176] > 1 || d[177] > 2 {
		return s, ErrPolicy
	}
	s.Exists = true
	s.Enabled = d[176] == 1
	s.Strategy = d[177]
	s.Keeper = sol.PublicKeyFromBytes(d[40:72]).String()
	n := func(i int) int64 { return int64(binary.LittleEndian.Uint64(d[i:])) }
	s.Sequence, s.Screen, s.Quantity, s.Opened, s.Budget = n(136), n(144), n(152), n(160), n(168)
	if s.Sequence <= 0 || s.Screen < 0 || s.Quantity < 0 || s.Budget < 20_000_000 || s.Budget > 50_000_000 {
		return s, ErrPolicy
	}
	if !s.Legacy {
		s.Remaining = n(184)
		if s.Remaining < 0 || s.Remaining > s.Budget {
			return s, ErrPolicy
		}
	}
	if s.Quantity > 0 {
		s.Mint = sol.PublicKeyFromBytes(d[72:104]).String()
		s.Pool = sol.PublicKeyFromBytes(d[104:136]).String()
	}
	return s, nil
}

// A closed or reassigned USDC account must not hide the owner's open position
// or prevent an in-kind withdrawal. Malformed RPC responses are still errors.
func (s *VaultState) readUSDC(a *walletBankAccount, expected sol.PublicKey) error {
	if a == nil {
		return nil
	}
	if len(a.Data) != 2 || a.Data[1] != "base64" {
		return ErrPolicy
	}
	if a.Owner == sol.SystemProgramID.String() && a.Data[0] == "" {
		return nil
	}
	d, err := base64.StdEncoding.DecodeString(a.Data[0])
	if err != nil {
		return ErrPolicy
	}
	if a.Owner != sol.TokenProgramID.String() || len(d) != 165 || !bytes.Equal(d[32:64], expected[:]) || sol.PublicKeyFromBytes(d[:32]).String() != USDC || (d[108] != 1 && d[108] != 2) {
		s.USDCUnavailable = true
		return nil
	}
	s.Frozen = d[108] == 2
	s.Balance = binary.LittleEndian.Uint64(d[64:])
	switch binary.LittleEndian.Uint32(d[72:]) {
	case 0:
	case 1:
		s.Delegate = sol.PublicKeyFromBytes(d[76:108]).String()
		if s.Delegate == s.Address {
			s.Allowance = binary.LittleEndian.Uint64(d[121:])
		}
	default:
		return ErrPolicy
	}
	return nil
}

func (s VaultState) EntryBlock() string {
	switch {
	case s.USDCUnavailable:
		return "USDC_UNAVAILABLE"
	case s.Remaining < 1_000_000:
		return "LIMIT_REACHED"
	case s.Delegate != s.Address || s.Allowance < 1_000_000:
		return "APPROVAL_REQUIRED"
	case s.Frozen:
		return "USDC_FROZEN"
	case s.Balance < 1_000_000:
		return "INSUFFICIENT_USDC"
	default:
		return ""
	}
}

func (v *VaultMarket) Blockhash(ctx context.Context) (sol.Hash, int64, error) {
	var b struct {
		Value struct {
			Blockhash            sol.Hash
			LastValidBlockHeight int64
		}
	}
	err := v.provider.rpcCall(ctx, "getLatestBlockhash", []any{map[string]string{"commitment": "confirmed"}}, &b)
	if err == nil && (b.Value.Blockhash.IsZero() || b.Value.LastValidBlockHeight <= 0) {
		err = ErrPolicy
	}
	return b.Value.Blockhash, b.Value.LastValidBlockHeight, err
}

type VaultControls struct {
	VaultState
	Program   string `json:"program"`
	Executor  string `json:"executor"`
	Start     bool   `json:"canStart"`
	Blockhash string `json:"blockhash"`
	Rent      int64  `json:"rent"`
}

func (v *VaultMarket) Controls(ctx context.Context, owner sol.PublicKey, enable bool) (VaultControls, error) {
	var c VaultControls
	if err := v.VerifyNetwork(ctx); err != nil {
		return c, err
	}
	s, err := v.State(ctx, owner)
	if err != nil {
		return c, err
	}
	c.VaultState = s
	c.Program = v.Program.String()
	c.Executor = v.Keeper.String()
	hash, _, err := v.Blockhash(ctx)
	if err != nil {
		return c, err
	}
	c.Blockhash = hash.String()
	err = v.provider.rpcCall(ctx, "getMinimumBalanceForRentExemption", []any{VaultSize}, &c.Rent)
	if err != nil {
		return c, err
	}
	c.Start = enable && !s.Legacy && !v.Keeper.IsZero() && owner != v.Keeper
	return c, nil
}

func (v *VaultMarket) Immutable(ctx context.Context) error {
	var program struct {
		Value *struct {
			Owner      string
			Executable bool
			Data       []string
		}
	}
	get := func(key sol.PublicKey, n int, dst any) error {
		return v.provider.rpcCall(ctx, "getAccountInfo", []any{key, map[string]any{"encoding": "base64", "commitment": "finalized", "dataSlice": map[string]int{"offset": 0, "length": n}}}, dst)
	}
	if err := get(v.Program, 36, &program); err != nil {
		return err
	}
	const loader = "BPFLoaderUpgradeab1e11111111111111111111111"
	if program.Value == nil || !program.Value.Executable || program.Value.Owner != loader || len(program.Value.Data) != 2 {
		return ErrPolicy
	}
	data, err := base64.StdEncoding.DecodeString(program.Value.Data[0])
	if err != nil || len(data) != 36 || binary.LittleEndian.Uint32(data) != 2 {
		return ErrPolicy
	}
	key, _, err := sol.FindProgramAddress([][]byte{v.Program[:]}, sol.MustPublicKeyFromBase58(loader))
	if err != nil || !bytes.Equal(key[:], data[4:]) {
		return ErrPolicy
	}
	var meta struct{ Value *walletBankAccount }
	if err = v.provider.rpcCall(ctx, "getAccountInfo", []any{key, map[string]string{"encoding": "base64", "commitment": "finalized"}}, &meta); err != nil {
		return err
	}
	if meta.Value == nil || meta.Value.Owner != loader || len(meta.Value.Data) != 2 {
		return ErrPolicy
	}
	header, err := base64.StdEncoding.DecodeString(meta.Value.Data[0])
	if err != nil || len(header) < 45 || binary.LittleEndian.Uint32(header) != 3 || header[12] != 0 {
		return ErrPolicy
	}
	code := header[45:]
	matches := func(n int, want string) bool {
		if len(code) < n || len(bytes.Trim(code[n:], "\x00")) != 0 {
			return false
		}
		digest := sha256.Sum256(code[:n])
		return hex.EncodeToString(digest[:]) == want
	}
	if matches(vaultCodeBytes, vaultCodeSHA256) {
		return nil
	}
	if matches(17504, legacyCodeHash) {
		v.legacy.Store(true)
		return nil
	}
	return ErrPolicy
}

func createATA(payer, owner, mint sol.PublicKey) (sol.Instruction, error) {
	account, err := ata(owner, mint, sol.TokenProgramID)
	if err != nil {
		return nil, err
	}
	return sol.NewInstruction(sol.SPLAssociatedTokenAccountProgramID, sol.AccountMetaSlice{sol.Meta(payer).WRITE().SIGNER(), sol.Meta(account).WRITE(), sol.Meta(owner), sol.Meta(mint), sol.Meta(sol.SystemProgramID), sol.Meta(sol.TokenProgramID)}, []byte{1}), nil
}

type VaultSigned struct {
	Wire            []byte
	Height, Minimum int64
	Signature       string
}

func (v *VaultMarket) Build(ctx context.Context, state VaultState, t SwapTerms, screen int64, deadline time.Time) (VaultSigned, error) {
	var order VaultSigned
	if !state.Enabled || state.Keeper != v.Keeper.String() || len(v.key) != 64 || !deadline.After(time.Now()) {
		return order, ErrPolicy
	}
	owner, err := sol.PublicKeyFromBase58(state.Owner)
	if err != nil || owner.IsZero() || owner == v.Keeper || state.Legacy {
		return order, ErrPolicy
	}
	vault, _, err := VaultAddress(v.Program, owner)
	if err != nil || vault.String() != state.Address {
		return order, ErrPolicy
	}
	buy := t.Input == USDC
	if buy && (state.Quantity != 0 || screen <= state.Screen || t.Amount != 1_000_000 || state.EntryBlock() != "") {
		return order, ErrPolicy
	}
	if !buy && (t.Output != USDC || t.Input != state.Mint || screen != state.Screen || t.Amount <= 0 || t.Amount != state.Quantity) {
		return order, ErrPolicy
	}
	t.Wallet = v.Keeper.String()
	args := url.Values{"inputMint": {t.Input}, "outputMint": {t.Output}, "amount": {strconv.FormatInt(t.Amount, 10)}, "taker": {t.Wallet}, "slippageBps": {"50"}, "dexes": {"Whirlpool,Pump.fun Amm"}, "maxAccounts": {"40"}}
	var b routedBuild
	if err := v.provider.jupiter.call(ctx, "GET", "/swap/v2/build?"+args.Encode(), nil, &b); err != nil {
		return order, err
	}
	// A security exit may use a different supported pool when liquidity moved.
	// Entries always require the exact pool that passed Shield.
	if t.Input != USDC && len(b.RoutePlan) > 0 && b.RoutePlan[0].SwapInfo.InputMint == t.Input {
		t.Pool = b.RoutePlan[0].SwapInfo.AmmKey
	}
	route, _, floor, err := phantomRoute(b, t)
	if err != nil {
		return order, err
	}
	if err = v.checkRouteAccounts(ctx, route, t); err != nil {
		return order, err
	}
	in, out := sol.MustPublicKeyFromBase58(t.Input), sol.MustPublicKeyFromBase58(t.Output)
	source, destination := vault, owner
	if buy {
		source, destination = owner, vault
	}
	accounts := sol.AccountMetaSlice{sol.Meta(v.Keeper).SIGNER(), sol.Meta(vault).WRITE(), sol.Meta(in), sol.Meta(out)}
	ins := []sol.Instruction{budget.NewSetComputeUnitLimitInstruction(1000000).Build(), budget.NewSetComputeUnitPriceInstruction(8000).Build()}
	for i, account := range []struct{ owner, mint sol.PublicKey }{{source, in}, {destination, out}, {v.Keeper, in}, {v.Keeper, out}} {
		setup, e := createATA(v.Keeper, account.owner, account.mint)
		if e != nil {
			return order, e
		}
		accounts = append(accounts, setup.Accounts()[1])
		if i != 0 {
			ins = append(ins, setup)
		}
	}
	accounts = append(accounts, sol.Meta(sol.TokenProgramID), sol.Meta(router), sol.Meta(sol.MustPublicKeyFromBase58(t.Pool)))
	accounts = append(accounts, route.Accounts()...)
	data := make([]byte, 41)
	data[0] = 3
	for i, n := range []int64{state.Sequence, screen, t.Amount, floor, deadline.Unix()} {
		binary.LittleEndian.PutUint64(data[1+i*8:], uint64(n))
	}
	raw, err := route.Data()
	if err != nil {
		return order, err
	}
	ins = append(ins, sol.NewInstruction(v.Program, accounts, append(data, raw...)))
	var tables sol.Message
	if len(b.AddressesByLookupTableAddress) > 5 {
		return order, ErrPolicy
	}
	for key := range b.AddressesByLookupTableAddress {
		tables.AddressTableLookups = append(tables.AddressTableLookups, sol.MessageAddressTableLookup{AccountKey: key})
	}
	if err = v.provider.resolve(ctx, &tables); err != nil {
		return order, err
	}
	hash, height, err := v.Blockhash(ctx)
	if err != nil {
		return order, err
	}
	tx, err := sol.NewTransaction(ins, hash, sol.TransactionPayer(v.Keeper), sol.TransactionAddressTables(tables.GetAddressTables()))
	if err != nil {
		return order, err
	}
	if err = v.provider.checkFeeAndBlockhash(ctx, phantomFeeLimit, uint64(height), tx); err != nil {
		return order, err
	}
	if tx.Message.Header.NumRequiredSignatures != 1 {
		return order, ErrPolicy
	}
	_, err = tx.Sign(func(k sol.PublicKey) *sol.PrivateKey {
		if k == v.Keeper {
			return &v.key
		}
		return nil
	})
	if err != nil {
		return order, err
	}
	wire, err := tx.MarshalBinary()
	if err != nil || len(wire) > 1232 {
		return order, ErrPolicy
	}
	var sim struct{ Value *struct{ Err jsonNull } }
	if err = v.provider.rpcCall(ctx, "simulateTransaction", []any{base64.StdEncoding.EncodeToString(wire), map[string]any{"encoding": "base64", "commitment": "confirmed", "sigVerify": true}}, &sim); err != nil {
		return order, err
	}
	if sim.Value == nil || sim.Value.Err != explicitNull {
		return order, ErrPolicy
	}
	return VaultSigned{wire, height, floor, tx.Signatures[0].String()}, nil
}

func (v *VaultMarket) Reconcile(ctx context.Context, t SwapTerms, w []byte, sig string, height int64, send bool) (PhantomReceipt, error) {
	if err := v.VerifyNetwork(ctx); err != nil {
		return PhantomReceipt{}, err
	}
	if v.legacy.Load() {
		t.USDCWallet = ""
		send = false
	} else {
		owner, err := sol.PublicKeyFromBase58(t.USDCWallet)
		if err != nil {
			return PhantomReceipt{}, ErrPolicy
		}
		address, _, err := VaultAddress(v.Program, owner)
		if err != nil || address.String() != t.Wallet {
			return PhantomReceipt{}, ErrPolicy
		}
	}
	return v.settleSigned(ctx, t, w, sig, height, send)
}
func (v *VaultMarket) VerifyNetwork(ctx context.Context) error {
	if err := v.mainnet(ctx); err != nil {
		return err
	}
	if v.verified.Load() {
		return nil
	}
	if err := v.Immutable(ctx); err != nil {
		return err
	}
	v.verified.Store(true)
	return nil
}

// CheckKeeper verifies the same finalized program and signer used by the worker.
// A legacy program is valid for recovery but cannot accept new mandates.
func (v *VaultMarket) CheckKeeper(ctx context.Context) error {
	if err := v.VerifyNetwork(ctx); err != nil {
		return errors.New("could not verify the finalized immutable mainnet program through the configured RPC")
	}
	if v.legacy.Load() {
		return errors.New("the configured program only supports recovery")
	}
	return nil
}
