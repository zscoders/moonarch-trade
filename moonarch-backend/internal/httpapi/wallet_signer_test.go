package httpapi

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	sol "github.com/gagliardetto/solana-go"
	"github.com/google/uuid"
	_ "github.com/jackc/pgx/v5/stdlib"
	"moonarch-backend/internal/execution"
	"moonarch-backend/internal/paper"
	"moonarch-backend/internal/workspace"
)

func TestWalletEnrollmentAccountBoundary(t *testing.T) {
	dsn := os.Getenv("MOONARCH_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("set MOONARCH_TEST_DATABASE_URL for integration tests")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	root, err := sql.Open("pgx", dsn)
	check(err)
	defer root.Close()
	schema := "wallet_api_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	_, err = root.ExecContext(ctx, "CREATE SCHEMA "+schema)
	check(err)
	defer root.Exec("DROP SCHEMA " + schema + " CASCADE")
	parsed, err := url.Parse(dsn)
	check(err)
	query := parsed.Query()
	query.Set("search_path", schema)
	parsed.RawQuery = query.Encode()
	db, err := sql.Open("pgx", parsed.String())
	check(err)
	defer db.Close()
	check(workspace.Migrate(ctx, db))
	store := workspace.Store{DB: db}
	for _, owner := range []string{"alice", "bob"} {
		check(store.CreateOperatorSession(ctx, "login-"+owner, owner, owner+"@example.test", time.Now().Add(time.Hour), false))
	}
	sessions := &testSessions{subject: "alice", token: strings.Repeat("s", 43), email: "alice@example.test", expires: time.Now().Add(time.Hour)}
	auth := configuredAuth(t, sessions)
	registry, err := execution.OpenSwapRegistry(t.TempDir(), auth.origin, &execution.PhantomMarket{})
	check(err)
	defer registry.Close()
	dir, err := os.MkdirTemp("", "wallet-api-")
	check(err)
	defer os.RemoveAll(dir)
	socket := filepath.Join(dir, "s.sock")
	listener, err := net.Listen("unix", socket)
	check(err)
	server := &http.Server{Handler: registry}
	go server.Serve(listener)
	defer server.Close()
	t.Setenv("MOONARCH_SWAP_SIGNER_SOCKET", socket)
	t.Setenv("MOONARCH_SIGNER_MULTI", "true")
	t.Setenv("MOONARCH_SWAP_WALLET", "")
	control := strings.Repeat("c", 32)
	app := New(store, control, auth)
	wallet := sol.NewWallet()
	address := wallet.PublicKey().String()
	login := func(owner string) string {
		t.Helper()
		c, e := store.Challenge(ctx, owner, auth.origin, address)
		check(e)
		token, e := store.Login(ctx, owner, auth.origin, c.ID, ed25519.Sign(ed25519.PrivateKey(wallet.PrivateKey), []byte(c.Message)))
		check(e)
		return token
	}
	aliceToken, bobToken := login("alice"), login("bob")
	call := func(method, owner, token string, payload any, want int) []byte {
		t.Helper()
		sessions.subject = owner
		sessions.email = owner + "@example.test"
		raw, _ := json.Marshal(payload)
		req := httptest.NewRequest(method, "/v1/wallet?mode=PAPER", bytes.NewReader(raw))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Moonarch-Control", control)
		req.Header.Set("X-Wallet-Origin", auth.origin)
		req.Header.Set("X-Wallet-Session", token)
		req.AddCookie(&http.Cookie{Name: operatorCookie, Value: sessions.token})
		response, e := app.Test(req)
		check(e)
		defer response.Body.Close()
		var body bytes.Buffer
		_, e = body.ReadFrom(response.Body)
		check(e)
		if response.StatusCode != want {
			t.Fatalf("%s %s got %d want %d: %s", method, owner, response.StatusCode, want, body.String())
		}
		return body.Bytes()
	}
	limits := execution.SwapLimits{Wallet: address, MaxBuy: 1_000_000, DailyBuy: 2_000_000, SlippageBPS: 25, MaxTransactions: 10}
	challengeBody := map[string]any{"action": "signer-challenge", "mode": "PAPER", "address": address, "limits": limits, "owner": "bob"}
	call("POST", "bob", aliceToken, challengeBody, 401)
	var challenge execution.EnrollmentChallenge
	check(json.Unmarshal(call("POST", "alice", aliceToken, challengeBody, 200), &challenge))
	public, err := x509.ParsePKIXPublicKey(challenge.PublicKey)
	check(err)
	ciphertext, err := rsa.EncryptOAEP(sha256.New(), rand.Reader, public.(*rsa.PublicKey), []byte(wallet.PrivateKey.String()), []byte(challenge.ID))
	check(err)
	proof := map[string]any{"action": "signer-enroll", "mode": "PAPER", "address": address, "id": challenge.ID, "ciphertext": ciphertext, "signature": base64.StdEncoding.EncodeToString(ed25519.Sign(ed25519.PrivateKey(wallet.PrivateKey), []byte(challenge.Message)))}
	call("POST", "bob", bobToken, proof, 422)
	call("POST", "alice", aliceToken, proof, 200)
	// A signed-in account cannot change ownership even with a valid Phantom login.
	call("POST", "bob", bobToken, challengeBody, 422)
	start := map[string]any{"action": "start-autonomous", "mode": "PAPER", "address": address, "plan": workspace.WalletTradePlan{Strategy: paper.Policy, Budget: 2_000_000}}
	call("POST", "bob", bobToken, start, 503)
	call("POST", "alice", aliceToken, start, 200)
	var info struct {
		Wallets []managedWallet `json:"managedWallets"`
	}
	check(json.Unmarshal(call("GET", "alice", "", nil, 200), &info))
	if len(info.Wallets) != 1 || !info.Wallets[0].Plan.Enabled {
		t.Fatal("own wallet missing without Phantom login")
	}
	check(json.Unmarshal(call("GET", "bob", "", nil, 200), &info))
	if len(info.Wallets) != 0 {
		t.Fatal("wallet leaked to another account")
	}
	stop := map[string]any{"action": "stop-managed-wallet", "mode": "PAPER", "address": address}
	call("POST", "bob", "", stop, 404)
	plan, err := store.WalletTradePlan(ctx, "alice", address)
	check(err)
	if !plan.Enabled {
		t.Fatal("other owner stopped bot")
	}
	call("POST", "alice", "", stop, 200)
}
