package execution

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"time"
)

// SwapClient can reach only the Unix socket. It has no access to signer key files.
type SwapClient struct {
	client *http.Client
	Wallet string
}

func SwapClientFromEnv() (*SwapClient, error) {
	socket, wallet := os.Getenv("MOONARCH_SWAP_SIGNER_SOCKET"), os.Getenv("MOONARCH_SWAP_WALLET")
	if socket == "" && wallet == "" {
		return nil, nil
	}
	if !filepath.IsAbs(socket) || wallet == "" {
		return nil, errors.New("configure an absolute signer socket and wallet address")
	}
	return NewSwapClient(socket, wallet), nil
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
	err := c.call(ctx, "/limits", nil, &limits)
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
	err := c.call(ctx, "/prepare", t, &order)
	return order, err
}
func (c *SwapClient) SignSwap(ctx context.Context, unsigned []byte) ([]byte, error) {
	var signed []byte
	if err := c.call(ctx, "/sign", struct{ Hash string }{hashBytes(unsigned)}, &signed); err != nil {
		return nil, err
	}
	_, err := VerifyPhantomSignature(c.Wallet, unsigned, signed)
	return signed, err
}
