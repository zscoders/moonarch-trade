package workspace

import (
	"context"
	"errors"
	"strconv"
	"testing"
	"time"

	sol "github.com/gagliardetto/solana-go"
	"moonarch-backend/internal/execution"
	"moonarch-backend/internal/paper"
	"moonarch-backend/internal/shield"
)

type vaultChainTest struct {
	state     execution.VaultState
	built     []execution.SwapTerms
	broadcast []bool
	receipt   execution.PhantomReceipt
}

func (f *vaultChainTest) State(context.Context, sol.PublicKey) (execution.VaultState, error) {
	return f.state, nil
}
func (f *vaultChainTest) Build(_ context.Context, _ execution.VaultState, t execution.SwapTerms, _ int64, _ time.Time) (execution.VaultSigned, error) {
	f.built = append(f.built, t)
	return execution.VaultSigned{Wire: []byte{1, 2, 3}, Height: 99, Minimum: t.Floor, Signature: t.Input + strconv.Itoa(len(f.built))}, nil
}
func (f *vaultChainTest) Reconcile(_ context.Context, _ execution.SwapTerms, _ []byte, _ string, _ int64, send bool) (execution.PhantomReceipt, error) {
	f.broadcast = append(f.broadcast, send)
	return f.receipt, nil
}

func TestVaultKeeperRecoveryAndSecurityExit(t *testing.T) {
	ctx, open := testSchema(t)
	s := Store{open()}
	defer s.DB.Close()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	owner, program, keeper := sol.NewWallet().PublicKey(), sol.NewWallet().PublicKey(), sol.NewWallet().PublicKey().String()
	address, _, err := execution.VaultAddress(program, owner)
	check(err)
	for _, user := range []string{"a", "b"} {
		check(s.CreateOperatorSession(ctx, user+"-login", user, user+"@example.com", time.Now().Add(time.Hour), false))
	}
	check(s.RegisterVault(ctx, "a", owner.String(), program.String(), address.String()))
	if err = s.RegisterVault(ctx, "b", owner.String(), program.String(), address.String()); !errors.Is(err, ErrPlanChanged) {
		t.Fatal("registration isolation", err)
	}
	var bankTime time.Time
	check(s.DB.QueryRowContext(ctx, "SELECT clock_timestamp()").Scan(&bankTime))
	screen := seedPaperCandidateAt(t, s, ctx, bankTime.Add(-2*time.Second))
	var mint string
	check(s.DB.QueryRowContext(ctx, "SELECT mint FROM token_security_snapshots WHERE id=$1", screen).Scan(&mint))
	f := &vaultChainTest{state: execution.VaultState{Address: address.String(), Owner: owner.String()}}
	run := func(q Quoter) error {
		_, err = s.DB.ExecContext(ctx, "UPDATE trading_vaults SET next_check=now()")
		check(err)
		return s.vaultTick(ctx, program.String(), keeper, f, q)
	}
	check(run(CycleQuote{}))
	if len(f.built) != 0 {
		t.Fatal("unfunded vault traded")
	}
	f.state.Exists = true
	f.state.Enabled = true
	f.state.Keeper = keeper
	f.state.Sequence = 1
	f.state.Budget = 20_000_000
	f.state.Remaining = f.state.Budget
	f.state.Balance = 2_000_000
	check(run(CycleQuote{}))
	if len(f.built) != 0 {
		t.Fatal("buy after revocation")
	}
	f.state.Delegate = f.state.Address
	f.state.Allowance = 2_000_000
	check(run(CycleQuote{}))
	if len(f.built) != 1 || f.built[0].Input != shield.USDC || !f.broadcast[0] {
		t.Fatal("missing durable buy", f)
	}
	// The new process has no browser or wallet session. It recovers only the
	// existing signature. A stop after signing prevents a fresh broadcast.
	f.state.Enabled = false
	f.state.Sequence++
	check(run(CycleQuote{}))
	if len(f.built) != 1 || f.broadcast[1] {
		t.Fatal("sent after stop", f)
	}
	f.receipt = execution.PhantomReceipt{State: "FILLED", Received: 9990, Fee: 5000}
	check(run(CycleQuote{}))
	f.receipt = execution.PhantomReceipt{}
	f.state.Enabled = true
	f.state.Sequence = 4
	f.state.Opened = time.Now().Unix()
	f.state.Screen = screen
	f.state.Quantity = 9990
	f.state.Delegate = ""
	f.state.Allowance = 0
	f.state.Mint = mint
	f.state.Pool = f.built[0].Pool
	check(run(CycleQuote{}))
	if len(f.built) != 1 {
		t.Fatal("sold without trigger")
	}
	// Persist a new observation showing both reserves leaving, yet the quote
	// remains above stop-loss. Verify that a missing route never fabricates a fill.
	detail, err := s.Token(ctx, mint, screen)
	check(err)
	l := detail.Evidence.Pair.Liquidity
	if l.Base == nil || l.Quote == nil {
		t.Fatal("missing fixture reserves")
	}
	base, quote := *l.Base*0.84, *l.Quote*0.84
	e := detail.Evidence
	e.Pair.Liquidity.Base = &base
	e.Pair.Liquidity.Quote = &quote
	// Keep both snapshots in the past and exercise a JSON timestamp that
	// rounds up in PostgreSQL while pgx truncates the observed_at parameter.
	e.DecisionAt = e.DecisionAt.Add(time.Second + 900*time.Nanosecond)
	e.PairAt = e.DecisionAt
	check(s.saveScreen(ctx, detail.Discovery, e, screen))
	var hit bool
	check(s.DB.QueryRowContext(ctx, "SELECT reserve_warning($1,now()) IS NOT NULL", screen).Scan(&hit))
	if !hit {
		t.Fatal("reserve warning missed")
	}
	var futureLeak bool
	check(s.DB.QueryRowContext(ctx, "SELECT reserve_warning($1,$2) IS NOT NULL", screen, e.DecisionAt.Truncate(time.Microsecond)).Scan(&futureLeak))
	if futureLeak {
		t.Fatal("future screen used")
	}
	if run(CycleQuote{unavailable: true}) == nil {
		t.Fatal("provider outage hidden")
	}
	a, err := s.VaultActivity(ctx, "a", address.String())
	check(err)
	if a.Status != "EXIT_AWAITING_ROUTE" || len(a.Trades) != 1 {
		t.Fatal("missed durable exit", a)
	}
	check(run(CycleQuote{}))
	if len(f.built) != 2 || f.built[1].Input != mint || f.built[1].Amount != 9990 {
		t.Fatal("full security exit not retried", f)
	}
	var reason string
	check(s.DB.QueryRowContext(ctx, "SELECT reason FROM vault_orders WHERE side='SELL'").Scan(&reason))
	if reason != "RESERVE_OUTFLOW" {
		t.Fatal(reason)
	}
	_, err = s.DB.ExecContext(ctx, "UPDATE vault_orders SET expires_at=now()-interval '1 second' WHERE side='SELL'")
	check(err)
	check(run(CycleQuote{}))
	check(run(CycleQuote{}))
	if len(f.built) != 3 {
		t.Fatal("stale sell blocked a fresh route", f)
	}
	f.receipt = execution.PhantomReceipt{State: "UNCONFIRMED"}
	check(s.replacedReceipt(ctx, program.String(), f))
	if f.broadcast[len(f.broadcast)-1] {
		t.Fatal("obsolete sell was rebroadcast")
	}
	var expired int
	check(s.DB.QueryRowContext(ctx, "SELECT count(*) FROM vault_orders WHERE state='EXPIRED'").Scan(&expired))
	if expired != 1 {
		t.Fatal("missing superseded receipt")
	}
	other, err := s.VaultActivity(ctx, "b", address.String())
	check(err)
	if len(other.Trades) != 0 {
		t.Fatal("history leaked")
	}
	if vaultStrategies[f.state.Strategy] != paper.Policy {
		t.Fatal("strategy mapping")
	}
}
