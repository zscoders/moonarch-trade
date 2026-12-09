package workspace

import (
	"context"
	"database/sql"
	"errors"
	"moonarch-backend/internal/paper"
	"time"
)

type WalletTradePlan struct {
	Strategy        string     `json:"strategy"`
	Budget          int64      `json:"budgetUsdcAtoms"`
	Enabled         bool       `json:"enabled"`
	Revision        int64      `json:"revision"`
	Autonomous      bool       `json:"autonomous"`
	WorkerStatus    string     `json:"workerStatus"`
	WorkerCheckedAt *time.Time `json:"workerCheckedAt"`
}

var ErrTradePlan = errors.New("invalid wallet trade plan")
var ErrPlanChanged = errors.New("wallet trading session changed")

func (s Store) WalletTradePlan(ctx context.Context, subject, wallet string) (*WalletTradePlan, error) {
	var p WalletTradePlan
	err := s.DB.QueryRowContext(ctx, "SELECT strategy,budget_usdc,enabled,revision,autonomous,worker_status,worker_checked_at FROM wallet_trade_plans WHERE google_subject=$1 AND wallet=$2", subject, wallet).Scan(&p.Strategy, &p.Budget, &p.Enabled, &p.Revision, &p.Autonomous, &p.WorkerStatus, &p.WorkerCheckedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return &p, err
}

func (s Store) SetPhantomPlan(ctx context.Context, subject, wallet string, p WalletTradePlan, start bool) (WalletTradePlan, error) {
	if start && ((p.Strategy != paper.Policy && p.Strategy != paper.CandidatePolicy && p.Strategy != paper.SamplePolicy) || p.Budget < minimumPlanBudget(p.Autonomous) || p.Budget > 50_000_000) {
		return p, ErrTradePlan
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return p, err
	}
	defer tx.Rollback()
	if start {
		err = tx.QueryRowContext(ctx, `INSERT INTO wallet_trade_plans AS plan(google_subject,wallet,strategy,budget_usdc,enabled,autonomous,worker_status) VALUES($1,$2,$3,$4,true,$5,'STARTING')
   ON CONFLICT(wallet) DO UPDATE SET strategy=excluded.strategy,budget_usdc=excluded.budget_usdc,enabled=true,autonomous=excluded.autonomous,worker_status='STARTING',revision=plan.revision+1
   WHERE plan.google_subject=excluded.google_subject AND (NOT plan.enabled OR plan.autonomous=excluded.autonomous)
   AND (plan.autonomous=excluded.autonomous OR NOT EXISTS (
     SELECT 1 FROM phantom_swaps f WHERE f.wallet=plan.wallet AND
     (f.state IN ('SIGNED','UNCONFIRMED','MISMATCH') OR
      (f.side='BUY' AND f.state='FILLED' AND NOT EXISTS (SELECT 1 FROM phantom_swaps x WHERE x.parent=f.id AND x.state='FILLED'))))) RETURNING revision`, subject, wallet, p.Strategy, p.Budget, p.Autonomous).Scan(&p.Revision)
	} else {
		err = tx.QueryRowContext(ctx, `UPDATE wallet_trade_plans SET enabled=false,worker_status='STOPPED',revision=revision+1 WHERE google_subject=$1 AND wallet=$2 RETURNING strategy,budget_usdc,revision,autonomous`, subject, wallet).Scan(&p.Strategy, &p.Budget, &p.Revision, &p.Autonomous)
	}
	if errors.Is(err, sql.ErrNoRows) {
		return p, ErrPlanChanged
	}
	if err != nil {
		return p, err
	}
	_, err = tx.ExecContext(ctx, "UPDATE phantom_swaps SET state='CANCELLED' WHERE google_subject=$1 AND wallet=$2 AND state='OFFERED'", subject, wallet)
	if err != nil {
		return p, err
	}
	p.WorkerStatus = "STOPPED"
	if start {
		p.WorkerStatus = "STARTING"
	}
	p.Enabled = start
	return p, tx.Commit()
}

type PhantomFill struct {
	Side, State, Mint string
	Signature         *string
	Received          *string
	FeeLamports       *int64
	At                time.Time
}

func (s Store) PhantomHistory(ctx context.Context, subject, wallet string) ([]PhantomFill, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT side,state,mint,signature,received::text,fee_lamports,created_at FROM phantom_swaps WHERE google_subject=$1 AND wallet=$2 ORDER BY created_at DESC LIMIT 8`, subject, wallet)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var fills []PhantomFill
	for rows.Next() {
		var f PhantomFill
		if err = rows.Scan(&f.Side, &f.State, &f.Mint, &f.Signature, &f.Received, &f.FeeLamports, &f.At); err != nil {
			return nil, err
		}
		fills = append(fills, f)
	}
	return fills, rows.Err()
}

func minimumPlanBudget(autonomous bool) int64 {
	if autonomous {
		return 1_000_000
	}
	return 20_000_000
}
