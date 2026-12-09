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

func TestAutonomousMultipleOwnersAndWallets(t *testing.T) {
	ctx, open := testSchema(t)
	s := Store{open()}
	defer s.DB.Close()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, owner := range []string{"alice", "bob"} {
		check(s.CreateOperatorSession(ctx, "session-"+owner, owner, owner+"@example.com", time.Now().Add(time.Hour), false))
	}
	SeedPaperCandidate(t, s, ctx)
	wallets := []*sol.Wallet{sol.NewWallet(), sol.NewWallet(), sol.NewWallet()}
	owners := []string{"alice", "alice", "bob"}
	signers := make([]*autonomousSignerTest, 3)
	venues := make([]*phantomVenueTest, 3)
	for i, wallet := range wallets {
		plan := WalletTradePlan{Strategy: paper.Policy, Budget: int64(i+1) * 1_000_000, Autonomous: true}
		_, err := s.SetPhantomPlan(ctx, owners[i], wallet.PublicKey().String(), plan, true)
		check(err)
		signers[i] = &autonomousSignerTest{wallet: wallet, signatures: map[string][]byte{}}
		venues[i] = &phantomVenueTest{}
		check(s.AutonomousSwapOnce(ctx, wallet.PublicKey().String(), CycleQuote{}, signers[i], venues[i]))
		check(s.SettleNextPhantom(ctx, venues[i]))
	}
	for i, wallet := range wallets {
		history, err := s.PhantomHistory(ctx, owners[i], wallet.PublicKey().String())
		check(err)
		if len(history) != 1 || history[0].State != "FILLED" || len(signers[i].signatures) != 1 {
			t.Fatal("wallet did not independently trade", i, history)
		}
	}
	address := wallets[0].PublicKey().String()
	if _, err := s.SetPhantomPlan(ctx, "bob", address, WalletTradePlan{}, false); !errors.Is(err, ErrPlanChanged) {
		t.Fatal("another owner stopped wallet", err)
	}
	if plan, err := s.WalletTradePlan(ctx, "bob", address); err != nil || plan != nil {
		t.Fatal("plan leaked to another owner", err)
	}
	if history, err := s.PhantomHistory(ctx, "bob", address); err != nil || len(history) != 0 {
		t.Fatal("history leaked to another owner", err)
	}
	_, err := s.SetPhantomPlan(ctx, "alice", address, WalletTradePlan{}, false)
	check(err)
	check(s.AutonomousSwapOnce(ctx, address, CycleQuote{positive: true}, signers[0], venues[0]))
	if len(signers[0].signatures) != 1 {
		t.Fatal("stopped wallet signed")
	}
	for _, i := range []int{1, 2} {
		check(s.AutonomousSwapOnce(ctx, wallets[i].PublicKey().String(), CycleQuote{positive: true}, signers[i], venues[i]))
		check(s.SettleNextPhantom(ctx, venues[i]))
		if len(signers[i].signatures) != 2 {
			t.Fatal("stopping one wallet stopped another", i)
		}
	}
}
