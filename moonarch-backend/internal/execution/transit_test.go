package execution

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	sol "github.com/gagliardetto/solana-go"
)

func TestTransitSignatureAndPermissions(t *testing.T) {
	pub, key, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	payer := sol.PublicKeyFromBytes(pub)
	message := []byte("private validator settlement")
	token := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(token, []byte("test-token"), 0600); err != nil {
		t.Fatal(err)
	}
	sig := base64.StdEncoding.EncodeToString(ed25519.Sign(key, message))
	wrong := base64.StdEncoding.EncodeToString(ed25519.Sign(key, []byte("other")))
	for _, tc := range []struct {
		response string
		valid    bool
	}{{"bao:v1:" + sig, true}, {"vault:v1:" + sig, true}, {"bao:v2:" + sig, false}, {"bao:v1:" + wrong, false}, {"bao:v1:***", false}} {
		t.Run(tc.response[:6], func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var request struct {
					Input      []byte
					KeyVersion int `json:"key_version"`
				}
				if r.Method != http.MethodPost || r.URL.Path != "/v1/transit/sign/test" || r.Header.Get("X-Vault-Token") != "test-token" || json.NewDecoder(r.Body).Decode(&request) != nil || string(request.Input) != string(message) || request.KeyVersion != 1 {
					t.Error("incorrect Transit request")
				}
				json.NewEncoder(w).Encode(map[string]any{"data": map[string]string{"signature": tc.response}})
			}))
			defer server.Close()
			signer, err := NewTransitSigner(server.URL, "test", token, 1, payer)
			if err != nil {
				t.Fatal(err)
			}
			_, err = signer.Sign(context.Background(), message)
			if (err == nil) != tc.valid {
				t.Fatal("unexpected signature result", err)
			}
		})
	}
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		http.Redirect(w, r, "/elsewhere", http.StatusTemporaryRedirect)
	}))
	defer server.Close()
	signer, err := NewTransitSigner(server.URL, "test", token, 1, payer)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := signer.Sign(context.Background(), message); err == nil || calls.Load() != 1 {
		t.Fatal("redirect followed or accepted")
	}
	ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()
	if _, err := signer.Sign(ctx, message); err == nil || calls.Load() != 1 {
		t.Fatal("expired request reached signer")
	}
	if err := os.Chmod(token, 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := signer.Sign(context.Background(), message); err == nil || calls.Load() != 1 {
		t.Fatal("unsafe credential accepted")
	}
	for _, ep := range []string{"http://192.0.2.1:8200", "http://localhost:8200", server.URL + "/other"} {
		if _, err := NewTransitSigner(ep, "test", token, 1, payer); err == nil {
			t.Fatal("invalid endpoint accepted")
		}
	}
	if _, err := NewTransitSigner(server.URL, "../keys", token, 1, payer); err == nil {
		t.Fatal("invalid key name accepted")
	}
}
