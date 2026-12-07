// Package execution implements the Phase 5 unsigned Shadow adapter and the local-only signer.
package execution

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"time"

	sol "github.com/gagliardetto/solana-go"
)

const USDC = "EPjFWdd5AufqSSqeM2qN1xzybapC8G4wEGGkZwyTDt1v"
const WSOL = "So11111111111111111111111111111111111111112"
const Version = "local-jupiter-v6-token-swap/1"

var ErrPolicy = errors.New("transaction outside approved policy")
var ErrUnavailable = errors.New("provider unavailable")
var errNoOrder = errors.New("NO_ASSEMBLED_ORDER")
var ErrPending = errors.New("awaiting finalized evidence")

type Order struct {
	Router, RequestID, Taker, InputMint, OutputMint, InAmount, OutAmount, OtherAmountThreshold, SwapMode, Transaction string
	SlippageBps                                                                                                       int
	LastValidBlockHeight                                                                                              uint64
	ErrorCode                                                                                                         int
	RoutePlan                                                                                                         []struct {
		SwapInfo struct{ AmmKey, InputMint, OutputMint string }
	}
}
type transport struct {
	client    *http.Client
	base, key string
}

func newHTTP() *http.Client {
	return &http.Client{Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}
func (t transport) call(ctx context.Context, method, path string, body any, dest any) error {
	var payload []byte
	var err error
	if body != nil {
		payload, err = json.Marshal(body)
		if err != nil {
			return err
		}
	}
	req, err := http.NewRequestWithContext(ctx, method, t.base+path, bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if t.key != "" {
		req.Header.Set("x-api-key", t.key)
	}
	resp, err := t.client.Do(req)
	if err != nil {
		return ErrUnavailable
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return fmt.Errorf("%w (HTTP %d)", ErrUnavailable, resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil || len(raw) >= 1<<20 || json.Unmarshal(raw, dest) != nil {
		return ErrUnavailable
	}
	return nil
}
func (t transport) order(ctx context.Context, payer, in, out string, amount int64) (Order, error) {
	var o Order
	args := url.Values{"inputMint": {in}, "outputMint": {out}, "amount": {strconv.FormatInt(amount, 10)}, "taker": {payer}, "slippageBps": {"50"}}
	err := t.call(ctx, "GET", "/swap/v2/order?"+args.Encode(), nil, &o)
	if err != nil {
		return o, err
	}
	if o.ErrorCode != 0 || o.Transaction == "" {
		return o, errNoOrder
	}
	estimate, err := strconv.ParseInt(o.OutAmount, 10, 64)
	min, err2 := strconv.ParseInt(o.OtherAmountThreshold, 10, 64)
	if err != nil || err2 != nil || min <= 0 || estimate < min || o.InputMint != in || o.OutputMint != out || o.InAmount != args.Get("amount") || o.SwapMode != "ExactIn" || o.RequestID == "" || len(o.RequestID) > 200 || o.Taker != payer || len(o.RoutePlan) == 0 || o.SlippageBps < 0 || o.SlippageBps > 100 || o.LastValidBlockHeight == 0 {
		return o, ErrPolicy
	}
	return o, nil
}
func decode(wire string) (*sol.Transaction, []byte, error) {
	raw, err := base64.StdEncoding.DecodeString(wire)
	if err != nil || len(raw) < 70 || len(raw) > 1232 || raw[0] != 1 {
		return nil, nil, ErrPolicy
	}
	if raw[65]&0x80 != 0 && raw[65] != 0x80 {
		return nil, nil, ErrPolicy
	}
	tx, err := sol.TransactionFromBytes(raw)
	if err != nil {
		return nil, nil, ErrPolicy
	}
	m := &tx.Message
	if len(tx.Signatures) != 1 || !tx.Signatures[0].IsZero() || len(m.AccountKeys) == 0 || m.Header.NumRequiredSignatures != 1 || m.Header.NumReadonlySignedAccounts != 0 || int(m.Header.NumReadonlyUnsignedAccounts) > len(m.AccountKeys)-1 || m.RecentBlockhash.IsZero() {
		return nil, nil, ErrPolicy
	}
	canonical, err := tx.MarshalBinary()
	if err != nil || !bytes.Equal(canonical, raw) {
		return nil, nil, ErrPolicy
	}
	return tx, raw, nil
}

type Preview struct {
	Status  string `json:"status"`
	Reason  string `json:"reason"`
	Request string `json:"requestId"`
	Hash    string `json:"messageHash"`
	Minimum string `json:"minimumOut"`
	Format  string `json:"version"`
}

// PreviewShadow cannot submit or access a private key.
func PreviewShadow(ctx context.Context, apiKey, address string) Preview {
	t := transport{newHTTP(), "https://api.jup.ag", apiKey}
	o, err := t.order(ctx, address, USDC, WSOL, 1_000_000)
	if errors.Is(err, errNoOrder) {
		reason := "ORDER_UNAVAILABLE"
		if o.ErrorCode == 1 && (o.Router == "metis" || o.Router == "dflow" || o.Router == "okx" || o.Router == "jupiterz") {
			reason = "ORDER_INSUFFICIENT_FUNDS"
		}
		return buildPreview(ctx, t, address, o, reason)
	}
	if err != nil {
		return Preview{Status: "BLOCKED", Reason: err.Error()}
	}
	tx, raw, err := decode(o.Transaction)
	if err != nil || tx.Message.AccountKeys[0].String() != address {
		return Preview{Status: "BLOCKED", Reason: "MESSAGE_OR_PAYER_MISMATCH"}
	}
	version := "legacy"
	if tx.Message.IsVersioned() {
		version = "v0"
	}
	return Preview{Status: "UNSIGNED", Reason: "NO_APPROVED_MAINNET_SIGNING_POLICY", Request: o.RequestID, Hash: hashBytes(raw[65:]), Minimum: o.OtherAmountThreshold, Format: version}
}

type localProvider struct{ jupiter, rpc transport }

func loopback(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil || u.User != nil || u.Scheme != "http" || u.Port() == "" || u.RawQuery != "" || u.Fragment != "" || u.Path != "" || net.ParseIP(u.Hostname()) == nil || !net.ParseIP(u.Hostname()).IsLoopback() {
		return "", errors.New("local endpoints require literal loopback IP and port")
	}
	return raw, nil
}
func newLocalProvider(jup, rpc string) (localProvider, error) {
	j, err := loopback(jup)
	if err != nil {
		return localProvider{}, err
	}
	r, err := loopback(rpc)
	if err != nil {
		return localProvider{}, err
	}
	client := newHTTP()
	client.Transport = &http.Transport{Proxy: nil}
	return localProvider{transport{client, j, ""}, transport{client, r, ""}}, nil
}
func (p localProvider) rpcCall(ctx context.Context, method string, params []any, dst any) error {
	var v struct {
		ID     int
		Result json.RawMessage
		Error  json.RawMessage
	}
	if params == nil {
		params = []any{}
	}
	err := p.rpc.call(ctx, "POST", "", map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": params}, &v)
	if err != nil {
		return err
	}
	if v.ID != 1 || len(v.Error) > 0 && string(v.Error) != "null" || len(v.Result) == 0 {
		return ErrUnavailable
	}
	if string(v.Result) == "null" {
		return ErrPending
	}
	return json.Unmarshal(v.Result, dst)
}
