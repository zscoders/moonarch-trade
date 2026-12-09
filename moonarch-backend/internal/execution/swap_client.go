package execution

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"time"
)

// SwapClient can reach only the Unix socket. It has no access to signer key files.
type SwapClient struct {
	client *http.Client
	Wallet string
	Owner  string
	Multi  bool
}

func SwapClientFromEnv() (*SwapClient, error) {
	socket, wallet := os.Getenv("MOONARCH_SWAP_SIGNER_SOCKET"), os.Getenv("MOONARCH_SWAP_WALLET")
	multi := os.Getenv("MOONARCH_SIGNER_MULTI") == "true"
	if socket == "" && wallet == "" && !multi {
		return nil, nil
	}
	if !filepath.IsAbs(socket) || (!multi && wallet == "") {
		return nil, errors.New("configure an absolute signer socket and wallet address")
	}
	client := NewSwapClient(socket, wallet)
	client.Multi = multi
	return client, nil
}

func NewSwapClient(socket, wallet string) *SwapClient {
	return &SwapClient{Wallet: wallet, client: &http.Client{
		Timeout: 20 * time.Second,
		Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", socket)
		}},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

func (c *SwapClient) call(ctx context.Context, path string, input, output any) error {
	method := "GET"
	var body io.Reader
	if input != nil {
		raw, err := json.Marshal(input)
		if err != nil {
			return err
		}
		body = bytes.NewReader(raw)
		method = "POST"
	}
	req, err := http.NewRequestWithContext(ctx, method, "http://signer"+path, body)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Signer-Owner", c.Owner)
	resp, err := c.client.Do(req)
	if err != nil {
		return errors.New("isolated signer unavailable")
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return ErrPolicy
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 8192)).Decode(output)
}
func (c *SwapClient) Limits(ctx context.Context) (SwapLimits, error) {
	var limits SwapLimits
	err := c.call(ctx, c.walletPath("/limits"), nil, &limits)
	if err == nil && limits.Wallet != c.Wallet {
		err = ErrPolicy
	}
	return limits, err
}
func (c *SwapClient) Prepare(ctx context.Context, t SwapTerms) (PhantomOrder, error) {
	var order PhantomOrder
	if t.Wallet != c.Wallet {
		return order, ErrPolicy
	}
	err := c.call(ctx, c.walletPath("/prepare"), t, &order)
	return order, err
}
func (c *SwapClient) SignSwap(ctx context.Context, unsigned []byte) ([]byte, error) {
	var signed []byte
	if err := c.call(ctx, c.walletPath("/sign"), struct{ Hash string }{hashBytes(unsigned)}, &signed); err != nil {
		return nil, err
	}
	_, err := VerifyPhantomSignature(c.Wallet, unsigned, signed)
	return signed, err
}

// ForWallet creates a request-scoped client without mutating shared credentials.
func (c *SwapClient) ForWallet(owner, wallet string) *SwapClient {
	if c == nil || owner == "" || wallet == "" || (!c.Multi && c.Wallet != wallet) {
		return nil
	}
	scoped := *c
	scoped.Owner = owner
	scoped.Wallet = wallet
	return &scoped
}
func (c *SwapClient) walletPath(path string) string {
	if c.Multi {
		return "/wallets/" + url.PathEscape(c.Wallet) + path
	}
	return path
}
func (c *SwapClient) Health(ctx context.Context) error {
	if !c.Multi {
		_, err := c.Limits(ctx)
		return err
	}
	var result struct {
		MultiWallet bool `json:"multiWallet"`
	}
	err := c.call(ctx, "/health", nil, &result)
	if err == nil && !result.MultiWallet {
		return ErrPolicy
	}
	return err
}
func (c *SwapClient) Wallets(ctx context.Context, owner string) ([]SwapLimits, error) {
	var result []SwapLimits
	if !c.Multi {
		return result, nil
	}
	scoped := *c
	scoped.Owner = owner
	err := scoped.call(ctx, "/wallets", nil, &result)
	return result, err
}
func (c *SwapClient) EnrollmentChallenge(ctx context.Context, owner string, limits SwapLimits) (EnrollmentChallenge, error) {
	var result EnrollmentChallenge
	if !c.Multi {
		return result, ErrPolicy
	}
	scoped := *c
	scoped.Owner = owner
	err := scoped.call(ctx, "/enrollment/challenge", EnrollmentRequest{limits}, &result)
	return result, err
}
func (c *SwapClient) Enroll(ctx context.Context, owner string, proof EnrollmentProof) (SwapLimits, error) {
	var result SwapLimits
	if !c.Multi {
		return result, ErrPolicy
	}
	scoped := *c
	scoped.Owner = owner
	err := scoped.call(ctx, "/enrollment/complete", proof, &result)
	return result, err
}
