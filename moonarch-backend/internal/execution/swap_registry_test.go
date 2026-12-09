package execution

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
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

func registerTestWallet(t *testing.T, r *SwapRegistry, owner string, wallet *sol.Wallet, daily int64) SwapLimits {
	t.Helper()
	limits := SwapLimits{Wallet: wallet.PublicKey().String(), MaxBuy: 1_000_000, DailyBuy: daily, SlippageBPS: 25, MaxTransactions: 10}
	c, err := r.challenge(owner, limits)
	if err != nil {
		t.Fatal(err)
	}
	key, err := x509.ParsePKIXPublicKey(c.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	encrypted, err := rsa.EncryptOAEP(sha256.New(), rand.Reader, key.(*rsa.PublicKey), []byte(wallet.PrivateKey.String()), []byte(c.ID))
	if err != nil {
		t.Fatal(err)
	}
	proof := EnrollmentProof{Wallet: limits.Wallet, ID: c.ID, Ciphertext: encrypted, Signature: ed25519.Sign(ed25519.PrivateKey(wallet.PrivateKey), []byte(c.Message))}
	if _, err = r.enroll("other-owner", proof); err == nil {
		t.Fatal("cross owner enrollment accepted")
	}
	if _, err = r.enroll(owner, proof); err != nil {
		t.Fatal(err)
	}
	if _, err = r.enroll(owner, proof); err == nil {
		t.Fatal("consumed proof replay accepted")
	}
	return limits
}
func registryHTTP(r *SwapRegistry, method, path, owner string, input any) *httptest.ResponseRecorder {
	raw, _ := json.Marshal(input)
	req := httptest.NewRequest(method, path, bytes.NewReader(raw))
	req.Header.Set("X-Signer-Owner", owner)
	recorder := httptest.NewRecorder()
	r.ServeHTTP(recorder, req)
	return recorder
}
func TestSwapRegistryTenantIsolationAndRestart(t *testing.T) {
	dir := t.TempDir()
	registry, err := OpenSwapRegistry(dir, "https://example.test", &PhantomMarket{})
	if err != nil {
		t.Fatal(err)
	}
	a, b, c := sol.NewWallet(), sol.NewWallet(), sol.NewWallet()
	la := registerTestWallet(t, registry, "alice", a, 2_000_000)
	lb := registerTestWallet(t, registry, "alice", b, 3_000_000)
	lc := registerTestWallet(t, registry, "bob", c, 4_000_000)
	if _, err = registry.challenge("bob", la); err == nil {
		t.Fatal("wallet owner changed")
	}
	for _, tc := range []struct {
		owner, wallet string
		want          int
	}{{"alice", la.Wallet, 200}, {"alice", lb.Wallet, 200}, {"alice", lc.Wallet, 403}, {"bob", la.Wallet, 403}, {"", la.Wallet, 403}} {
		if got := registryHTTP(registry, "GET", "/wallets/"+tc.wallet+"/limits", tc.owner, nil).Code; got != tc.want {
			t.Fatalf("isolation %s %d", tc.owner, got)
		}
	}
	var wallets []SwapLimits
	if err = json.Unmarshal(registryHTTP(registry, "GET", "/wallets", "alice", nil).Body.Bytes(), &wallets); err != nil || len(wallets) != 2 {
		t.Fatal("owner wallet list", err, wallets)
	}
	sa := registry.wallets[la.Wallet].signer
	terms := SwapTerms{Wallet: la.Wallet, Input: USDC, Output: sol.NewWallet().PublicKey().String(), Pool: sol.NewWallet().PublicKey().String(), Amount: 1_000_000, Floor: 100}
	wire := make([]byte, 120)
	wire[0] = 1
	copy(wire[65:], "validated registry fixture")
	hash := hashBytes(wire)
	sa.prepared[hash] = preparedSwap{terms, PhantomOrder{Wire: wire, Height: 100, Minimum: 100}, time.Now().Add(time.Minute)}
	signed, err := sa.sign(context.Background(), hash)
	if err != nil {
		t.Fatal(err)
	}
	// A worker cannot reuse wallet A's prepared hash with another owner or wallet.
	for _, tc := range []struct{ owner, wallet string }{{"bob", la.Wallet}, {"alice", lb.Wallet}} {
		if registryHTTP(registry, "POST", "/wallets/"+tc.wallet+"/sign", tc.owner, map[string]string{"Hash": hash}).Code < 400 {
			t.Fatal("cross-wallet signing accepted")
		}
	}
	sa.journal.Records[0].State = "FAILED"
	if err = sa.save(); err != nil {
		t.Fatal(err)
	}
	la.DailyBuy = 1_000_000
	challenge, err := registry.challenge("alice", la)
	if err != nil {
		t.Fatal(err)
	}
	proof := EnrollmentProof{Wallet: la.Wallet, ID: challenge.ID, Signature: ed25519.Sign(ed25519.PrivateKey(a.PrivateKey), []byte(challenge.Message))}
	if _, err = registry.enroll("alice", proof); err != nil {
		t.Fatal(err)
	}
	if sa.check(terms, time.Now()) == nil {
		t.Fatal("limit edit reset spending")
	}
	otherTerms := terms
	otherTerms.Wallet = lb.Wallet
	if err = registry.wallets[lb.Wallet].signer.check(otherTerms, time.Now()); err != nil {
		t.Fatal("one wallet consumed another wallet allowance", err)
	}
	if err = registry.Close(); err != nil {
		t.Fatal(err)
	}
	registry, err = OpenSwapRegistry(dir, "https://example.test", &PhantomMarket{})
	if err != nil {
		t.Fatal(err)
	}
	defer registry.Close()
	restored := registry.wallets[la.Wallet].signer
	replay, err := restored.sign(context.Background(), hash)
	if err != nil || !bytes.Equal(replay, signed) {
		t.Fatal("restart lost idempotent signature", err)
	}
	if restored.check(terms, time.Now()) == nil || restored.limits.DailyBuy != 1_000_000 {
		t.Fatal("restart lost quota or policy")
	}
	raw, err := os.ReadFile(filepath.Join(dir, la.Wallet, "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(raw, []byte(a.PrivateKey.String())) {
		t.Fatal("plaintext private key persisted")
	}
	if _, err = OpenSwapRegistry(dir, "https://example.test", &PhantomMarket{}); err == nil {
		t.Fatal("concurrent registry accepted")
	}
}
func TestSwapRegistryRejectsInvalidEnrollment(t *testing.T) {
	r, err := OpenSwapRegistry(t.TempDir(), "https://example.test", &PhantomMarket{})
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	wallet := sol.NewWallet()
	limits := SwapLimits{Wallet: wallet.PublicKey().String(), MaxBuy: 1_000_000, DailyBuy: 2_000_000, SlippageBPS: 50, MaxTransactions: 10}
	c, err := r.challenge("alice", limits)
	if err != nil {
		t.Fatal(err)
	}
	proof := EnrollmentProof{Wallet: limits.Wallet, ID: c.ID, Signature: ed25519.Sign(ed25519.PrivateKey(wallet.PrivateKey), []byte(c.Message))}
	// A valid approval cannot register another account's key.
	proof.Ciphertext, _ = rsa.EncryptOAEP(sha256.New(), rand.Reader, &r.key.PublicKey, []byte(sol.NewWallet().PrivateKey.String()), []byte(c.ID))
	if _, err = r.enroll("alice", proof); err == nil {
		t.Fatal("wrong key accepted")
	}
	proof.Ciphertext, _ = rsa.EncryptOAEP(sha256.New(), rand.Reader, &r.key.PublicKey, []byte(wallet.PrivateKey.String()), []byte("wrong-label"))
	if _, err = r.enroll("alice", proof); err == nil {
		t.Fatal("wrong encryption context accepted")
	}
	expired := r.challenges[c.ID]
	expired.Expires = time.Now().Add(-time.Second)
	r.challenges[c.ID] = expired
	if _, err = r.enroll("alice", proof); err == nil {
		t.Fatal("expired approval accepted")
	}
	limits.SlippageBPS = 51
	if _, err = r.challenge("alice", limits); err == nil {
		t.Fatal("unsafe slippage accepted")
	}
	for _, path := range []string{"/withdraw", "/sign", "/export", "/wallets/unknown/export"} {
		if registryHTTP(r, "POST", path, "alice", nil).Code < 400 {
			t.Fatal("unexpected key operation", path)
		}
	}
}
func TestSwapRegistrySocketClientScopesRequests(t *testing.T) {
	r, err := OpenSwapRegistry(t.TempDir(), "https://example.test", &PhantomMarket{})
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	a := registerTestWallet(t, r, "alice", sol.NewWallet(), 2_000_000)
	dir, err := os.MkdirTemp("", "registry-socket-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	socket := filepath.Join(dir, "s.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	server := &http.Server{Handler: r}
	go server.Serve(listener)
	defer server.Close()
	root := NewSwapClient(socket, "")
	root.Multi = true
	ctx := context.Background()
	if err = root.Health(ctx); err != nil {
		t.Fatal(err)
	}
	alice := root.ForWallet("alice", a.Wallet)
	bob := root.ForWallet("bob", a.Wallet)
	if _, err = alice.Limits(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err = bob.Limits(ctx); err == nil {
		t.Fatal("client owner spoofed")
	}
	if root.Owner != "" || root.Wallet != "" {
		t.Fatal("shared client mutated")
	}
}
