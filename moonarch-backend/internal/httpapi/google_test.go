package httpapi

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/go-jose/go-jose/v4"
	"golang.org/x/oauth2"
	"moonarch-backend/internal/workspace"
)

type testSessions struct {
	token, subject, email string
	enrolledSubject       string
	expires               time.Time
}

func (s *testSessions) CreateOperatorSession(_ context.Context, token, subject, email string, expires time.Time, enrollLocal bool) error {
	if enrollLocal && s.enrolledSubject != "" && s.enrolledSubject != subject {
		return workspace.ErrLocalOperatorMismatch
	}
	if enrollLocal {
		s.enrolledSubject = subject
	}
	s.token, s.subject, s.email, s.expires = token, subject, email, expires
	return nil
}
func (s *testSessions) OperatorSession(_ context.Context, token, email string) (string, error) {
	if s.token == token && (email == s.email || (email == "" && s.enrolledSubject == s.subject)) && time.Now().Before(s.expires) {
		return s.email, nil
	}
	return "", nil
}
func (s *testSessions) RevokeOperatorSession(_ context.Context, token string) error {
	if s.token == token {
		s.token = ""
	}
	return nil
}

func configuredAuth(t *testing.T, s *testSessions) GoogleAuth {
	t.Helper()
	t.Setenv("GOOGLE_CLIENT_ID", "test-client")
	t.Setenv("GOOGLE_CLIENT_SECRET", "test-only-client-secret")
	t.Setenv("MOONARCH_GOOGLE_OPERATOR_EMAIL", "operator@gmail.com")
	t.Setenv("MOONARCH_PUBLIC_ORIGIN", "https://terminal.example")
	a, err := GoogleAuthFromEnv(s)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func TestGoogleLogin(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: key}, nil)
	if err != nil {
		t.Fatal(err)
	}
	s := &testSessions{}
	a := configuredAuth(t, s)
	a.verifier = oidc.NewVerifier("https://accounts.google.com", &oidc.StaticKeySet{PublicKeys: []crypto.PublicKey{&key.PublicKey}}, &oidc.Config{ClientID: a.oauth.ClientID})
	var nonce, challenge string
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.FormValue("redirect_uri") != a.oauth.RedirectURL || oauth2.S256ChallengeFromVerifier(r.FormValue("code_verifier")) != challenge {
			http.Error(w, "bad exchange", 400)
			return
		}
		claims := map[string]any{"iss": "https://accounts.google.com", "aud": a.oauth.ClientID, "sub": "google-user-123", "nonce": nonce, "exp": time.Now().Add(time.Hour).Unix(), "email": a.email, "email_verified": true}
		switch r.FormValue("code") {
		case "unverified":
			claims["email_verified"] = false
		case "other-user":
			claims["email"] = "other@gmail.com"
		case "bad-nonce":
			claims["nonce"] = "different"
		case "bad-audience":
			claims["aud"] = "different"
		case "expired":
			claims["exp"] = time.Now().Add(-time.Hour).Unix()
		}
		raw, _ := json.Marshal(claims)
		signed, err := signer.Sign(raw)
		if err != nil {
			t.Error(err)
			return
		}
		token, _ := signed.CompactSerialize()
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]string{"access_token": "fixture", "token_type": "Bearer", "id_token": token})
	}))
	defer provider.Close()
	a.oauth.Endpoint.TokenURL = provider.URL
	app := New(workspace.Store{}, "", a)
	call := func(method, path, origin string, cookies ...*http.Cookie) *http.Response {
		t.Helper()
		r := httptest.NewRequest(method, path, nil)
		r.Header.Set("Origin", origin)
		for _, c := range cookies {
			r.AddCookie(c)
		}
		res, err := app.Test(r)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { res.Body.Close() })
		return res
	}
	for _, tc := range []struct{ code, location string }{
		{"unverified", "/login?error=denied"}, {"other-user", "/login?error=denied"}, {"bad-nonce", "/login?error=failed"}, {"bad-audience", "/login?error=failed"}, {"expired", "/login?error=failed"}, {"ok", "/wallet?mode=SHADOW"},
	} {
		start := call("GET", "/v1/auth/google?next=%2Fwallet%3Fmode%3DSHADOW", "")
		loc, err := url.Parse(start.Header.Get("Location"))
		if err != nil {
			t.Fatal(err)
		}
		q := loc.Query()
		nonce, challenge = q.Get("nonce"), q.Get("code_challenge")
		if start.StatusCode != 303 || loc.Host != "accounts.google.com" || q.Get("code_challenge_method") != "S256" || nonce == "" || challenge == "" || q.Get("state") == "" {
			t.Fatal("invalid Google redirect")
		}
		flow := start.Cookies()[0]
		if !flow.HttpOnly || !flow.Secure || flow.SameSite != http.SameSiteLaxMode || flow.Path != authPath {
			t.Fatal("flow cookie attributes")
		}
		callback := "/v1/auth/google/callback?code=" + tc.code + "&state="
		if call("GET", callback+"wrong", "", flow).Header.Get("Location") != "/login?error=expired" {
			t.Fatal("state check")
		}
		if call("GET", callback+q.Get("state"), "").Header.Get("Location") != "/login?error=expired" {
			t.Fatal("browser binding")
		}
		res := call("GET", callback+q.Get("state"), "", flow)
		if res.StatusCode != 303 || res.Header.Get("Location") != tc.location {
			t.Fatalf("%s: %d %s", tc.code, res.StatusCode, res.Header.Get("Location"))
		}
		if tc.code != "ok" {
			if s.token != "" {
				t.Fatal("unexpected session")
			}
			continue
		}
		var session *http.Cookie
		for _, c := range res.Cookies() {
			if c.Name == operatorCookie {
				session = c
			}
		}
		if session == nil || !session.HttpOnly || !session.Secure || session.Path != "/" || s.subject != "google-user-123" {
			t.Fatal("missing operator session")
		}
		if call("GET", "/v1/auto-trade/session?mode=unknown", "", session).StatusCode != 400 {
			t.Fatal("valid session denied")
		}
		if call("POST", "/v1/auth/logout", "https://other.example", session).StatusCode != 403 {
			t.Fatal("cross-origin logout")
		}
		if call("POST", "/v1/auth/logout", a.origin, session).StatusCode != 303 || call("GET", "/v1/auto-trade/session?mode=unknown", "", session).StatusCode != 401 {
			t.Fatal("logout did not revoke session")
		}
	}
}

func TestMissingGoogleCredentialsLockWorkspace(t *testing.T) {
	app := New(workspace.Store{}, "", GoogleAuth{})
	for _, path := range []string{"/v1/screener", "/v1/ws", "/v1/wallet", "/v1/portfolio/summary", "/v1/ai/integration"} {
		r, err := app.Test(httptest.NewRequest("GET", path, nil))
		if err != nil {
			t.Fatal(err)
		}
		r.Body.Close()
		if r.StatusCode != 401 {
			t.Errorf("%s: %d", path, r.StatusCode)
		}
	}
	for _, bad := range []string{"https://example.com", "//example.com", "/%5Cexample.com", strings.Repeat("x", 520)} {
		if returnPath(bad) != "/auto-trade" {
			t.Error("unsafe return path")
		}
	}
}

func TestGoogleLocalEnrollmentRequiresLoopbackAndOptIn(t *testing.T) {
	s := &testSessions{}
	configuredAuth(t, s)
	t.Setenv("MOONARCH_GOOGLE_OPERATOR_EMAIL", "")
	for _, tc := range []struct {
		origin, enrollment string
		allowed            bool
	}{
		{"https://terminal.example", "true", false},
		{"http://localhost:3100", "false", false},
		{"http://localhost:3100", "true", true},
	} {
		t.Setenv("MOONARCH_PUBLIC_ORIGIN", tc.origin)
		t.Setenv("MOONARCH_GOOGLE_LOCAL_ENROLLMENT", tc.enrollment)
		a, err := GoogleAuthFromEnv(s)
		if (err == nil && a.oauth != nil) != tc.allowed {
			t.Fatalf("origin %s enrollment %s: %v", tc.origin, tc.enrollment, err)
		}
	}
}
