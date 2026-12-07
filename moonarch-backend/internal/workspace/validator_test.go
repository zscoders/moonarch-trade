// Opt-in end-to-end test with a fresh Agave ledger and real Solana programs.
// The HTTP adapter builds a deterministic order for this funded local pool;
// Agave simulates and executes the CPI and supplies all finalized receipts.
package workspace

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	sol "github.com/gagliardetto/solana-go"
	"github.com/gagliardetto/solana-go/programs/token"
	"github.com/google/uuid"
	"moonarch-backend/internal/execution"
)

type validatorRPC string

func (ep validatorRPC) call(ctx context.Context, method string, params []any, out any) error {
	if params == nil {
		params = []any{}
	}
	b, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": params})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, "POST", string(ep), bytes.NewReader(b))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	var envelope struct {
		Result json.RawMessage
		Error  json.RawMessage
	}
	if err = json.NewDecoder(res.Body).Decode(&envelope); err != nil {
		return err
	}
	if len(envelope.Error) > 0 {
		return fmt.Errorf("validator %s: %s", method, envelope.Error)
	}
	return json.Unmarshal(envelope.Result, out)
}

func writeValidatorAccount(t *testing.T, dir string, key, owner sol.PublicKey, data []byte) {
	t.Helper()
	account := map[string]any{"pubkey": key.String(), "account": map[string]any{"lamports": 100000000, "data": []string{base64.StdEncoding.EncodeToString(data), "base64"}, "owner": owner.String(), "executable": false, "rentEpoch": 0, "space": len(data)}}
	raw, err := json.Marshal(account)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(dir, key.String()+".json"), raw, 0600); err != nil {
		t.Fatal(err)
	}
}
func genesisMint(auth sol.PublicKey, supply uint64) []byte {
	b := make([]byte, 82)
	binary.LittleEndian.PutUint32(b, 1)
	copy(b[4:], auth[:])
	binary.LittleEndian.PutUint64(b[36:], supply)
	b[44], b[45] = 6, 1
	return b
}
func genesisTokens(mint, owner sol.PublicKey, amount uint64) []byte {
	b := make([]byte, 165)
	copy(b, mint[:])
	copy(b[32:], owner[:])
	binary.LittleEndian.PutUint64(b[64:], amount)
	b[108] = 1
	return b
}

func validatorOrder(a execution.Approval, router sol.PublicKey, block sol.Hash) (string, error) {
	src, _, err := sol.FindAssociatedTokenAddress(a.Payer, a.InputMint)
	if err != nil {
		return "", err
	}
	dst, _, err := sol.FindAssociatedTokenAddress(a.Payer, a.OutputMint)
	if err != nil {
		return "", err
	}
	event, _, err := sol.FindProgramAddress([][]byte{[]byte("__event_authority")}, router)
	if err != nil {
		return "", err
	}
	keys := []sol.PublicKey{sol.TokenProgramID, a.Payer, src, dst, router, a.OutputMint, router, event, router, sol.TokenSwapProgramID, sol.TokenProgramID, a.Pool, a.Authority, a.Payer, src, a.SourceVault, a.DestinationVault, dst, a.PoolMint, a.PoolFee}
	writable := map[sol.PublicKey]bool{a.Payer: true, src: true, dst: true, a.SourceVault: true, a.DestinationVault: true, a.PoolMint: true, a.PoolFee: true}
	var metas sol.AccountMetaSlice
	for _, k := range keys {
		metas = append(metas, sol.NewAccountMeta(k, writable[k], k == a.Payer))
	}
	data := make([]byte, 35)
	disc := sha256.Sum256([]byte("global:route"))
	copy(data, disc[:8])
	copy(data[8:16], []byte{1, 0, 0, 0, 3, 100, 0, 1})
	binary.LittleEndian.PutUint64(data[16:], uint64(a.Input))
	binary.LittleEndian.PutUint64(data[24:], uint64(a.Input))
	binary.LittleEndian.PutUint16(data[32:], 50)
	tx, err := sol.NewTransaction([]sol.Instruction{sol.NewInstruction(router, metas, data)}, block, sol.TransactionPayer(a.Payer))
	if err != nil {
		return "", err
	}
	return tx.ToBase64()
}

func fundPrivateWallet(t *testing.T, ctx context.Context, ep validatorRPC, a execution.Approval, bank *sol.Wallet) {
	t.Helper()
	before, err := execution.PrivateDepositBalance(ctx, string(ep), a.Genesis, a.Payer.String())
	if err != nil || before.USDC != "0" {
		t.Fatalf("initial deposit balance %+v %v", before, err)
	}
	if _, err = execution.PrivateDepositBalance(ctx, string(ep), sol.NewWallet().PublicKey().String(), a.Payer.String()); err == nil {
		t.Fatal("wrong genesis accepted")
	}
	src, _, err := sol.FindAssociatedTokenAddress(bank.PublicKey(), a.InputMint)
	if err != nil {
		t.Fatal(err)
	}
	dest, _, err := sol.FindAssociatedTokenAddress(a.Payer, a.InputMint)
	if err != nil {
		t.Fatal(err)
	}
	var latest struct{ Value struct{ Blockhash sol.Hash } }
	if err = ep.call(ctx, "getLatestBlockhash", []any{map[string]string{"commitment": "confirmed"}}, &latest); err != nil {
		t.Fatal(err)
	}
	ix := token.NewTransferCheckedInstruction(uint64(a.Input), 6, src, a.InputMint, dest, bank.PublicKey(), nil).Build()
	tx, err := sol.NewTransaction([]sol.Instruction{ix}, latest.Value.Blockhash, sol.TransactionPayer(bank.PublicKey()))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = tx.Sign(func(pub sol.PublicKey) *sol.PrivateKey {
		if pub == bank.PublicKey() {
			return &bank.PrivateKey
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	wire, err := tx.ToBase64()
	if err != nil {
		t.Fatal(err)
	}
	var sig string
	if err = ep.call(ctx, "sendTransaction", []any{wire, map[string]string{"encoding": "base64", "preflightCommitment": "confirmed"}}, &sig); err != nil {
		t.Fatal(err)
	}
	for ctx.Err() == nil {
		b, err := execution.PrivateDepositBalance(ctx, string(ep), a.Genesis, a.Payer.String())
		if err != nil {
			t.Fatal(err)
		}
		if b.USDC == strconv.FormatInt(a.Input, 10) && b.Slot > before.Slot {
			t.Logf("deposit finalized amount=%s slot=%d", b.USDC, b.Slot)
			return
		}
		time.Sleep(300 * time.Millisecond)
	}
	t.Fatal(ctx.Err())
}

func TestAgaveFullExit(t *testing.T) {
	bin := os.Getenv("MOONARCH_TEST_VALIDATOR")
	if bin == "" {
		t.Skip("set MOONARCH_TEST_VALIDATOR and the two verified program files for private validator acceptance")
	}
	router := sol.MustPublicKeyFromBase58("JUP6LkbZbjS1jKKwapdHNy74zcZ3tLUZoi5QNyVTaV4")
	programs := []struct {
		env, hash string
		id        sol.PublicKey
	}{
		{"MOONARCH_TEST_ROUTER_SO", "8dc677fecd01ec65c5e4c85c42851a92e262dd83eab9df4705a93411a46310e9", router},
		{"MOONARCH_TEST_SWAP_SO", "f86b866c8717f4a052bd61b36bfd1dee203d32673a0bb5cb1fbd8b99f8e65719", sol.TokenSwapProgramID},
	}
	_, open := testSchema(t)
	db := open()
	defer db.Close()
	tmp := t.TempDir()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	key := func() sol.PublicKey { return sol.NewWallet().PublicKey() }
	wallet := sol.NewWallet()
	payer := wallet.PublicKey()
	var managed execution.MessageSigner
	if pub := os.Getenv("MOONARCH_TEST_TRANSIT_PUBLIC"); pub != "" {
		raw, err := base64.StdEncoding.DecodeString(pub)
		if err != nil || len(raw) != 32 {
			t.Fatal("invalid test Transit public key")
		}
		payer = sol.PublicKeyFromBytes(raw)
		signer, err := execution.NewTransitSigner(os.Getenv("MOONARCH_TEST_TRANSIT_URL"), "moonarch", os.Getenv("MOONARCH_TEST_TRANSIT_TOKEN_FILE"), 1, payer)
		if err != nil {
			t.Fatal(err)
		}
		managed = signer
	}
	mintA, mintB := sol.MustPublicKeyFromBase58(execution.USDC), key()
	a := execution.Approval{ID: uuid.NewString(), PolicyVersion: execution.Version, Payer: payer, InputMint: mintA, OutputMint: mintB, Pool: key(), SourceVault: key(), DestinationVault: key(), PoolMint: key(), PoolFee: key(), Input: 1000000, FeeCap: 10000, DailyFeeCap: 30000, DailyInputCap: 1000000}
	auth, bump, err := sol.FindProgramAddress([][]byte{a.Pool[:]}, sol.TokenSwapProgramID)
	if err != nil {
		t.Fatal(err)
	}
	a.Authority = auth
	accountDir := filepath.Join(tmp, "accounts")
	if err = os.Mkdir(accountDir, 0700); err != nil {
		t.Fatal(err)
	}
	const depth = 1000000000000
	bank := sol.NewWallet()
	writeValidatorAccount(t, accountDir, bank.PublicKey(), sol.SystemProgramID, nil)
	treasury, _, err := sol.FindAssociatedTokenAddress(bank.PublicKey(), mintA)
	if err != nil {
		t.Fatal(err)
	}
	writeValidatorAccount(t, accountDir, treasury, sol.TokenProgramID, genesisTokens(mintA, bank.PublicKey(), 1000000))
	writeValidatorAccount(t, accountDir, mintA, sol.TokenProgramID, genesisMint(auth, depth+1000000))
	writeValidatorAccount(t, accountDir, mintB, sol.TokenProgramID, genesisMint(auth, depth))
	writeValidatorAccount(t, accountDir, a.PoolMint, sol.TokenProgramID, genesisMint(auth, 1000000000))
	writeValidatorAccount(t, accountDir, key(), sol.TokenProgramID, genesisTokens(a.PoolMint, bank.PublicKey(), 1000000000))
	for _, side := range []struct {
		mint, vault sol.PublicKey
		funds       uint64
	}{{mintA, a.SourceVault, 0}, {mintB, a.DestinationVault, 0}} {
		ata, _, err := sol.FindAssociatedTokenAddress(payer, side.mint)
		if err != nil {
			t.Fatal(err)
		}
		writeValidatorAccount(t, accountDir, ata, sol.TokenProgramID, genesisTokens(side.mint, payer, side.funds))
		writeValidatorAccount(t, accountDir, side.vault, sol.TokenProgramID, genesisTokens(side.mint, auth, depth))
	}
	writeValidatorAccount(t, accountDir, a.PoolFee, sol.TokenProgramID, genesisTokens(a.PoolMint, key(), 0))
	state := make([]byte, 324)
	state[0], state[1], state[2] = 1, 1, bump
	for i, k := range []sol.PublicKey{sol.TokenProgramID, a.SourceVault, a.DestinationVault, a.PoolMint, mintA, mintB, a.PoolFee} {
		copy(state[3+i*32:], k[:])
	}
	writeValidatorAccount(t, accountDir, a.Pool, sol.TokenSwapProgramID, state)
	const ep = validatorRPC("http://127.0.0.1:18899")
	for _, port := range []string{"18899", "18900", "18999"} {
		listener, err := net.Listen("tcp4", "127.0.0.1:"+port)
		if err != nil {
			t.Fatalf("private validator port %s unavailable", port)
		}
		listener.Close()
	}
	args := []string{"--quiet", "--ledger", filepath.Join(tmp, "ledger"), "--bind-address", "127.0.0.1", "--rpc-port", "18899", "--faucet-port", "18999", "--dynamic-port-range", "19100-19200", "--mint", payer.String(), "--account-dir", accountDir}
	for _, p := range programs {
		path := os.Getenv(p.env)
		b, err := os.ReadFile(path)
		if err != nil || fmt.Sprintf("%x", sha256.Sum256(b)) != p.hash {
			t.Fatalf("missing or unexpected %s", p.env)
		}
		args = append(args, "--upgradeable-program", p.id.String(), path, "none")
	}
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Dir = tmp
	log, err := os.Create(filepath.Join(tmp, "validator.log"))
	if err != nil {
		t.Fatal(err)
	}
	defer log.Close()
	cmd.Stdout, cmd.Stderr = log, log
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait(); close(done) }()
	defer func() { _ = cmd.Process.Kill(); <-done }()
	for {
		var slot uint64
		if ep.call(ctx, "getSlot", []any{map[string]string{"commitment": "finalized"}}, &slot) == nil && slot > 1 {
			break
		}
		select {
		case <-done:
			b, _ := os.ReadFile(log.Name())
			t.Fatalf("validator exited: %s", b)
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(250 * time.Millisecond):
		}
	}
	if err = ep.call(ctx, "getGenesisHash", nil, &a.Genesis); err != nil {
		t.Fatal(err)
	}
	fundPrivateWallet(t, ctx, ep, a, bank)
	for _, side := range []string{"BUY", "SELL"} {
		a.Minimum = a.Input * 995 / 1000
		a.Expires = time.Now().Add(time.Minute)
		if a.Input <= 0 {
			t.Fatal("empty order")
		}
		cur := a
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/swap/v2/order":
				var block struct {
					Value struct {
						Blockhash            sol.Hash
						LastValidBlockHeight uint64
					}
				}
				if err := ep.call(r.Context(), "getLatestBlockhash", []any{map[string]string{"commitment": "confirmed"}}, &block); err != nil {
					http.Error(w, "block", 500)
					return
				}
				wire, err := validatorOrder(cur, router, block.Value.Blockhash)
				if err != nil {
					http.Error(w, "order", 500)
					return
				}
				_ = json.NewEncoder(w).Encode(map[string]any{"requestId": cur.ID, "taker": payer.String(), "inputMint": cur.InputMint.String(), "outputMint": cur.OutputMint.String(), "inAmount": strconv.FormatInt(cur.Input, 10), "outAmount": strconv.FormatInt(cur.Input, 10), "otherAmountThreshold": strconv.FormatInt(cur.Minimum, 10), "swapMode": "ExactIn", "slippageBps": 50, "lastValidBlockHeight": block.Value.LastValidBlockHeight, "transaction": wire, "routePlan": []any{map[string]any{"swapInfo": map[string]string{"ammKey": cur.Pool.String(), "inputMint": cur.InputMint.String(), "outputMint": cur.OutputMint.String()}}}})
			case "/swap/v2/execute":
				var send map[string]string
				if json.NewDecoder(r.Body).Decode(&send) != nil || send["requestId"] != cur.ID {
					http.Error(w, "request", 400)
					return
				}
				var sig string
				if err := ep.call(r.Context(), "sendTransaction", []any{send["signedTransaction"], map[string]any{"encoding": "base64", "preflightCommitment": "confirmed"}}, &sig); err != nil {
					t.Errorf("send: %v", err)
					http.Error(w, "submit", 502)
					return
				}
				// Deliberately lose the provider acknowledgement after the validator accepts.
				http.Error(w, "acknowledgement lost", 504)
			default:
				http.NotFound(w, r)
			}
		}))
		runner, err := execution.NewLocal(db, srv.URL, string(ep))
		if err != nil {
			srv.Close()
			t.Fatal(err)
		}
		var status string
		if managed != nil {
			status, err = runner.RunWithSigner(ctx, a, managed)
		} else {
			status, err = runner.Run(ctx, a, []byte(wallet.PrivateKey))
		}
		if err != nil {
			srv.Close()
			t.Fatalf("%s signing: %v", side, err)
		}
		for status == "UNKNOWN" && ctx.Err() == nil {
			time.Sleep(500 * time.Millisecond)
			status, err = runner.Run(ctx, a, nil)
			if err != nil {
				break
			}
		}
		srv.Close()
		if err != nil || status != "RECONCILED" {
			t.Fatalf("%s final state %s %v", side, status, err)
		}
		var spent, received, fee int64
		if err = db.QueryRowContext(ctx, "SELECT input_spent,output_received,fee_lamports FROM local_execution_receipts WHERE intent=$1", a.ID).Scan(&spent, &received, &fee); err != nil {
			t.Fatal(err)
		}
		if spent != a.Input || received < a.Minimum || fee <= 0 || fee > a.FeeCap {
			t.Fatalf("receipt mismatch %d %d %d", spent, received, fee)
		}
		t.Logf("%s finalized spent=%d received=%d fee_lamports=%d", side, spent, received, fee)
		a.ID = uuid.NewString()
		a.Input = received
		a.DailyInputCap = received
		a.SourceVault, a.DestinationVault = a.DestinationVault, a.SourceVault
		a.InputMint, a.OutputMint = a.OutputMint, a.InputMint
	}
	ata, _, _ := sol.FindAssociatedTokenAddress(payer, mintB)
	var balance struct{ Value struct{ Amount string } }
	if err := ep.call(ctx, "getTokenAccountBalance", []any{ata.String(), map[string]string{"commitment": "finalized"}}, &balance); err != nil || balance.Value.Amount != "0" {
		t.Fatalf("final token residual %s %v", balance.Value.Amount, err)
	}
}
