package execution

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	sol "github.com/gagliardetto/solana-go"
	"golang.org/x/sys/unix"
)

// Keys and journals live only in the signer volume. The worker receives no key
// export or arbitrary signing endpoint. Each wallet has an immutable account owner.
type SwapRegistry struct {
	mu                sync.Mutex
	directory, origin string
	key               *rsa.PrivateKey
	public            []byte
	lock              *os.File
	venue             *PhantomMarket
	wallets           map[string]*registeredSigner
	challenges        map[string]enrollmentChallenge
}
type registeredSigner struct {
	config signerConfig
	signer *SwapSigner
}
type signerConfig struct {
	Owner      string     `json:"owner"`
	Limits     SwapLimits `json:"limits"`
	Ciphertext []byte     `json:"ciphertext"`
	KeyID      string     `json:"keyId"`
}
type EnrollmentRequest struct {
	Limits SwapLimits `json:"limits"`
}
type EnrollmentChallenge struct {
	ID        string    `json:"id"`
	Message   string    `json:"message"`
	PublicKey []byte    `json:"publicKey"`
	Expires   time.Time `json:"expiresAt"`
	NeedsKey  bool      `json:"needsKey"`
}
type enrollmentChallenge struct {
	EnrollmentChallenge
	Owner  string
	Limits SwapLimits
}
type EnrollmentProof struct {
	Wallet     string `json:"wallet"`
	ID         string `json:"id"`
	Signature  []byte `json:"signature"`
	Ciphertext []byte `json:"ciphertext"`
}

func OpenSwapRegistry(directory, origin string, venue *PhantomMarket) (_ *SwapRegistry, err error) {
	if !filepath.IsAbs(directory) || origin == "" || venue == nil {
		return nil, ErrPolicy
	}
	if err = os.MkdirAll(directory, 0700); err != nil {
		return nil, err
	}
	lock, err := os.OpenFile(filepath.Join(directory, "registry.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err = unix.Flock(int(lock.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		lock.Close()
		return nil, errors.New("signer registry already in use")
	}
	r := &SwapRegistry{directory: directory, origin: origin, venue: venue, lock: lock, wallets: map[string]*registeredSigner{}, challenges: map[string]enrollmentChallenge{}}
	defer func() {
		if err != nil {
			r.Close()
		}
	}()
	path := filepath.Join(directory, "enrollment-key.der")
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		// Never silently replace a missing wrapping key when wallets already exist.
		entries, e := os.ReadDir(directory)
		if e != nil {
			return nil, e
		}
		for _, entry := range entries {
			if entry.IsDir() {
				return nil, errors.New("wrapping key missing for existing registry")
			}
		}
		r.key, err = rsa.GenerateKey(rand.Reader, 3072)
		if err == nil {
			err = saveSignerFile(directory, "enrollment-key.der", x509.MarshalPKCS1PrivateKey(r.key))
		}
	} else if err == nil {
		info, e := os.Stat(path)
		if e != nil || info.Mode().Perm()&0077 != 0 {
			return nil, errors.New("wrapping key permissions invalid")
		}
		r.key, err = x509.ParsePKCS1PrivateKey(raw)
	}
	if err != nil {
		return nil, err
	}
	r.public, err = x509.MarshalPKIXPublicKey(&r.key.PublicKey)
	if err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(directory)
	if err != nil {
		return nil, err
	}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		// An unpublished registration cannot have released a signature.
		if strings.HasPrefix(entry.Name(), ".wallet-") {
			continue
		}
		pk, e := sol.PublicKeyFromBase58(entry.Name())
		if e != nil || pk.String() != entry.Name() {
			return nil, ErrPolicy
		}
		walletDir := filepath.Join(directory, entry.Name())
		raw, e := os.ReadFile(filepath.Join(walletDir, "config.json"))
		if e != nil {
			return nil, e
		}
		var config signerConfig
		if json.Unmarshal(raw, &config) != nil || config.Owner == "" || config.Limits.Wallet != entry.Name() {
			return nil, ErrPolicy
		}
		if _, e := os.Stat(filepath.Join(walletDir, "journal.json")); e != nil {
			return nil, errors.New("registered wallet journal missing")
		}
		key, e := r.decrypt(config.Ciphertext, config.KeyID)
		if e != nil {
			return nil, e
		}
		signer, e := openSwapSignerKey(key, walletDir, config.Limits, venue)
		if e != nil {
			return nil, e
		}
		r.wallets[entry.Name()] = &registeredSigner{config, signer}
	}
	return r, nil
}
func (r *SwapRegistry) Close() error {
	for _, w := range r.wallets {
		w.signer.Close()
	}
	return errors.Join(unix.Flock(int(r.lock.Fd()), unix.LOCK_UN), r.lock.Close())
}
func saveSignerFile(directory, name string, raw []byte) error {
	f, err := os.CreateTemp(directory, ".pending-")
	if err != nil {
		return err
	}
	path := f.Name()
	defer os.Remove(path)
	if _, err = f.Write(raw); err == nil {
		err = f.Sync()
	}
	err = errors.Join(err, f.Close())
	if err != nil {
		return err
	}
	if err = os.Rename(path, filepath.Join(directory, name)); err != nil {
		return err
	}
	dir, err := os.Open(directory)
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Sync()
}
func (r *SwapRegistry) decrypt(ciphertext []byte, id string) (sol.PrivateKey, error) {
	raw, err := rsa.DecryptOAEP(sha256.New(), rand.Reader, r.key, ciphertext, []byte(id))
	if err != nil {
		return nil, ErrPolicy
	}
	defer clear(raw)
	key, err := sol.PrivateKeyFromBase58(string(raw))
	if err != nil {
		return nil, ErrPolicy
	}
	return key, nil
}
func (r *SwapRegistry) challenge(owner string, limits SwapLimits) (EnrollmentChallenge, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if owner == "" || len(owner) > 256 || !validSwapLimits(limits) || limits.MaxBuy < 1_000_000 || limits.DailyBuy > 50_000_000 || limits.MaxTransactions > 1000 {
		return EnrollmentChallenge{}, ErrPolicy
	}
	pk, err := sol.PublicKeyFromBase58(limits.Wallet)
	if err != nil || pk.IsZero() {
		return EnrollmentChallenge{}, ErrPolicy
	}
	current := r.wallets[limits.Wallet]
	if current != nil && current.config.Owner != owner {
		return EnrollmentChallenge{}, ErrPolicy
	}
	count := 0
	for _, wallet := range r.wallets {
		if wallet.config.Owner == owner {
			count++
		}
	}
	if current == nil && (count >= 10 || len(r.wallets) >= 1000) {
		return EnrollmentChallenge{}, ErrPolicy
	}
	now := time.Now().UTC()
	for id, c := range r.challenges {
		if !c.Expires.After(now) || (c.Owner == owner && c.Limits.Wallet == limits.Wallet) {
			delete(r.challenges, id)
		}
	}
	if len(r.challenges) >= 1000 {
		return EnrollmentChallenge{}, ErrPolicy
	}
	nonce := make([]byte, 32)
	if _, err = rand.Read(nonce); err != nil {
		return EnrollmentChallenge{}, err
	}
	id := hex.EncodeToString(nonce)
	expires := now.Add(3 * time.Minute)
	account := sha256.Sum256([]byte(owner))
	fingerprint := sha256.Sum256(r.public)
	message := fmt.Sprintf("Authorize Moonarch autonomous swaps\nOrigin: %s\nWallet: %s\nAccount: %x\nMaximum BUY: %d USDC atoms\nRolling 24h BUY: %d USDC atoms\nSlippage: %d bps\nTransactions per 24h: %d\nSwap proceeds must return to this wallet.\nThe signer holds this account key and runs while you are offline.\nNonce: %s\nEncryption key: %x\nExpires: %s", r.origin, limits.Wallet, account, limits.MaxBuy, limits.DailyBuy, limits.SlippageBPS, limits.MaxTransactions, id, fingerprint, expires.Format(time.RFC3339))
	c := EnrollmentChallenge{ID: id, Message: message, PublicKey: r.public, Expires: expires, NeedsKey: current == nil}
	r.challenges[id] = enrollmentChallenge{c, owner, limits}
	return c, nil
}
func (r *SwapRegistry) enroll(owner string, proof EnrollmentProof) (SwapLimits, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	c, ok := r.challenges[proof.ID]
	if !ok || c.Owner != owner || c.Limits.Wallet != proof.Wallet || !c.Expires.After(time.Now()) {
		return SwapLimits{}, ErrPolicy
	}
	pk, err := sol.PublicKeyFromBase58(c.Limits.Wallet)
	if err != nil || !ed25519.Verify(pk[:], []byte(c.Message), proof.Signature) {
		return SwapLimits{}, ErrPolicy
	}
	current := r.wallets[c.Limits.Wallet]
	if current != nil && current.config.Owner != owner {
		return SwapLimits{}, ErrPolicy
	}
	config := signerConfig{Owner: owner, Limits: c.Limits, Ciphertext: proof.Ciphertext, KeyID: proof.ID}
	directory := filepath.Join(r.directory, c.Limits.Wallet)
	if current != nil {
		// Updating limits never resets allowance history or swaps in another key.
		if len(proof.Ciphertext) != 0 {
			return SwapLimits{}, ErrPolicy
		}
		config.Ciphertext, config.KeyID = current.config.Ciphertext, current.config.KeyID
		// Do not hold the registry lock while waiting for a wallet's RPC call.
		// A busy wallet can retry its policy approval without stalling other tenants.
		if !current.signer.mu.TryLock() {
			return SwapLimits{}, ErrPending
		}
		defer current.signer.mu.Unlock()
		raw, _ := json.Marshal(config)
		if err = saveSignerFile(directory, "config.json", raw); err != nil {
			current.signer.fault = true
			return SwapLimits{}, err
		}
		current.config = config
		current.signer.limits = c.Limits
		clear(current.signer.prepared)
	} else {
		count := 0
		for _, w := range r.wallets {
			if w.config.Owner == owner {
				count++
			}
		}
		if count >= 10 || len(r.wallets) >= 1000 {
			return SwapLimits{}, ErrPolicy
		}
		key, e := r.decrypt(proof.Ciphertext, proof.ID)
		if e != nil {
			return SwapLimits{}, ErrPolicy
		}
		// Validate before creating any durable directory.
		if len(key) != ed25519.PrivateKeySize || !ed25519.PrivateKey(key).Equal(ed25519.NewKeyFromSeed(key[:32])) || key.PublicKey().String() != c.Limits.Wallet {
			return SwapLimits{}, ErrPolicy
		}
		if _, e = os.Stat(directory); !errors.Is(e, os.ErrNotExist) {
			return SwapLimits{}, ErrPolicy
		}
		staging, e := os.MkdirTemp(r.directory, ".wallet-")
		if e != nil {
			return SwapLimits{}, e
		}
		defer os.RemoveAll(staging)
		signer, e := openSwapSignerKey(key, staging, c.Limits, r.venue)
		if e != nil {
			return SwapLimits{}, e
		}
		raw, _ := json.Marshal(config)
		if err = saveSignerFile(staging, "config.json", raw); err == nil {
			err = os.Rename(staging, directory)
		}
		if err == nil {
			var dir *os.File
			dir, err = os.Open(r.directory)
			if err == nil {
				err = errors.Join(dir.Sync(), dir.Close())
			}
		}
		if err != nil {
			signer.Close()
			return SwapLimits{}, err
		}
		signer.directory = directory
		r.wallets[c.Limits.Wallet] = &registeredSigner{config, signer}
	}
	delete(r.challenges, proof.ID)
	return c.Limits, nil
}
func (r *SwapRegistry) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	if req.Method == "GET" && req.URL.Path == "/health" {
		json.NewEncoder(w).Encode(map[string]bool{"multiWallet": true})
		return
	}
	owner := req.Header.Get("X-Signer-Owner")
	if owner == "" || len(owner) > 256 {
		http.Error(w, "owner required", 403)
		return
	}
	var result any
	var err error
	switch {
	case req.Method == "GET" && req.URL.Path == "/wallets":
		r.mu.Lock()
		list := make([]SwapLimits, 0)
		for _, entry := range r.wallets {
			if entry.config.Owner == owner {
				list = append(list, entry.config.Limits)
			}
		}
		r.mu.Unlock()
		sort.Slice(list, func(i, j int) bool { return list[i].Wallet < list[j].Wallet })
		result = list
	case req.Method == "POST" && (req.URL.Path == "/enrollment/challenge" || req.URL.Path == "/enrollment/complete"):
		decoder := json.NewDecoder(http.MaxBytesReader(w, req.Body, 8192))
		decoder.DisallowUnknownFields()
		if req.URL.Path == "/enrollment/challenge" {
			var input EnrollmentRequest
			err = decoder.Decode(&input)
			if err == nil {
				if decoder.Decode(new(any)) != io.EOF {
					err = ErrPolicy
				} else {
					result, err = r.challenge(owner, input.Limits)
				}
			}
		} else {
			var input EnrollmentProof
			err = decoder.Decode(&input)
			if err == nil {
				if decoder.Decode(new(any)) != io.EOF {
					err = ErrPolicy
				} else {
					result, err = r.enroll(owner, input)
				}
			}
		}
	case strings.HasPrefix(req.URL.Path, "/wallets/"):
		parts := strings.Split(strings.TrimPrefix(req.URL.Path, "/wallets/"), "/")
		if len(parts) != 2 {
			http.NotFound(w, req)
			return
		}
		r.mu.Lock()
		entry := r.wallets[parts[0]]
		allowed := entry != nil && entry.config.Owner == owner
		r.mu.Unlock()
		if !allowed {
			http.Error(w, "wallet unavailable", 403)
			return
		}
		clone := req.Clone(req.Context())
		clone.URL.Path = "/" + parts[1]
		entry.signer.ServeHTTP(w, clone)
		return
	default:
		http.NotFound(w, req)
		return
	}
	if err != nil {
		http.Error(w, "enrollment rejected", 422)
		return
	}
	json.NewEncoder(w).Encode(result)
}
