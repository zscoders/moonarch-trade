package execution

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	sol "github.com/gagliardetto/solana-go"
)

func signerFixture(t *testing.T, wallet *sol.Wallet, venue *PhantomMarket) (*SwapSigner, string, string, SwapLimits) {
	t.Helper()
	directory := t.TempDir()
	keyFile := filepath.Join(directory, "wallet.json")
	ints := make([]int, len(wallet.PrivateKey))
	for i, b := range wallet.PrivateKey {
		ints[i] = int(b)
	}
	raw, _ := json.Marshal(ints)
	if err := os.WriteFile(keyFile, raw, 0600); err != nil {
		t.Fatal(err)
	}
	limits := SwapLimits{Wallet: wallet.PublicKey().String(), MaxBuy: 1_000_000, DailyBuy: 20_000_000, SlippageBPS: 50, MaxTransactions: 100}
	signer, err := OpenSwapSigner(keyFile, filepath.Join(directory, "state"), limits, venue)
	if err != nil {
		t.Fatal(err)
	}
	return signer, keyFile, filepath.Join(directory, "state"), limits
}

func TestSwapSignerDurabilityAndPolicy(t *testing.T) {
	wallet := sol.NewWallet()
	signer, keyFile, directory, limits := signerFixture(t, wallet, &PhantomMarket{})
	mint := sol.NewWallet().PublicKey().String()
	terms := SwapTerms{Wallet: limits.Wallet, Input: USDC, Output: mint, Pool: sol.NewWallet().PublicKey().String(), Amount: 1_000_000, Floor: 100}
	if err := signer.check(terms, time.Now()); err != nil {
		t.Fatal(err)
	}
	for _, change := range []func(*SwapTerms){
		func(v *SwapTerms) { v.Wallet = sol.NewWallet().PublicKey().String() },
		func(v *SwapTerms) { v.USDCWallet = sol.NewWallet().PublicKey().String() },
		func(v *SwapTerms) { v.Amount = 1_000_001 },
		func(v *SwapTerms) { v.Input, v.Output = mint, USDC },
	} {
		altered := terms
		change(&altered)
		if signer.check(altered, time.Now()) == nil {
			t.Fatal("unsafe terms accepted", altered)
		}
	}
	if _, err := signer.sign(context.Background(), "arbitrary-message"); err == nil {
		t.Fatal("arbitrary signature accepted")
	}
	// Signing can only consume a build already checked by the isolated builder.
	wire := make([]byte, 120)
	wire[0] = 1
	copy(wire[65:], "validated fixture")
	hash := hashBytes(wire)
	signer.prepared[hash] = preparedSwap{terms, PhantomOrder{Wire: wire, Height: 100, Minimum: 100}, time.Now().Add(time.Second)}
	signed, err := signer.sign(context.Background(), hash)
	if err != nil {
		t.Fatal(err)
	}
	if signer.check(terms, time.Now()) == nil {
		t.Fatal("second in-flight order accepted")
	}
	if _, err = OpenSwapSigner(keyFile, directory, limits, &PhantomMarket{}); err == nil {
		t.Fatal("concurrent journal owner accepted")
	}
	if err = signer.Close(); err != nil {
		t.Fatal(err)
	}
	signer, err = OpenSwapSigner(keyFile, directory, limits, &PhantomMarket{})
	if err != nil {
		t.Fatal(err)
	}
	defer signer.Close()
	replay, err := signer.sign(context.Background(), hash)
	if err != nil || !bytes.Equal(signed, replay) || len(signer.journal.Records) != 1 {
		t.Fatal("restart did not recover identical signature", err)
	}
	signer.journal.Records[0].State = "FILLED"
	signer.journal.Records[0].Received = 100
	sell := terms
	sell.Input, sell.Output = mint, USDC
	sell.Amount = 100
	if err = signer.check(sell, time.Now()); err != nil {
		t.Fatal("full exit rejected", err)
	}
	sell.Amount = 101
	if signer.check(sell, time.Now()) == nil {
		t.Fatal("sale of unrelated wallet holdings accepted")
	}
	signer.journal.Records[0].State = "FAILED"
	signer.limits.DailyBuy = 1_000_000
	if signer.check(terms, time.Now()) == nil {
		t.Fatal("failed signed order refunded daily allowance")
	}
	signer.journal.Records[0].Created = time.Now().Add(-25 * time.Hour)
	if err = signer.check(terms, time.Now()); err != nil {
		t.Fatal("rolling allowance did not recover", err)
	}
	signer.fault = true
	if _, err = signer.sign(context.Background(), hash); err == nil {
		t.Fatal("signature returned after journal fault")
	}
}

func TestSwapSignerRejectsArbitraryAPIAndCorruptState(t *testing.T) {
	signer, keyFile, directory, limits := signerFixture(t, sol.NewWallet(), &PhantomMarket{})
	for _, request := range []struct{ path, body string }{
		{"/sign", `{"Hash":"unknown"}`},
		{"/prepare", `{"Wallet":"anything","withdraw":"destination"}`},
		{"/withdraw", `{}`},
	} {
		recorder := httptest.NewRecorder()
		signer.ServeHTTP(recorder, httptest.NewRequest("POST", request.path, bytes.NewBufferString(request.body)))
		if recorder.Code < 400 {
			t.Fatal("unexpected accepted API", request.path)
		}
	}
	signer.Close()
	if err := os.WriteFile(filepath.Join(directory, "journal.json"), []byte(`{"Wallet":"`+limits.Wallet+`","Records":[{}]}`), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := OpenSwapSigner(keyFile, directory, limits, &PhantomMarket{}); err == nil {
		t.Fatal("corrupt journal accepted")
	}
}

func TestSwapClientUsesIsolatedSocket(t *testing.T) {
	signer, _, _, limits := signerFixture(t, sol.NewWallet(), &PhantomMarket{})
	defer signer.Close()
	// Short path also fits macOS sockaddr_un.
	directory, err := os.MkdirTemp("", "swap-socket-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(directory)
	socket := filepath.Join(directory, "signer.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	server := &http.Server{Handler: signer}
	defer server.Close()
	go server.Serve(listener)
	client := NewSwapClient(socket, limits.Wallet)
	got, err := client.Limits(context.Background())
	if err != nil || got != limits {
		t.Fatal("socket policy mismatch", got, err)
	}
	client.Wallet = sol.NewWallet().PublicKey().String()
	if _, err = client.Limits(context.Background()); err == nil {
		t.Fatal("mismatched signer identity accepted")
	}
}
