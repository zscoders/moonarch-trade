package workspace

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"errors"
	"testing"
	"time"

	sol "github.com/gagliardetto/solana-go"
	"moonarch-backend/internal/paper"
)

type autonomousSignerTest struct {
	phantomVenueTest
	wallet       *sol.Wallet
	signatures   map[string][]byte
	loseResponse bool
}

func (f *autonomousSignerTest) SignSwap(_ context.Context, wire []byte) ([]byte, error) {
	signed := f.signatures[string(wire)]
	if signed == nil {
		signed = append([]byte(nil), wire...)
		copy(signed[1:65], ed25519.Sign(ed25519.PrivateKey(f.wallet.PrivateKey), wire[65:]))
		f.signatures[string(wire)] = signed
	}
	if f.loseResponse {
		f.loseResponse = false
		return nil, errors.New("lost signer response")
	}
	return signed, nil
}

func TestAutonomousSwapRecoveryAndStop(t *testing.T) {
	ctx, open := testSchema(t)
	s := Store{open()}
	defer func() { s.DB.Close() }()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	check(s.CreateOperatorSession(ctx, "login", "owner", "owner@example.com", time.Now().Add(time.Hour), false))
	wallet := sol.NewWallet()
	address := wallet.PublicKey().String()
	plan := WalletTradePlan{Strategy: paper.Policy, Budget: 20_000_000, Autonomous: true}
	_, err := s.SetPhantomPlan(ctx, "owner", address, plan, true)
	check(err)
	SeedPaperCandidate(t, s, ctx)
	signer := &autonomousSignerTest{wallet: wallet, signatures: map[string][]byte{}, loseResponse: true}
	venue := &phantomVenueTest{pending: true}
	// No wallet login exists. The persisted owner plan authorizes the background loop.
	if err = s.AutonomousSwapOnce(ctx, address, CycleQuote{}, signer, venue); err == nil {
		t.Fatal("missing injected response failure")
	}
	check(s.DB.Close())
	s.DB = open()
	check(s.AutonomousSwapOnce(ctx, address, CycleQuote{}, signer, venue))
	check(s.SettleNextPhantom(ctx, venue))
	submitted := append([]byte(nil), venue.signed...)
	check(s.DB.Close())
	s.DB = open()
	check(s.AutonomousSwapOnce(ctx, address, CycleQuote{}, signer, venue))
	check(s.SettleNextPhantom(ctx, venue))
	if !bytes.Equal(submitted, venue.signed) || len(signer.signatures) != 1 {
		t.Fatal("restart created another BUY")
	}
	venue.pending = false
	check(s.SettleNextPhantom(ctx, venue))
	check(s.AutonomousSwapOnce(ctx, address, CycleQuote{positive: true}, signer, venue))
	check(s.SettleNextPhantom(ctx, venue))
	history, err := s.PhantomHistory(ctx, "owner", address)
	check(err)
	if len(history) != 2 || history[0].Side != "SELL" || history[0].State != "FILLED" || history[1].State != "FILLED" {
		t.Fatal("incomplete autonomous cycle", history)
	}
	read, err := s.WalletTradePlan(ctx, "owner", address)
	check(err)
	if !read.Autonomous || read.WorkerCheckedAt == nil {
		t.Fatal("missing autonomous heartbeat", read)
	}
	manual := plan
	manual.Autonomous = false
	if _, err = s.SetPhantomPlan(ctx, "owner", address, manual, true); !errors.Is(err, ErrPlanChanged) {
		t.Fatal("browser replaced active autonomous plan", err)
	}
	_, err = s.SetPhantomPlan(ctx, "owner", address, plan, false)
	check(err)
	check(s.AutonomousSwapOnce(ctx, address, CycleQuote{}, signer, venue))
	if len(signer.signatures) != 2 {
		t.Fatal("signed new order after stop")
	}
}
