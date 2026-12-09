package workspace

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	sol "github.com/gagliardetto/solana-go"
	"github.com/google/uuid"
	"moonarch-backend/internal/execution"
)

func TestPhantomProof(t *testing.T) {
	ctx, open := testSchema(t)
	db := open()
	defer db.Close()
	s := Store{db}
	w := sol.NewWallet()
	origin := "http://localhost:3100"
	const user, other = "google-a", "google-b"
	for _, subject := range []string{user, other} {
		if err := s.CreateOperatorSession(ctx, subject+"-session", subject, subject+"@example.com", time.Now().Add(time.Hour), false); err != nil {
			t.Fatal(err)
		}
	}
	c, err := s.Challenge(ctx, user, origin, w.PublicKey().String())
	if err != nil {
		t.Fatal(err)
	}
	sig := ed25519.Sign(ed25519.PrivateKey(w.PrivateKey), []byte(c.Message))
	if _, err = s.Login(ctx, user, "http://localhost:3101", c.ID, sig); !errors.Is(err, ErrIdentity) {
		t.Fatal("wrong origin accepted", err)
	}
	if _, err = s.Login(ctx, other, origin, c.ID, sig); !errors.Is(err, ErrIdentity) {
		t.Fatal("challenge crossed accounts", err)
	}
	wrong := append([]byte{}, sig...)
	wrong[0] ^= 1
	if _, err = s.Login(ctx, user, origin, c.ID, wrong); !errors.Is(err, ErrIdentity) {
		t.Fatal("bad proof accepted", err)
	}
	token, err := s.Login(ctx, user, origin, c.ID, sig)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.Login(ctx, user, origin, c.ID, sig); !errors.Is(err, ErrIdentity) {
		t.Fatal("reused nonce", err)
	}
	if err = s.Logout(ctx, other, origin, token); err != nil {
		t.Fatal(err)
	}
	if got, err := s.Identity(ctx, other, origin, token); err != nil || got != "" {
		t.Fatal("wallet session crossed accounts", err)
	}
	otherWallet := sol.NewWallet()
	otherChallenge, err := s.Challenge(ctx, other, origin, otherWallet.PublicKey().String())
	if err != nil {
		t.Fatal(err)
	}
	otherProof := ed25519.Sign(ed25519.PrivateKey(otherWallet.PrivateKey), []byte(otherChallenge.Message))
	otherToken, err := s.Login(ctx, other, origin, otherChallenge.ID, otherProof)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := s.Identity(ctx, other, origin, otherToken); err != nil || got != otherWallet.PublicKey().String() {
		t.Fatal("second account wallet", err)
	}
	if got, err := s.Identity(ctx, user, origin, otherToken); err != nil || got != "" {
		t.Fatal("wrong account for second wallet", err)
	}
	addr, err := s.Identity(ctx, user, origin, token)
	if err != nil || addr != w.PublicKey().String() {
		t.Fatal("session missing", err)
	}
	if err = s.Logout(ctx, user, origin, token); err != nil {
		t.Fatal(err)
	}
	if addr, err = s.Identity(ctx, user, origin, token); err != nil || addr != "" {
		t.Fatal("session survived logout", err)
	}
	c, err = s.Challenge(ctx, user, origin, w.PublicKey().String())
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.ExecContext(ctx, "UPDATE wallet_challenges SET expires_at=now()-interval '1 second' WHERE id=$1", c.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Login(ctx, user, origin, c.ID, ed25519.Sign(ed25519.PrivateKey(w.PrivateKey), []byte(c.Message))); !errors.Is(err, ErrIdentity) {
		t.Fatal("expired nonce accepted", err)
	}
}
func TestJupiterLocalLifecycle(t *testing.T) {
	for _, name := range []string{"buy", "sell", "short-receipt", "incomplete-lookup", "slow-claim", "signed-restart", "failed"} {
		t.Run(name, func(t *testing.T) { exerciseLocal(t, name) })
	}
}
func exerciseLocal(t *testing.T, scenario string) {
	ctx, open := testSchema(t)
	db := open()
	defer db.Close()
	wallet := sol.NewWallet()
	k := func() sol.PublicKey { return sol.NewWallet().PublicKey() }
	a := execution.Approval{ID: uuid.NewString(), PolicyVersion: execution.Version, Genesis: k().String(), Payer: wallet.PublicKey(), InputMint: sol.MustPublicKeyFromBase58(execution.USDC), OutputMint: k(), Pool: k(), Authority: k(), SourceVault: k(), DestinationVault: k(), PoolMint: k(), PoolFee: k(), Input: 1000000, Minimum: 9900, DailyInputCap: 1000000, FeeCap: 10000, DailyFeeCap: 10000, Expires: time.Now().Add(2 * time.Minute)}
	if scenario == "sell" {
		a.InputMint, a.OutputMint = a.OutputMint, a.InputMint
	}
	source, _, _ := sol.FindAssociatedTokenAddress(a.Payer, a.InputMint)
	dest, _, _ := sol.FindAssociatedTokenAddress(a.Payer, a.OutputMint)
	router := sol.MustPublicKeyFromBase58("JUP6LkbZbjS1jKKwapdHNy74zcZ3tLUZoi5QNyVTaV4")
	event, _, _ := sol.FindProgramAddress([][]byte{[]byte("__event_authority")}, router)
	keys := []sol.PublicKey{sol.TokenProgramID, a.Payer, source, dest, router, a.OutputMint, router, event, router, sol.TokenSwapProgramID, sol.TokenProgramID, a.Pool, a.Authority, a.Payer, source, a.SourceVault, a.DestinationVault, dest, a.PoolMint, a.PoolFee}
	writable := map[sol.PublicKey]bool{a.Payer: true, source: true, dest: true, a.SourceVault: true, a.DestinationVault: true, a.PoolMint: true, a.PoolFee: true}
	var metas sol.AccountMetaSlice
	for _, v := range keys {
		metas = append(metas, sol.NewAccountMeta(v, writable[v], v == a.Payer))
	}
	d := make([]byte, 35)
	disc := sha256.Sum256([]byte("global:route"))
	copy(d, disc[:8])
	copy(d[8:16], []byte{1, 0, 0, 0, 3, 100, 0, 1})
	binary.LittleEndian.PutUint64(d[16:24], 1000000)
	binary.LittleEndian.PutUint64(d[24:32], 10000)
	binary.LittleEndian.PutUint16(d[32:34], 50)
	// The independently constructed fixture resolves two writable vaults via a v0 ALT.
	lookup := k()
	block := sol.Hash(k())
	tx, err := sol.NewTransaction([]sol.Instruction{sol.NewInstruction(router, metas, d)}, block, sol.TransactionPayer(a.Payer), sol.TransactionAddressTables(map[sol.PublicKey]sol.PublicKeySlice{lookup: {a.SourceVault, a.DestinationVault}}))
	if err != nil {
		t.Fatal(err)
	}
	payload, err := tx.MarshalBinary()
	if err != nil {
		t.Fatal(err)
	}
	table := make([]byte, 56)
	binary.LittleEndian.PutUint32(table, 1)
	binary.LittleEndian.PutUint64(table[4:], ^uint64(0))
	table = append(table, a.SourceVault[:]...)
	table = append(table, a.DestinationVault[:]...)
	var mu sync.Mutex
	var wire, sig string
	var submits int
	var landed bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		reply := func(v any) { _ = json.NewEncoder(w).Encode(v) }
		switch r.URL.Path {
		case "/swap/v2/order":
			if r.Method != "GET" || r.URL.Query().Get("taker") != a.Payer.String() {
				t.Error("wrong order request")
			}
			reply(map[string]any{"requestId": "local-request", "taker": a.Payer.String(), "inputMint": a.InputMint.String(), "outputMint": a.OutputMint.String(), "inAmount": "1000000", "outAmount": "10000", "otherAmountThreshold": "9950", "swapMode": "ExactIn", "slippageBps": 50, "lastValidBlockHeight": 150, "transaction": base64.StdEncoding.EncodeToString(payload), "routePlan": []any{map[string]any{"swapInfo": map[string]any{"ammKey": a.Pool.String(), "inputMint": a.InputMint.String(), "outputMint": a.OutputMint.String()}}}})
		case "/swap/v2/execute":
			var v map[string]string
			_ = json.NewDecoder(r.Body).Decode(&v)
			signed, e := sol.TransactionFromBase64(v["signedTransaction"])
			if e != nil || signed.VerifySignatures() != nil || v["requestId"] != "local-request" || v["lastValidBlockHeight"] != "150" {
				t.Error("invalid signed request")
				w.WriteHeader(400)
				return
			}
			wire = v["signedTransaction"]
			sig = signed.Signatures[0].String()
			submits++
			// Simulate loss of the provider response after a valid submission.
			w.WriteHeader(http.StatusGatewayTimeout)
		default:
			var req struct {
				Method string
				Params []json.RawMessage
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			var result any
			switch req.Method {
			case "getGenesisHash":
				result = a.Genesis
			case "getBlockHeight":
				result = 100
			case "getAccountInfo":
				result = map[string]any{"value": map[string]any{"owner": sol.AddressLookupTableProgramID.String(), "data": []string{base64.StdEncoding.EncodeToString(table), "base64"}}}
			case "isBlockhashValid":
				result = map[string]any{"value": true}
			case "getFeeForMessage":
				result = map[string]any{"value": 5000}
			case "simulateTransaction":
				result = map[string]any{"value": map[string]any{"err": nil}}
			case "getTransaction":
				if !landed {
					break
				}
				if len(req.Params) < 2 || string(req.Params[0]) != "\""+sig+"\"" {
					t.Error("receipt requested under wrong signature")
				}
				asset := func(mint, account sol.PublicKey, units string) any {
					idx, _ := tx.Message.GetAccountIndex(account)
					return map[string]any{"accountIndex": idx, "mint": mint.String(), "owner": a.Payer.String(), "uiTokenAmount": map[string]any{"amount": units}}
				}
				pre := make([]uint64, len(tx.Message.AccountKeys)+2)
				post := make([]uint64, len(pre))
				pre[0] = 15000
				post[0] = 10000
				loaded, _ := tx.Message.GetAddressTableLookupAccounts()
				afterIn, afterOut := "500000", "10009"
				var chainErr any
				switch scenario {
				case "short-receipt":
					afterOut = "9910" // Above the operator floor but below the signed floor.
				case "failed":
					afterIn, afterOut = "1500000", "10"
					chainErr = map[string]any{"InstructionError": []any{0, "Custom"}}
				}
				if scenario == "incomplete-lookup" {
					loaded = nil
					pre = pre[:len(pre)-2]
					post = post[:len(post)-2]
				}
				result = map[string]any{"slot": 42, "transaction": []string{wire, "base64"}, "meta": map[string]any{"err": chainErr, "fee": 5000, "preBalances": pre, "postBalances": post, "loadedAddresses": map[string]any{"writable": loaded, "readonly": []string{}}, "preTokenBalances": []any{asset(a.InputMint, source, "1500000"), asset(a.OutputMint, dest, "10")}, "postTokenBalances": []any{asset(a.InputMint, source, afterIn), asset(a.OutputMint, dest, afterOut)}}}
			default:
				t.Error("unexpected RPC method", req.Method)
			}
			reply(map[string]any{"jsonrpc": "2.0", "id": 1, "result": result})
		}
	}))
	defer server.Close()
	runner, err := execution.NewLocal(db, server.URL, server.URL)
	if err != nil {
		t.Fatal(err)
	}
	// A floor above the routed amount must fail before the signer has any effect.
	denied := a
	denied.ID = uuid.NewString()
	denied.Minimum = 11000
	if _, err = runner.Run(ctx, denied, ed25519.PrivateKey(wallet.PrivateKey)); !errors.Is(err, execution.ErrPolicy) {
		t.Fatal("bad minimum", err)
	}
	if scenario == "buy" {
		original := append([]byte{}, payload...)
		for _, variant := range []string{"destination", "extra-instruction", "amount", "additional-signer"} {
			tampered, e := sol.TransactionFromBytes(append([]byte(nil), original...))
			if e != nil {
				t.Fatal(e)
			}
			ix := &tampered.Message.Instructions[0]
			switch variant {
			case "destination":
				ix.Accounts[3] = ix.Accounts[2]
			case "extra-instruction":
				tampered.Message.Instructions = append(tampered.Message.Instructions, *ix)
			case "amount":
				binary.LittleEndian.PutUint64(ix.Data[16:24], 2000000)
			case "additional-signer":
				tampered.Message.Header.NumRequiredSignatures = 2
			}
			raw, e := tampered.MarshalBinary()
			if e != nil {
				t.Fatal(e)
			}
			mu.Lock()
			payload = raw
			mu.Unlock()
			probe := a
			probe.ID = uuid.NewString()
			if _, e = runner.Run(ctx, probe, ed25519.PrivateKey(wallet.PrivateKey)); !errors.Is(e, execution.ErrPolicy) {
				t.Fatalf("unsafe %s passed: %v", variant, e)
			}
		}
		mu.Lock()
		payload = original
		mu.Unlock()
		if _, e := execution.NewLocal(db, "https://api.jup.ag", server.URL); e == nil {
			t.Fatal("public execution transport enabled")
		}
	}
	if scenario == "slow-claim" {
		// Simulate storage acknowledging the durable claim after the quote expires.
		_, err := db.ExecContext(ctx, `CREATE FUNCTION delay_claim() RETURNS trigger LANGUAGE plpgsql AS $$
          BEGIN IF OLD.state='SIGNED' THEN PERFORM pg_sleep(2.1); END IF; RETURN NEW; END $$;
          CREATE TRIGGER delay_claim BEFORE UPDATE ON local_execution FOR EACH ROW EXECUTE FUNCTION delay_claim()`)
		if err != nil {
			t.Fatal(err)
		}
		state, err := runner.Run(ctx, a, ed25519.PrivateKey(wallet.PrivateKey))
		if state != "FAILED" || err != nil || submits != 0 {
			t.Fatalf("expired claim: state=%s sends=%d err=%v", state, submits, err)
		}
		return
	}
	keyForRun := ed25519.PrivateKey(wallet.PrivateKey)
	if scenario == "signed-restart" {
		// Fail the claim transaction after the signed reservation was committed.
		_, err = db.ExecContext(ctx, `CREATE FUNCTION interrupt_claim() RETURNS trigger LANGUAGE plpgsql AS $$
          BEGIN RAISE EXCEPTION 'fixture interrupted'; END $$;
          CREATE TRIGGER interrupt_claim BEFORE UPDATE ON local_execution FOR EACH ROW EXECUTE FUNCTION interrupt_claim()`)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = runner.Run(ctx, a, keyForRun); err == nil {
			t.Fatal("expected interrupted claim")
		}
		var saved string
		if err = db.QueryRowContext(ctx, "SELECT state FROM local_execution WHERE id=$1", a.ID).Scan(&saved); err != nil || saved != "SIGNED" || submits != 0 {
			t.Fatal(saved, submits, err)
		}
		if _, err = db.ExecContext(ctx, "DROP TRIGGER interrupt_claim ON local_execution"); err != nil {
			t.Fatal(err)
		}
		runner, err = execution.NewLocal(db, server.URL, server.URL)
		if err != nil {
			t.Fatal(err)
		}
		keyForRun = nil
	}
	state, err := runner.Run(ctx, a, keyForRun)
	if err != nil || state != "UNKNOWN" {
		t.Fatalf("submit: %s %v", state, err)
	}
	mu.Lock()
	landed = true
	mu.Unlock()
	// Resume concurrently without loading the signer key.
	reopened, err := execution.NewLocal(db, server.URL, server.URL)
	if err != nil {
		t.Fatal(err)
	}
	want := "RECONCILED"
	if scenario == "short-receipt" || scenario == "incomplete-lookup" {
		want = "MISMATCH"
	} else if scenario == "failed" {
		want = "FAILED"
	}
	restored, e := reopened.Approval(ctx, a.ID)
	if e != nil {
		t.Fatal(e)
	}
	errs := make(chan error, 2)
	for range 2 {
		go func() {
			state, e := reopened.Run(context.Background(), restored, nil)
			if state != want && e == nil {
				e = errors.New(state)
			}
			errs <- e
		}()
	}
	for range 2 {
		if e := <-errs; e != nil {
			t.Fatal(e)
		}
	}
	var count, spent, received, fee int
	err = db.QueryRowContext(ctx, "SELECT count(*),coalesce(sum(input_spent),0),coalesce(sum(output_received),0),coalesce(sum(fee_lamports),0) FROM local_execution_receipts").Scan(&count, &spent, &received, &fee)
	expectedCount, expectedIn, expectedOut, expectedFee := 1, 1000000, 9999, 5000
	if want == "MISMATCH" {
		expectedCount, expectedIn, expectedOut, expectedFee = 0, 0, 0, 0
	}
	if want == "FAILED" {
		expectedIn, expectedOut = 0, 0
	}
	if err != nil || count != expectedCount || spent != expectedIn || received != expectedOut || fee != expectedFee || submits != 1 {
		t.Fatal("settlement mismatch", count, spent, received, fee, submits, err)
	}

	another := a
	another.ID = uuid.NewString()
	if _, err = runner.Run(ctx, another, ed25519.PrivateKey(wallet.PrivateKey)); !errors.Is(err, execution.ErrPolicy) {
		t.Fatal("daily cap not enforced", err)
	}
}
