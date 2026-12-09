package execution

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	sol "github.com/gagliardetto/solana-go"
	"golang.org/x/sys/unix"
)

// SwapLimits belongs to the isolated signer. Worker requests cannot override it.
type SwapLimits struct {
	Wallet          string `json:"wallet"`
	MaxBuy          int64  `json:"maxBuyUsdcAtoms"`
	DailyBuy        int64  `json:"dailyBuyUsdcAtoms"`
	SlippageBPS     int    `json:"slippageBps"`
	MaxTransactions int    `json:"maxTransactions24h"`
}

type signerRecord struct {
	Terms     SwapTerms
	Order     PhantomOrder
	Created   time.Time
	Signature string
	State     string
	Received  int64
}

type signerJournal struct {
	Wallet  string
	Records []signerRecord
}

type preparedSwap struct {
	Terms   SwapTerms
	Order   PhantomOrder
	Expires time.Time
}

// SwapSigner exposes only a structured swap builder and signing of its own builds.
// It has no arbitrary-message or arbitrary-transaction signing API.
type SwapSigner struct {
	mu        sync.Mutex
	limits    SwapLimits
	key       sol.PrivateKey
	venue     *PhantomMarket
	directory string
	lock      *os.File
	journal   signerJournal
	prepared  map[string]preparedSwap
	fault     bool
}

func OpenSwapSigner(keyFile, directory string, limits SwapLimits, venue *PhantomMarket) (*SwapSigner, error) {
	info, err := os.Stat(keyFile)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 || info.Size() < 1 || info.Size() > 4096 {
		return nil, errors.New("signer key requires an owner-only regular file")
	}
	rawKey, err := os.ReadFile(keyFile)
	if err != nil {
		return nil, errors.New("signer key unavailable")
	}
	var key sol.PrivateKey
	if strings.HasPrefix(strings.TrimSpace(string(rawKey)), "[") {
		key, err = sol.PrivateKeyFromSolanaKeygenFile(keyFile)
	} else {
		key, err = sol.PrivateKeyFromBase58(strings.TrimSpace(string(rawKey)))
	}
	if err != nil {
		return nil, errors.New("invalid signer key")
	}
	return openSwapSignerKey(key, directory, limits, venue)
}

func validSwapLimits(limits SwapLimits) bool {
	return limits.MaxBuy > 0 && limits.DailyBuy >= limits.MaxBuy && limits.SlippageBPS >= 1 && limits.SlippageBPS <= 50 && limits.MaxTransactions >= 2
}

func openSwapSignerKey(key sol.PrivateKey, directory string, limits SwapLimits, venue *PhantomMarket) (*SwapSigner, error) {
	if venue == nil || !validSwapLimits(limits) {
		return nil, ErrPolicy
	}
	if len(key) != ed25519.PrivateKeySize || !ed25519.PrivateKey(key).Equal(ed25519.NewKeyFromSeed(key[:32])) || key.PublicKey().String() != limits.Wallet {
		return nil, errors.New("signer key does not match the configured wallet")
	}
	var err error
	if err = os.MkdirAll(directory, 0700); err != nil {
		return nil, err
	}
	lock, err := os.OpenFile(filepath.Join(directory, "lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err = unix.Flock(int(lock.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		lock.Close()
		return nil, errors.New("signer journal already in use")
	}
	s := &SwapSigner{limits: limits, key: key, venue: venue, directory: directory, lock: lock, prepared: make(map[string]preparedSwap), journal: signerJournal{Wallet: limits.Wallet}}
	raw, err := os.ReadFile(filepath.Join(directory, "journal.json"))
	if errors.Is(err, os.ErrNotExist) {
		err = s.save()
	} else if err == nil {
		err = json.Unmarshal(raw, &s.journal)
		if err == nil && s.journal.Wallet != limits.Wallet {
			err = ErrPolicy
		}
	}
	if err == nil {
		err = s.validateJournal()
	}
	if err != nil {
		s.Close()
		return nil, errors.New("signer journal unavailable or invalid")
	}
	return s, nil
}

func (s *SwapSigner) validateJournal() error {
	for _, r := range s.journal.Records {
		if len(r.Order.Wire) < 70 || r.Terms.Wallet != s.limits.Wallet || r.Terms.Amount <= 0 || r.Terms.Floor <= 0 || r.Created.IsZero() {
			return ErrPolicy
		}
		unsigned := append([]byte(nil), r.Order.Wire...)
		clear(unsigned[1:65])
		signature, err := VerifyPhantomSignature(s.limits.Wallet, unsigned, r.Order.Wire)
		if err != nil || signature != r.Signature {
			return ErrPolicy
		}
		switch r.State {
		case "SIGNED", "FILLED", "FAILED", "UNCONFIRMED", "MISMATCH":
		default:
			return ErrPolicy
		}
	}
	return nil
}

func (s *SwapSigner) Close() error {
	err := unix.Flock(int(s.lock.Fd()), unix.LOCK_UN)
	return errors.Join(err, s.lock.Close())
}

// Persist before releasing any signature. An uncertain write fails closed until restart.
func (s *SwapSigner) save() (err error) {
	defer func() {
		if err != nil {
			s.fault = true
		}
	}()
	raw, err := json.Marshal(s.journal)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(filepath.Join(s.directory, "journal.tmp"), os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0600)
	if err != nil {
		return err
	}
	_, err = f.Write(raw)
	if err == nil {
		err = f.Sync()
	}
	err = errors.Join(err, f.Close())
	if err != nil {
		return err
	}
	if err = os.Rename(filepath.Join(s.directory, "journal.tmp"), filepath.Join(s.directory, "journal.json")); err != nil {
		return err
	}
	dir, err := os.Open(s.directory)
	if err != nil {
		return err
	}
	err = dir.Sync()
	return errors.Join(err, dir.Close())
}

func (s *SwapSigner) refresh(ctx context.Context) error {
	for i := range s.journal.Records {
		r := &s.journal.Records[i]
		if r.State != "SIGNED" {
			continue
		}
		receipt, err := s.venue.settleSigned(ctx, r.Terms, r.Order.Wire, r.Signature, r.Order.Height, false)
		if err != nil {
			return err
		}
		if receipt.State == "" {
			return ErrPending
		}
		r.State, r.Received = receipt.State, receipt.Received
		if err = s.save(); err != nil {
			return err
		}
	}
	return nil
}

func (s *SwapSigner) check(t SwapTerms, now time.Time) error {
	if s.fault || t.Wallet != s.limits.Wallet || t.USDCWallet != "" || t.Amount <= 0 || t.Floor <= 0 || t.Input == t.Output {
		return ErrPolicy
	}
	for _, address := range []string{t.Input, t.Output, t.Pool} {
		k, err := sol.PublicKeyFromBase58(address)
		if err != nil || k.IsZero() {
			return ErrPolicy
		}
	}
	var spent, quantity int64
	var mint string
	transactions := 0
	for _, r := range s.journal.Records {
		if r.State == "SIGNED" || r.State == "MISMATCH" {
			return ErrPending
		}
		if r.Created.After(now.Add(-24 * time.Hour)) {
			transactions++
			if r.Terms.Input == USDC {
				if r.Terms.Amount > math.MaxInt64-spent {
					return ErrPolicy
				}
				spent += r.Terms.Amount
			}
		}
		if r.State != "FILLED" {
			continue
		}
		if r.Terms.Input == USDC {
			mint, quantity = r.Terms.Output, r.Received
		} else {
			quantity -= r.Terms.Amount
		}
	}
	if transactions >= s.limits.MaxTransactions {
		return ErrPolicy
	}
	if t.Input == USDC {
		if transactions >= s.limits.MaxTransactions-1 || quantity != 0 || t.Amount > s.limits.MaxBuy || t.Amount > s.limits.DailyBuy-spent {
			return ErrPolicy
		}
	} else if t.Output != USDC || t.Input != mint || quantity <= 0 || t.Amount != quantity {
		return ErrPolicy
	}
	return nil
}

func (s *SwapSigner) prepare(ctx context.Context, t SwapTerms) (PhantomOrder, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.refresh(ctx); err != nil {
		return PhantomOrder{}, err
	}
	now := time.Now()
	if err := s.check(t, now); err != nil {
		return PhantomOrder{}, err
	}
	for hash, p := range s.prepared {
		if !p.Expires.After(now) {
			delete(s.prepared, hash)
		}
	}
	if len(s.prepared) >= 16 {
		return PhantomOrder{}, ErrPolicy
	}
	order, err := s.venue.prepare(ctx, t, s.limits.SlippageBPS)
	if err != nil {
		return PhantomOrder{}, err
	}
	t.Floor = order.Minimum
	s.prepared[hashBytes(order.Wire)] = preparedSwap{t, order, time.Now().Add(25 * time.Second)}
	return order, nil
}

func (s *SwapSigner) sign(ctx context.Context, hash string) ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.fault {
		return nil, ErrPolicy
	}
	for _, r := range s.journal.Records {
		unsigned := append([]byte(nil), r.Order.Wire...)
		clear(unsigned[1:65])
		if hashBytes(unsigned) == hash {
			return r.Order.Wire, nil
		}
	}
	p, ok := s.prepared[hash]
	if !ok || !p.Expires.After(time.Now()) {
		return nil, ErrPolicy
	}
	if err := s.refresh(ctx); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !p.Expires.After(time.Now()) {
		return nil, ErrPolicy
	}
	if err := s.check(p.Terms, time.Now()); err != nil {
		return nil, err
	}
	wire := append([]byte(nil), p.Order.Wire...)
	if len(wire) < 70 || wire[0] != 1 {
		return nil, ErrPolicy
	}
	copy(wire[1:65], ed25519.Sign(ed25519.PrivateKey(s.key), wire[65:]))
	sig, err := VerifyPhantomSignature(s.limits.Wallet, p.Order.Wire, wire)
	if err != nil {
		return nil, err
	}
	p.Order.Wire = wire
	s.journal.Records = append(s.journal.Records, signerRecord{Terms: p.Terms, Order: p.Order, Created: time.Now().UTC(), Signature: sig, State: "SIGNED"})
	if err = s.save(); err != nil {
		return nil, err
	}
	delete(s.prepared, hash)
	return wire, nil
}

func (s *SwapSigner) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	if r.Method == "GET" && r.URL.Path == "/limits" {
		s.mu.Lock()
		limits := s.limits
		s.mu.Unlock()
		json.NewEncoder(w).Encode(limits)
		return
	}
	if r.Method != "POST" {
		http.Error(w, "method not allowed", 405)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 18*time.Second)
	defer cancel()
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	d.DisallowUnknownFields()
	var result any
	var err error
	switch r.URL.Path {
	case "/prepare":
		var terms SwapTerms
		if err = d.Decode(&terms); err == nil {
			result, err = s.prepare(ctx, terms)
		}
	case "/sign":
		var input struct{ Hash string }
		if err = d.Decode(&input); err == nil {
			result, err = s.sign(ctx, input.Hash)
		}
	default:
		http.NotFound(w, r)
		return
	}
	if err != nil {
		http.Error(w, "swap unavailable or outside signer policy", http.StatusUnprocessableEntity)
		return
	}
	json.NewEncoder(w).Encode(result)
}
