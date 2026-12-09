package workspace

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"log/slog"
	"sync"
	"time"

	"moonarch-backend/internal/execution"
)

type AutonomousSigner interface {
	Prepare(context.Context, execution.SwapTerms) (execution.PhantomOrder, error)
	SignSwap(context.Context, []byte) ([]byte, error)
}

type autonomousVenue struct {
	AutonomousSigner
	PhantomVenue
}

func (v autonomousVenue) Prepare(ctx context.Context, t execution.SwapTerms) (execution.PhantomOrder, error) {
	return v.AutonomousSigner.Prepare(ctx, t)
}

// AutonomousSwapOnce resumes an offered order before requesting another build.
// The dedicated advisory lock also excludes another API replica for this wallet.
func (s Store) AutonomousSwapOnce(ctx context.Context, wallet string, q Quoter, signer AutonomousSigner, venue PhantomVenue) error {
	conn, err := s.DB.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	var locked bool
	if err = conn.QueryRowContext(ctx, "SELECT pg_try_advisory_lock(783221,hashtext($1))", wallet).Scan(&locked); err != nil || !locked {
		return err
	}
	defer func() {
		cleanup, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		if _, err := conn.ExecContext(cleanup, "SELECT pg_advisory_unlock(783221,hashtext($1))", wallet); err != nil {
			// Closing the physical session releases any outstanding session lock.
			conn.Raw(func(any) error { return driver.ErrBadConn })
		}
	}()
	var subject string
	var revision int64
	err = s.DB.QueryRowContext(ctx, "SELECT google_subject,revision FROM wallet_trade_plans WHERE wallet=$1 AND autonomous AND enabled", wallet).Scan(&subject, &revision)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	status := "WATCHING"
	defer func() {
		save, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
		defer cancel()
		_, e := s.DB.ExecContext(save, "UPDATE wallet_trade_plans SET worker_status=$2,worker_checked_at=now() WHERE wallet=$1 AND revision=$3 AND enabled AND autonomous", wallet, status, revision)
		if e != nil {
			slog.Warn("Autonomous heartbeat unavailable")
		}
	}()
	var id string
	var wire []byte
	err = s.DB.QueryRowContext(ctx, "SELECT id,wire FROM phantom_swaps WHERE wallet=$1 AND revision=$2 AND state='OFFERED' AND expires_at>clock_timestamp()", wallet, revision).Scan(&id, &wire)
	if errors.Is(err, sql.ErrNoRows) {
		offer, e := s.NextPhantomSwap(ctx, subject, wallet, revision, q, autonomousVenue{signer, venue})
		if e != nil {
			status = "ENTRY_OR_EXIT_UNAVAILABLE"
			return e
		}
		status = offer.Status
		if offer.ID == "" {
			return nil
		}
		id, wire = offer.ID, offer.Wire
	} else if err != nil {
		status = "DATABASE_UNAVAILABLE"
		return err
	}
	signed, err := signer.SignSwap(ctx, wire)
	if err != nil {
		status = "SIGNER_UNAVAILABLE_OR_LIMITED"
		return err
	}
	if err = s.AcceptPhantomSwap(ctx, subject, wallet, id, signed); err != nil {
		status = "PLAN_CHANGED_OR_ORDER_EXPIRED"
		return err
	}
	status = "SIGNED"
	return nil
}

func (s Store) RunAutonomousSwaps(ctx context.Context, signer *execution.SwapClient, q Quoter, venue PhantomVenue) {
	ticker := time.NewTicker(3 * time.Second)
	defer ticker.Stop()
	var group sync.WaitGroup
	defer group.Wait()
	var mu sync.Mutex
	inFlight := map[string]bool{}
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		// Oldest checked first. Four independent slots prevent one failing wallet
		// from blocking all other owners while bounding RPC and database load.
		rows, err := s.DB.QueryContext(ctx, `SELECT google_subject,wallet FROM wallet_trade_plans WHERE autonomous AND enabled ORDER BY worker_checked_at NULLS FIRST,wallet LIMIT 100`)
		if err != nil {
			if ctx.Err() == nil {
				slog.Warn("Autonomous wallet list unavailable")
			}
			continue
		}
		type target struct{ owner, wallet string }
		var targets []target
		for rows.Next() {
			var t target
			if err = rows.Scan(&t.owner, &t.wallet); err != nil {
				break
			}
			targets = append(targets, t)
		}
		if err == nil {
			err = rows.Err()
		}
		rows.Close()
		if err != nil {
			continue
		}
		for _, t := range targets {
			if ctx.Err() != nil {
				return
			}
			client := signer.ForWallet(t.owner, t.wallet)
			if client == nil {
				continue
			}
			mu.Lock()
			if len(inFlight) >= 4 {
				mu.Unlock()
				break
			}
			if inFlight[t.wallet] {
				mu.Unlock()
				continue
			}
			inFlight[t.wallet] = true
			mu.Unlock()
			group.Add(1)
			go func() {
				defer group.Done()
				defer func() { mu.Lock(); delete(inFlight, t.wallet); mu.Unlock() }()
				cycle, cancel := context.WithTimeout(ctx, 25*time.Second)
				defer cancel()
				if err := s.AutonomousSwapOnce(cycle, t.wallet, q, client, venue); err != nil && ctx.Err() == nil {
					slog.Warn("Autonomous swap deferred", "wallet", t.wallet, "error", err)
				}
			}()
		}
	}
}
