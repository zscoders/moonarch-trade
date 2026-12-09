package workspace

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"time"

	sol "github.com/gagliardetto/solana-go"
	"moonarch-backend/internal/execution"
	"moonarch-backend/internal/paper"
	"moonarch-backend/internal/shield"
)

var vaultStrategies = []string{paper.Policy, paper.CandidatePolicy, paper.SamplePolicy}

type VaultChain interface {
	State(context.Context, sol.PublicKey) (execution.VaultState, error)
	Build(context.Context, execution.VaultState, execution.SwapTerms, int64, time.Time) (execution.VaultSigned, error)
	Reconcile(context.Context, execution.SwapTerms, []byte, string, int64, bool) (execution.PhantomReceipt, error)
}

func (s Store) RegisterVault(ctx context.Context, subject, owner, program, address string) error {
	r, err := s.DB.ExecContext(ctx, `INSERT INTO trading_vaults AS v(google_subject,owner_wallet,program,address)
 VALUES($1,$2,$3,$4) ON CONFLICT(program,owner_wallet) DO UPDATE SET google_subject=v.google_subject
 WHERE v.google_subject=excluded.google_subject AND v.address=excluded.address`, subject, owner, program, address)
	if err != nil {
		return err
	}
	n, err := r.RowsAffected()
	if err == nil && n == 0 {
		return ErrPlanChanged
	}
	return err
}

type VaultActivity struct {
	ExitReason string        `json:"exitReason,omitempty"`
	Status     string        `json:"status"`
	Trades     []PhantomFill `json:"trades"`
}

func (s Store) VaultActivity(ctx context.Context, subject, address string) (VaultActivity, error) {
	var a VaultActivity
	err := s.DB.QueryRowContext(ctx, "SELECT status,exit_reason FROM trading_vaults WHERE address=$1 AND google_subject=$2", address, subject).Scan(&a.Status, &a.ExitReason)
	if errors.Is(err, sql.ErrNoRows) {
		return a, nil
	}
	if err != nil {
		return a, err
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT side,state,mint,signature,received::text,fee_lamports,created_at FROM vault_orders WHERE vault=$1 ORDER BY created_at DESC LIMIT 8`, address)
	if err != nil {
		return a, err
	}
	defer rows.Close()
	for rows.Next() {
		var f PhantomFill
		if err = rows.Scan(&f.Side, &f.State, &f.Mint, &f.Signature, &f.Received, &f.FeeLamports, &f.At); err != nil {
			return a, err
		}
		a.Trades = append(a.Trades, f)
	}
	return a, rows.Err()
}

type vaultJob struct {
	owner, address, exit   string
	peak, screen, sequence int64
	until                  time.Time
}

func (s Store) RunVault(ctx context.Context, v *execution.VaultMarket, q Quoter) {
	// Recheck deployment readiness on restart. Owner stop/withdraw is independent.
	for ctx.Err() == nil {
		check, cancel := context.WithTimeout(ctx, 10*time.Second)
		err := v.VerifyNetwork(check)
		cancel()
		if err == nil {
			break
		}
		slog.Warn("Vault waiting for configured immutable mainnet program")
		select {
		case <-ctx.Done():
			return
		case <-time.After(30 * time.Second):
		}
	}
	tick := time.NewTicker(300 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		work, done := context.WithTimeout(ctx, 22*time.Second)
		err := s.vaultTick(work, v.Program.String(), v.Keeper.String(), v, q)
		done()
		if err != nil && ctx.Err() == nil {
			slog.Warn("Vault cycle deferred", "error", err)
		}
	}
}

func (s Store) vaultTick(ctx context.Context, program, keeper string, chain VaultChain, q Quoter) error {
	var j vaultJob
	err := s.DB.QueryRowContext(ctx, `WITH due AS (SELECT address FROM trading_vaults WHERE program=$1 AND next_check<=now()
 ORDER BY next_check FOR UPDATE SKIP LOCKED LIMIT 1) UPDATE trading_vaults v SET next_check=clock_timestamp()+interval '35 seconds'
 FROM due WHERE v.address=due.address RETURNING v.owner_wallet,v.address,v.exit_reason,v.peak_net,coalesce(v.screen_id,0),v.chain_sequence,v.next_check`, program).
		Scan(&j.owner, &j.address, &j.exit, &j.peak, &j.screen, &j.sequence, &j.until)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	owner, err := sol.PublicKeyFromBase58(j.owner)
	if err != nil {
		return err
	}
	state, err := chain.State(ctx, owner)
	status := "CHAIN_UNAVAILABLE"
	delay := 4
	if err == nil && state.Address == j.address && state.Sequence >= j.sequence {
		status, delay, err = s.runVaultJob(ctx, &j, state, keeper, chain, q)
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	_, updateErr := s.DB.ExecContext(ctx, `UPDATE trading_vaults SET status=$2,next_check=clock_timestamp()+make_interval(secs=>$3)
 WHERE address=$1 AND next_check=$4`, j.address, status, delay, j.until)
	return errors.Join(err, updateErr)
}

func (s Store) runVaultJob(ctx context.Context, j *vaultJob, state execution.VaultState, keeper string, chain VaultChain, q Quoter) (string, int, error) {
	active := !state.Legacy && state.Enabled && state.Keeper == keeper
	screen := int64(0)
	if state.Quantity > 0 {
		screen = state.Screen
	}
	if screen != j.screen {
		j.exit = ""
		j.peak = 0
	}
	// A restored/missing observation must not prevent the owner recovering assets.
	_, err := s.DB.ExecContext(ctx, `UPDATE trading_vaults SET active=$2,chain_sequence=$3,screen_id=(SELECT id FROM token_security_snapshots WHERE id=$4),
 exit_reason=$5,peak_net=$6 WHERE address=$1 AND next_check=$7`, j.address, active, state.Sequence, screen, j.exit, j.peak, j.until)
	if err != nil {
		return "DATABASE_UNAVAILABLE", 3, err
	}
	if pending, err := s.settleVault(ctx, j.address, state, active, chain); pending || err != nil {
		return "RECONCILING", 1, err
	}
	if !state.Exists {
		return "AWAITING_AUTHORIZATION", 15, nil
	}
	if !active {
		return "STOPPED", 10, nil
	}
	if int(state.Strategy) >= len(vaultStrategies) {
		return "UNKNOWN_STRATEGY", 15, nil
	}
	strategy := vaultStrategies[state.Strategy]
	var signal walletSignal
	if state.Quantity == 0 {
		if reason := state.EntryBlock(); reason != "" {
			return reason, 4, nil
		}
		signal, err = s.phantomEntryAfter(ctx, j.address, WalletTradePlan{Strategy: strategy, Budget: state.Budget}, q, state.Screen, true)
		if err != nil {
			return "ENTRY_DATA_UNAVAILABLE", 3, err
		}
		if signal.side == "" {
			return "WATCHING", 3, nil
		}
	} else {
		reason, latest, err := s.liveSecurityExit(ctx, state.Screen, state.Mint)
		if err != nil {
			return "POSITION_DATA_UNAVAILABLE", 2, err
		}
		if j.exit != "" {
			reason = j.exit
		}
		e := exposure{Opened: time.Unix(state.Opened, 0), Notional: paper.Notional, Peak: j.peak}
		reason, floor, net, quoteErr := liveExitQuote(ctx, q, state.Mint, strategy, state.Quantity, e, reason, latest)
		_, err = s.DB.ExecContext(ctx, `UPDATE trading_vaults SET peak_net=greatest(peak_net,$2),exit_reason=$3 WHERE address=$1 AND next_check=$4`, j.address, net, reason, j.until)
		if err != nil {
			return "DATABASE_UNAVAILABLE", 2, err
		}
		if floor == 0 || quoteErr != nil {
			if reason != "" {
				return "EXIT_AWAITING_ROUTE", 1, quoteErr
			}
			return "SELL_QUOTE_UNAVAILABLE", 2, quoteErr
		}
		if reason == "" {
			return "MONITORING_POSITION", 2, nil
		}
		signal = walletSignal{id: state.Screen, side: "SELL", mint: state.Mint, reason: reason,
			terms: execution.SwapTerms{Input: state.Mint, Output: shield.USDC, Amount: state.Quantity, Floor: floor, Pool: state.Pool}}
	}
	deadline := time.Now().Add(25 * time.Second)
	if signal.side == "SELL" {
		deadline = time.Now().Add(15 * time.Second)
	}
	if !signal.deadline.IsZero() && signal.deadline.Before(deadline) {
		deadline = signal.deadline
	}
	order, err := chain.Build(ctx, state, signal.terms, signal.id, deadline)
	if err != nil {
		return "ROUTE_UNAVAILABLE", 2, err
	}
	r, err := s.DB.ExecContext(ctx, `INSERT INTO vault_orders(signature,vault,sequence,side,mint,reason,amount,minimum_out,wire,last_height,expires_at,screen_id)
 SELECT $1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12 FROM trading_vaults WHERE address=$2 AND next_check=$13 AND clock_timestamp()<$11 AND
 ($4<>'BUY' OR NOT EXISTS(SELECT 1 FROM token_security_snapshots e JOIN token_security_snapshots n ON n.discovery=e.discovery AND n.id>e.id WHERE e.id=$12))
 ON CONFLICT DO NOTHING`, order.Signature, j.address, state.Sequence, signal.side, signal.mint, signal.reason, signal.terms.Amount, order.Minimum, order.Wire, order.Height, deadline, signal.id, j.until)
	if err != nil {
		return "DATABASE_UNAVAILABLE", 2, err
	}
	n, err := r.RowsAffected()
	if err != nil || n == 0 {
		return "REFRESHING", 1, err
	}
	_, err = s.settleVault(ctx, j.address, state, active, chain)
	return "RECONCILING", 1, err
}

func (s Store) settleVault(ctx context.Context, address string, state execution.VaultState, active bool, chain VaultChain) (bool, error) {
	var sig, side, mint, status string
	var seq, height int64
	var wire []byte
	var send, expired bool
	t := execution.SwapTerms{Wallet: address, USDCWallet: state.Owner}
	err := s.DB.QueryRowContext(ctx, `SELECT signature,sequence,side,mint,amount,minimum_out,wire,last_height,state,expires_at<=clock_timestamp(),
 expires_at>clock_timestamp() AND (side='SELL' OR NOT EXISTS(SELECT 1 FROM token_security_snapshots e JOIN token_security_snapshots n
 ON n.discovery=e.discovery AND n.id>e.id WHERE e.id=v.screen_id)) FROM vault_orders v WHERE vault=$1 AND state IN ('SIGNED','MISMATCH') ORDER BY (state='MISMATCH') DESC LIMIT 1`, address).
		Scan(&sig, &seq, &side, &mint, &t.Amount, &t.Floor, &wire, &height, &status, &expired, &send)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil || status == "MISMATCH" {
		return true, err
	}
	t.Input, t.Output = shield.USDC, mint
	if side == "SELL" {
		t.Input, t.Output = mint, shield.USDC
	}
	if side == "BUY" && state.EntryBlock() != "" {
		send = false
	}
	r, err := chain.Reconcile(ctx, t, wire, sig, height, send && active && seq == state.Sequence)
	if err != nil {
		return true, err
	}
	if r.State == "" {
		// A fresh sell may use a different price or venue. Its sequence still
		// conflicts on chain with the older signature, even across a restart.
		if side == "SELL" && expired && active && seq == state.Sequence {
			_, err = s.DB.ExecContext(ctx, "UPDATE vault_orders SET state='REPLACED' WHERE signature=$1 AND state='SIGNED'", sig)
		}
		return true, err
	}
	// Only retry after finalized height and an absent signature. The program
	// sequence independently prevents two successful executions of the order.
	if r.State == "UNCONFIRMED" {
		r.State = "EXPIRED"
	}
	_, err = s.DB.ExecContext(ctx, "UPDATE vault_orders SET state=$2,received=$3,fee_lamports=$4 WHERE signature=$1 AND state='SIGNED'", sig, r.State, r.Received, r.Fee)
	return true, err
}

// Reconcile superseded signatures separately so a slow finalized receipt cannot
// hold a security exit behind the blockhash expiration of an obsolete quote.
func (s Store) RunVaultReceipts(ctx context.Context, v *execution.VaultMarket) {
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		work, done := context.WithTimeout(ctx, 8*time.Second)
		err := s.replacedReceipt(work, v.Program.String(), v)
		done()
		if err != nil && ctx.Err() == nil {
			slog.Warn("Vault receipt deferred", "error", err)
		}
	}
}
func (s Store) replacedReceipt(ctx context.Context, program string, chain VaultChain) error {
	var sig, mint string
	var t execution.SwapTerms
	var w []byte
	var height int64
	err := s.DB.QueryRowContext(ctx, `WITH due AS (SELECT o.signature FROM vault_orders o JOIN trading_vaults v ON v.address=o.vault
 WHERE v.program=$1 AND o.state='REPLACED' AND (o.checked_at IS NULL OR o.checked_at<now()-interval '10 seconds')
 ORDER BY o.checked_at NULLS FIRST FOR UPDATE OF o SKIP LOCKED LIMIT 1)
 UPDATE vault_orders o SET checked_at=now() FROM due WHERE due.signature=o.signature
 RETURNING o.signature,o.vault,(SELECT owner_wallet FROM trading_vaults WHERE address=o.vault),o.mint,o.amount,o.minimum_out,o.wire,o.last_height`, program).Scan(&sig, &t.Wallet, &t.USDCWallet, &mint, &t.Amount, &t.Floor, &w, &height)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	t.Input, t.Output = mint, shield.USDC
	r, err := chain.Reconcile(ctx, t, w, sig, height, false)
	if err != nil || r.State == "" {
		return err
	}
	if r.State == "UNCONFIRMED" {
		r.State = "EXPIRED"
	}
	_, err = s.DB.ExecContext(ctx, "UPDATE vault_orders SET state=$2,received=$3,fee_lamports=$4 WHERE signature=$1 AND state='REPLACED'", sig, r.State, r.Received, r.Fee)
	return err
}
