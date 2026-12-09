package execution

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	sol "github.com/gagliardetto/solana-go"
)

// Captured from the public Jupiter /swap/v2/build endpoint without a signature.
// It contains a three-hop Whirlpool route and the shared-accounts instruction.
func TestPhantomMainnetRoute(t *testing.T) {
	raw, err := os.ReadFile("testdata/phantom_whirlpool_build.json")
	if err != nil {
		t.Fatal(err)
	}
	var b routedBuild
	if err = json.Unmarshal(raw, &b); err != nil {
		t.Fatal(err)
	}
	terms := SwapTerms{Wallet: b.SwapInstruction.Accounts[1].Pubkey.String(), Input: b.InputMint, Output: b.OutputMint, Pool: b.RoutePlan[len(b.RoutePlan)-1].SwapInfo.AmmKey, Amount: 1_000_000, Floor: 990_000}
	ix, setup, floor, err := phantomRoute(b, terms)
	if err != nil || ix.ProgramID() != router || setup.ProgramID() != sol.SPLAssociatedTokenAccountProgramID || floor < terms.Floor {
		t.Fatal("public Whirlpool build rejected", err)
	}
	old := b.SwapInstruction.Accounts[5].Pubkey
	b.SwapInstruction.Accounts[5].Pubkey = sol.NewWallet().PublicKey()
	if _, _, _, err = phantomRoute(b, terms); err == nil {
		t.Fatal("third party recipient accepted")
	}
	b.SwapInstruction.Accounts[5].Pubkey = old
	terms.Amount++
	if _, _, _, err = phantomRoute(b, terms); err == nil {
		t.Fatal("wrong debit accepted")
	}
	terms.Amount--
	data, _ := base64.StdEncoding.DecodeString(b.SwapInstruction.Data)
	data[9] ^= 1
	b.SwapInstruction.Data = base64.StdEncoding.EncodeToString(data)
	if _, _, _, err = phantomRoute(b, terms); err == nil {
		t.Fatal("wire amount differs from quote")
	}
}

func TestPhantomSimulatedWalletLimits(t *testing.T) {
	wallet := sol.NewWallet().PublicKey()
	mint := sol.NewWallet().PublicKey()
	terms := SwapTerms{Wallet: wallet.String(), Input: USDC, Output: mint.String(), Amount: 1_000_000, Floor: 9990}
	token := func(m sol.PublicKey, n uint64) *walletBankAccount {
		raw := make([]byte, 165)
		copy(raw, m[:])
		copy(raw[32:], wallet[:])
		binary.LittleEndian.PutUint64(raw[64:], n)
		raw[108] = 1
		return &walletBankAccount{Owner: sol.TokenProgramID.String(), Lamports: 2_039_280, Data: []string{base64.StdEncoding.EncodeToString(raw), "base64"}}
	}
	payer := func(n uint64) *walletBankAccount {
		return &walletBankAccount{Owner: sol.SystemProgramID.String(), Lamports: n}
	}
	usdc := sol.MustPublicKeyFromBase58(USDC)
	before := []*walletBankAccount{payer(10_000_000), token(usdc, 20_000_000), nil}
	after := []*walletBankAccount{payer(10_000_000 - 2_039_280 - 12_000), token(usdc, 19_000_000), token(mint, 10000)}
	if err := verifyWalletChanges(terms, terms.Floor, before, after); err != nil {
		t.Fatal(err)
	}
	after[0].Lamports -= 1_000_000
	if err := verifyWalletChanges(terms, terms.Floor, before, after); err == nil {
		t.Fatal("extra SOL debit allowed")
	}
	after[0] = before[0]
	after[1] = token(usdc, 18_999_999)
	if err := verifyWalletChanges(terms, terms.Floor, before, after); err == nil {
		t.Fatal("extra token debit allowed")
	}
	after[1] = token(usdc, 19_000_000)
	after[2] = token(mint, 9989)
	if err := verifyWalletChanges(terms, terms.Floor, before, after); err == nil {
		t.Fatal("below-minimum return allowed")
	}
}

func TestPhantomPreflightAndFinalizedReceipt(t *testing.T) {
	raw, err := os.ReadFile("testdata/phantom_whirlpool_build.json")
	if err != nil {
		t.Fatal(err)
	}
	var b routedBuild
	if err = json.Unmarshal(raw, &b); err != nil {
		t.Fatal(err)
	}
	wallet := sol.NewWallet()
	a := b.SwapInstruction.Accounts
	// Substitute a fixture wallet and its ATAs into the archived route.
	old := a[1].Pubkey
	src, _ := ata(wallet.PublicKey(), a[6].Pubkey, a[8].Pubkey)
	dst, _ := ata(wallet.PublicKey(), a[7].Pubkey, a[9].Pubkey)
	oldSrc, oldDst := a[2].Pubkey, a[5].Pubkey
	for i, m := range a {
		switch m.Pubkey {
		case old:
			a[i].Pubkey = wallet.PublicKey()
		case oldSrc:
			a[i].Pubkey = src
		case oldDst:
			a[i].Pubkey = dst
		}
	}
	payer := wallet.PublicKey()
	terms := SwapTerms{Wallet: payer.String(), Input: b.InputMint, Output: b.OutputMint, Pool: b.RoutePlan[len(b.RoutePlan)-1].SwapInfo.AmmKey, Amount: 1_000_000, Floor: 990_000}
	table := sol.NewWallet().PublicKey()
	b.AddressesByLookupTableAddress = map[sol.PublicKey]sol.PublicKeySlice{table: {}}
	tableData := make([]byte, 56)
	binary.LittleEndian.PutUint32(tableData, 1)
	binary.LittleEndian.PutUint64(tableData[4:], ^uint64(0))
	seen := map[sol.PublicKey]bool{}
	for _, m := range a {
		if !seen[m.Pubkey] {
			tableData = append(tableData, m.Pubkey[:]...)
			seen[m.Pubkey] = true
		}
	}
	bankToken := func(m sol.PublicKey, n uint64) *walletBankAccount {
		data := make([]byte, 165)
		copy(data, m[:])
		copy(data[32:], payer[:])
		binary.LittleEndian.PutUint64(data[64:], n)
		data[108] = 1
		return &walletBankAccount{Owner: sol.TokenProgramID.String(), Lamports: 2_039_280, Data: []string{base64.StdEncoding.EncodeToString(data), "base64"}}
	}
	before := []*walletBankAccount{{Owner: sol.SystemProgramID.String(), Lamports: 10_000_000}, bankToken(a[6].Pubkey, 20_000_000), nil}
	after := []*walletBankAccount{{Owner: sol.SystemProgramID.String(), Lamports: 7_948_720}, bankToken(a[6].Pubkey, 19_000_000), bankToken(a[7].Pubkey, 1_000_607)}
	var submitted []byte
	finalized := false
	match := func(owner string, mint string, amount string) map[string]any {
		return map[string]any{"owner": owner, "mint": mint, "uiTokenAmount": map[string]string{"amount": amount}}
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "GET" {
			if r.URL.Query().Get("taker") != payer.String() {
				t.Error("wrong taker")
			}
			json.NewEncoder(w).Encode(b)
			return
		}
		var req struct {
			Method string
			Params []json.RawMessage
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
			return
		}
		var result any
		switch req.Method {
		case "getGenesisHash":
			result = MainnetGenesis
		case "getAccountInfo":
			result = map[string]any{"value": map[string]any{"owner": sol.AddressLookupTableProgramID.String(), "data": []string{base64.StdEncoding.EncodeToString(tableData), "base64"}}}
		case "getLatestBlockhash":
			result = map[string]any{"value": map[string]any{"blockhash": table.String(), "lastValidBlockHeight": uint64(200)}}
		case "getBlockHeight":
			result = 150
		case "getFeeForMessage":
			result = map[string]int{"value": 12000}
		case "isBlockhashValid":
			result = map[string]bool{"value": true}
		case "simulateTransaction":
			result = map[string]any{"value": map[string]any{"err": nil, "accounts": after}}
		case "getMultipleAccounts":
			var keys []string
			_ = json.Unmarshal(req.Params[0], &keys)
			if len(keys) == 3 {
				result = map[string]any{"context": map[string]int{"slot": 50}, "value": before}
			} else {
				result = map[string]any{"value": make([]any, len(keys))}
			}
		case "sendTransaction":
			var encoded string
			_ = json.Unmarshal(req.Params[0], &encoded)
			wire, _ := base64.StdEncoding.DecodeString(encoded)
			if len(wire) < 65 || (len(submitted) > 0 && !bytes.Equal(wire, submitted)) {
				t.Error("unexpected transaction submission")
				return
			}
			submitted = wire
			result = sol.SignatureFromBytes(wire[1:65]).String()
		case "getTransaction":
			if finalized {
				result = map[string]any{"slot": 60, "transaction": []string{base64.StdEncoding.EncodeToString(submitted), "base64"}, "meta": map[string]any{"err": nil, "fee": 12000, "preTokenBalances": []any{match(terms.Wallet, terms.Input, "20000000")}, "postTokenBalances": []any{match(terms.Wallet, terms.Input, "19000000"), match(terms.Wallet, terms.Output, "1000607")}}}
			}
		default:
			t.Errorf("unexpected RPC %s", req.Method)
		}
		json.NewEncoder(w).Encode(map[string]any{"id": 1, "jsonrpc": "2.0", "result": result})
	}))
	defer server.Close()
	wireTransport := transport{client: server.Client(), base: server.URL}
	venue := PhantomMarket{localProvider{wireTransport, wireTransport}}
	// The same archived shared route must fit a single keeper-signed vault packet.
	program := sol.NewWallet().PublicKey()
	owner := sol.NewWallet().PublicKey()
	address, _, err := VaultAddress(program, owner)
	if err != nil {
		t.Fatal(err)
	}
	vaultMarket := VaultMarket{PhantomMarket: &venue, Program: program, Keeper: payer, key: wallet.PrivateKey}
	state := VaultState{Owner: owner.String(), Address: address.String(), Delegate: address.String(), Balance: 20_000_000, Allowance: 20_000_000, Remaining: 20_000_000, Exists: true, Enabled: true, Keeper: payer.String(), Sequence: 3}
	if terms.Input != USDC {
		state.Mint = terms.Input
		state.Quantity = terms.Amount
		state.Screen = 19
	}
	vaultOrder, err := vaultMarket.Build(context.Background(), state, terms, 19, time.Now().Add(25*time.Second))
	if err != nil {
		t.Fatal("vault build", err)
	}
	vtx, err := sol.TransactionFromBytes(vaultOrder.Wire)
	if err != nil || vtx.VerifySignatures() != nil || len(vaultOrder.Wire) > 1232 || len(vtx.Signatures) != 1 ||
		vtx.Message.AccountKeys[0] != payer || vtx.Message.AccountKeys[vtx.Message.Instructions[len(vtx.Message.Instructions)-1].ProgramIDIndex] != program {
		t.Fatal("invalid vault transaction", err)
	}
	signer, _, _, _ := signerFixture(t, wallet, &venue)
	defer signer.Close()
	signer.limits.SlippageBPS = 1
	if _, err := signer.prepare(context.Background(), terms); err == nil {
		t.Fatal("provider exceeded signer slippage cap")
	}
	signer.limits.SlippageBPS = 50
	built, err := signer.prepare(context.Background(), terms)
	if err != nil {
		t.Fatal(err)
	}
	if len(submitted) != 0 {
		t.Fatal("unsigned transaction submitted")
	}
	signed, err := signer.sign(context.Background(), hashBytes(built.Wire))
	if err != nil {
		t.Fatal(err)
	}
	signature, err := VerifyPhantomSignature(terms.Wallet, built.Wire, signed)
	if err != nil {
		t.Fatal(err)
	}
	terms.Floor = built.Minimum
	r, err := venue.Settle(context.Background(), terms, signed, signature, built.Height)
	if err != nil || r.State != "" || !bytes.Equal(submitted, signed) {
		t.Fatal(r, err)
	}
	finalized = true
	r, err = venue.Settle(context.Background(), terms, signed, signature, built.Height)
	if err != nil || r.State != "FILLED" || r.Received != 1_000_607 || r.Fee != 12000 {
		t.Fatal(r, err)
	}
	if err = signer.refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	sellTerms := SwapTerms{Wallet: terms.Wallet, Input: terms.Output, Output: USDC, Pool: terms.Pool, Amount: r.Received, Floor: 1}
	if err = signer.check(sellTerms, time.Now()); err != nil {
		t.Fatal("finalized entry did not authorize its exit", err)
	}
}

func TestDelegatedReceiptUsesWalletUSDCAndProgramPosition(t *testing.T) {
	wallet := sol.NewWallet().PublicKey().String()
	position := sol.NewWallet().PublicKey().String()
	mint := sol.NewWallet().PublicKey().String()
	balance := func(owner, mint, amount string) tokenBalance {
		row := tokenBalance{Owner: owner, Mint: mint}
		row.UiTokenAmount.Amount = amount
		return row
	}
	wire := []byte{1, 2, 3}
	fee := int64(12000)
	r := chainRecord{Slot: 1, Transaction: []string{base64.StdEncoding.EncodeToString(wire), "base64"}, Meta: &metadata{Fee: &fee, Err: explicitNull}}
	terms := SwapTerms{Wallet: position, USDCWallet: wallet, Input: USDC, Output: mint, Amount: 1_000_000, Floor: 800_000}
	r.Meta.PreTokenBalances = []tokenBalance{balance(wallet, USDC, "20000000")}
	r.Meta.PostTokenBalances = []tokenBalance{balance(wallet, USDC, "19000000"), balance(position, mint, "800000")}
	if got := phantomReceipt(terms, wire, r); got.State != "FILLED" || got.Received != 800_000 {
		t.Fatal("wallet debit to position", got)
	}
	terms.Input, terms.Output, terms.Amount, terms.Floor = mint, USDC, 800_000, 990_000
	r.Meta.PreTokenBalances = r.Meta.PostTokenBalances
	r.Meta.PostTokenBalances = []tokenBalance{balance(wallet, USDC, "20040000"), balance(position, mint, "0")}
	if got := phantomReceipt(terms, wire, r); got.State != "FILLED" || got.Received != 1_040_000 {
		t.Fatal("position sale to wallet", got)
	}
	r.Meta.PostTokenBalances = []tokenBalance{balance(wallet, USDC, "19000000"), balance(position, USDC, "1040000")}
	if got := phantomReceipt(terms, wire, r); got.State != "MISMATCH" {
		t.Fatal("wrong owner credited", got)
	}
}

func TestWalletAllowanceUsesThePositionDelegate(t *testing.T) {
	owner := sol.NewWallet().PublicKey()
	position := sol.NewWallet().PublicKey()
	other := sol.NewWallet().PublicKey()
	data := make([]byte, 165)
	mint := sol.MustPublicKeyFromBase58(USDC)
	copy(data, mint[:])
	copy(data[32:], owner[:])
	data[108] = 1
	binary.LittleEndian.PutUint64(data[64:], 20_000_000)
	binary.LittleEndian.PutUint32(data[72:], 1)
	copy(data[76:], position[:])
	binary.LittleEndian.PutUint64(data[121:], 2_000_000)
	read := func() VaultState {
		t.Helper()
		s := VaultState{Address: position.String(), Remaining: 3_000_000}
		err := s.readUSDC(&walletBankAccount{Owner: sol.TokenProgramID.String(), Data: []string{base64.StdEncoding.EncodeToString(data), "base64"}}, owner)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	s := read()
	if s.Balance != 20_000_000 || s.Allowance != 2_000_000 || s.EntryBlock() != "" {
		t.Fatal("delegation", s)
	}
	copy(data[76:], other[:])
	s = read()
	if s.Allowance != 0 || s.Delegate != other.String() || s.EntryBlock() != "APPROVAL_REQUIRED" {
		t.Fatal("foreign approval", s)
	}
	copy(data[32:], other[:])
	s = read()
	if s.EntryBlock() != "USDC_UNAVAILABLE" || !s.USDCUnavailable {
		t.Fatal("reassigned account", s)
	}
}
