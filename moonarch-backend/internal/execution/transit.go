// The CLI can delegate signing to a version-pinned Ed25519 key in OpenBao.
// Development transports stay on loopback and never follow redirects.
package execution

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"regexp"
	"strings"
	"time"

	sol "github.com/gagliardetto/solana-go"
)

type TransitSigner struct {
	endpoint, tokenFile string
	version             int
	payer               sol.PublicKey
	client              *http.Client
}

var transitKeyName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$`)

func NewTransitSigner(address, name, tokenFile string, version int, payer sol.PublicKey) (*TransitSigner, error) {
	base, err := loopback(address)
	if err != nil || !transitKeyName.MatchString(name) || version <= 0 || tokenFile == "" || payer.IsZero() || !payer.IsOnCurve() {
		return nil, ErrPolicy
	}
	client := &http.Client{Timeout: time.Second, Transport: &http.Transport{Proxy: nil}, CheckRedirect: func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse }}
	return &TransitSigner{endpoint: base + "/v1/transit/sign/" + name, tokenFile: tokenFile, version: version, payer: payer, client: client}, nil
}

func (s *TransitSigner) PublicKey() sol.PublicKey { return s.payer }

func (s *TransitSigner) Sign(ctx context.Context, message []byte) ([]byte, error) {
	f, err := os.Open(s.tokenFile)
	if err != nil {
		return nil, errors.New("transit authentication file unavailable")
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 || info.Size() < 1 || info.Size() > 4096 {
		return nil, ErrPolicy
	}
	raw, err := io.ReadAll(io.LimitReader(f, 4097))
	if err != nil || len(raw) > 4096 {
		return nil, ErrPolicy
	}
	token := strings.TrimSpace(string(raw))
	if token == "" || strings.ContainsAny(token, "\r\n") {
		return nil, ErrPolicy
	}
	b, err := json.Marshal(struct {
		Input   []byte `json:"input"`
		Version int    `json:"key_version"`
	}{message, s.version})
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.endpoint, bytes.NewReader(b))
	if err != nil {
		return nil, ErrPolicy
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Vault-Token", token)
	resp, err := s.client.Do(req)
	if err != nil {
		return nil, errors.New("transit signer unavailable")
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("transit signer returned HTTP %d", resp.StatusCode)
	}
	var result struct{ Data struct{ Signature string } }
	if json.NewDecoder(io.LimitReader(resp.Body, 8192)).Decode(&result) != nil {
		return nil, ErrPolicy
	}
	scheme, version, ok := strings.Cut(result.Data.Signature, ":")
	ver, encoded, tail := strings.Cut(version, ":")
	if !ok || !tail || (scheme != "vault" && scheme != "bao") || ver != fmt.Sprintf("v%d", s.version) {
		return nil, ErrPolicy
	}
	sig, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil || !ed25519.Verify(s.payer[:], message, sig) {
		return nil, ErrPolicy
	}
	return sig, nil
}
