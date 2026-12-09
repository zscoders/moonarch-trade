package httpapi

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"net/http"

	"net/url"
	"os"
	"strings"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/gofiber/fiber/v3"
	"github.com/gorilla/securecookie"
	"golang.org/x/oauth2"
	"golang.org/x/oauth2/endpoints"
	"moonarch-backend/internal/workspace"
)

const (
	operatorCookie = "moonarch_operator"
	flowCookie     = "moonarch_google_flow"
	authPath       = "/api/auth/google"
	flowTTL        = 10 * time.Minute
	operatorTTL    = 8 * time.Hour
)

type operatorSessions interface {
	CreateOperatorSession(context.Context, string, string, string, time.Time, bool) error
	OperatorSession(context.Context, string) (workspace.Account, error)
	RevokeOperatorSession(context.Context, string) error
}

type GoogleAuth struct {
	sessions         operatorSessions
	oauth            *oauth2.Config
	verifier         *oidc.IDTokenVerifier
	flow             *securecookie.SecureCookie
	origin, probeKey string
}

func GoogleAuthFromEnv(store operatorSessions) (GoogleAuth, error) {
	auth := GoogleAuth{sessions: store, probeKey: os.Getenv("MOONARCH_PROBE_TOKEN")}
	id, secret := strings.TrimSpace(os.Getenv("GOOGLE_CLIENT_ID")), strings.TrimSpace(os.Getenv("GOOGLE_CLIENT_SECRET"))
	if id == "" && secret == "" {
		return auth, nil
	}
	if id == "" || secret == "" {
		return auth, errors.New("Google login requires GOOGLE_CLIENT_ID and GOOGLE_CLIENT_SECRET")
	}
	origin := os.Getenv("MOONARCH_PUBLIC_ORIGIN")
	u, err := url.Parse(origin)
	if err != nil || u.Hostname() == "" || u.User != nil || origin != u.Scheme+"://"+u.Host {
		return auth, errors.New("invalid MOONARCH_PUBLIC_ORIGIN")
	}
	loopback := u.Hostname() == "localhost" || u.Hostname() == "127.0.0.1" || u.Hostname() == "::1"
	if u.Scheme != "https" && !(u.Scheme == "http" && loopback) {
		return auth, errors.New("MOONARCH_PUBLIC_ORIGIN must be HTTPS or loopback HTTP")
	}
	auth.origin = origin
	auth.oauth = &oauth2.Config{ClientID: id, ClientSecret: secret, RedirectURL: origin + authPath + "/callback", Endpoint: endpoints.Google, Scopes: []string{oidc.ScopeOpenID, "email"}}
	client := &http.Client{Timeout: 5 * time.Second}
	keys := oidc.NewRemoteKeySet(oidc.ClientContext(context.Background(), client), "https://www.googleapis.com/oauth2/v3/certs")
	auth.verifier = oidc.NewVerifier("https://accounts.google.com", keys, &oidc.Config{ClientID: id, SupportedSigningAlgs: []string{oidc.RS256}})
	key := sha256.Sum256([]byte("moonarch/google/flow/v1\x00" + secret))
	auth.flow = securecookie.New(key[:], nil).MaxAge(int(flowTTL.Seconds()))
	auth.flow.SetSerializer(securecookie.JSONEncoder{})
	return auth, nil
}

type loginFlow struct{ State, Nonce, Verifier, Next string }

func returnPath(raw string) string {
	u, err := url.ParseRequestURI(raw)
	if err != nil || len(raw) > 512 || u.IsAbs() || u.Host != "" || !strings.HasPrefix(raw, "/") ||
		strings.HasPrefix(u.Path, "//") || strings.ContainsAny(u.Path, "\\\r\n") {
		return "/auto-trade"
	}
	return raw
}

func (a GoogleAuth) cookie(c fiber.Ctx, name, value, path string, age time.Duration) {
	c.Cookie(&fiber.Cookie{Name: name, Value: value, Path: path, MaxAge: int(age.Seconds()), HTTPOnly: true, Secure: strings.HasPrefix(a.origin, "https://"), SameSite: "Lax"})
}

func redirectTo(c fiber.Ctx, target string) error {
	c.Set("Location", target)
	return c.Status(http.StatusSeeOther).Send(nil)
}

func (a GoogleAuth) start(c fiber.Ctx) error {
	if a.oauth == nil {
		return redirectTo(c, "/login?error=unconfigured")
	}
	f := loginFlow{State: oauth2.GenerateVerifier(), Nonce: oauth2.GenerateVerifier(), Verifier: oauth2.GenerateVerifier(), Next: returnPath(c.Query("next"))}
	value, err := a.flow.Encode(flowCookie, f)
	if err != nil {
		return unavailable(c)
	}
	a.cookie(c, flowCookie, value, authPath, flowTTL)
	return redirectTo(c, a.oauth.AuthCodeURL(f.State, oidc.Nonce(f.Nonce), oauth2.S256ChallengeOption(f.Verifier), oauth2.SetAuthURLParam("prompt", "select_account")))
}

func (a GoogleAuth) callback(c fiber.Ctx) error {
	c.Set("Referrer-Policy", "no-referrer")
	if a.oauth == nil {
		return redirectTo(c, "/login?error=unconfigured")
	}
	var f loginFlow
	err := a.flow.Decode(flowCookie, c.Cookies(flowCookie), &f)
	a.cookie(c, flowCookie, "", authPath, -time.Second)
	if err != nil || subtle.ConstantTimeCompare([]byte(f.State), []byte(c.Query("state"))) != 1 {
		return redirectTo(c, "/login?error=expired")
	}
	if c.Query("error") == "access_denied" {
		return redirectTo(c, "/login?error=cancelled")
	}
	if c.Query("error") != "" || c.Query("code") == "" {
		return redirectTo(c, "/login?error=failed")
	}
	ctx, cancel := context.WithTimeout(c.Context(), 5*time.Second)
	defer cancel()
	tokens, err := a.oauth.Exchange(ctx, c.Query("code"), oauth2.VerifierOption(f.Verifier))
	if err != nil {
		return redirectTo(c, "/login?error=failed")
	}
	raw, _ := tokens.Extra("id_token").(string)
	id, err := a.verifier.Verify(ctx, raw)
	if err != nil || id.Nonce != f.Nonce || id.Subject == "" {
		return redirectTo(c, "/login?error=failed")
	}
	var claims struct {
		Email           string `json:"email"`
		Verified        bool   `json:"email_verified"`
		HostedDomain    string `json:"hd"`
		AuthorizedParty string `json:"azp"`
	}
	if id.Claims(&claims) != nil || (claims.AuthorizedParty != "" && claims.AuthorizedParty != a.oauth.ClientID) {
		return redirectTo(c, "/login?error=failed")
	}
	// For other email providers Google cannot attest to current ownership of the address.
	email := strings.ToLower(claims.Email)
	if !claims.Verified || email == "" {
		return redirectTo(c, "/login?error=denied")
	}
	session := oauth2.GenerateVerifier()
	authoritativeEmail := claims.HostedDomain != "" || strings.HasSuffix(email, "@gmail.com")
	err = a.sessions.CreateOperatorSession(ctx, session, id.Subject, email, time.Now().Add(operatorTTL), authoritativeEmail)
	if err != nil {
		return redirectTo(c, "/login?error=unavailable")
	}
	a.cookie(c, operatorCookie, session, "/", operatorTTL)
	return redirectTo(c, f.Next)
}

func (a GoogleAuth) account(ctx context.Context, token string) (workspace.Account, error) {
	if a.oauth == nil || len(token) != 43 {
		return workspace.Account{}, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	return a.sessions.OperatorSession(ctx, token)
}

func (a GoogleAuth) session(c fiber.Ctx) error {
	account, err := a.account(c.Context(), c.Cookies(operatorCookie))
	if err != nil {
		return unavailable(c)
	}
	status := fiber.Map{"configured": a.oauth != nil, "authenticated": account.Subject != ""}
	if a.oauth != nil {
		status["loginURL"] = a.origin + authPath
	}
	if account.Subject != "" {
		status["email"] = account.Email
		status["operator"] = account.Operator
	}
	return c.JSON(status)
}

func (a GoogleAuth) logout(c fiber.Ctx) error {
	if a.oauth == nil || c.Get("Origin") != a.origin {
		return c.SendStatus(403)
	}
	ctx, cancel := context.WithTimeout(c.Context(), 2*time.Second)
	defer cancel()
	if err := a.sessions.RevokeOperatorSession(ctx, c.Cookies(operatorCookie)); err != nil {
		return unavailable(c)
	}
	a.cookie(c, operatorCookie, "", "/", -time.Second)
	a.cookie(c, flowCookie, "", authPath, -time.Second)
	return redirectTo(c, "/login")
}

func (a GoogleAuth) requireSession(c fiber.Ctx) error {
	if c.Method() == "GET" && tokenOK(c.Get("X-Moonarch-Probe"), a.probeKey) {
		switch c.Path() {
		case "/v1/engine/health", "/v1/auto-trade/session", "/v1/portfolio/summary":
			return c.Next()
		}
	}
	token := c.Cookies(operatorCookie)
	if c.Path() == "/v1/ws" {
		for _, item := range strings.Split(c.Get("Sec-WebSocket-Protocol"), ",") {
			if s, found := strings.CutPrefix(strings.TrimSpace(item), "session."); found {
				token = s
			}
		}
	}
	account, err := a.account(c.Context(), token)
	if err != nil {
		return unavailable(c)
	}
	if account.Subject == "" {
		return c.Status(401).JSON(fiber.Map{"code": "LOGIN_REQUIRED"})
	}
	if !account.Operator && c.Path() != "/v1/wallet" && c.Path() != "/v1/wallet/balances" {
		return c.SendStatus(403)
	}
	c.Locals("account", account)
	c.Locals(operatorCookie, token)
	return c.Next()
}
