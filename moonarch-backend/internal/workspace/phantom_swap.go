package workspace

import (
	"context"
	"database/sql"
	"errors"
	"strconv"
	"time"

	"github.com/google/uuid"
	"moonarch-backend/internal/execution"
	"moonarch-backend/internal/market"
	"moonarch-backend/internal/paper"
	"moonarch-backend/internal/shield"
)

type PhantomVenue interface {
	Prepare(context.Context, execution.SwapTerms) (execution.PhantomOrder, error)
	Settle(context.Context, execution.SwapTerms, []byte, string, int64) (execution.PhantomReceipt, error)
}
type PhantomOffer struct {
	Status  string    `json:"status"`
	ID      string    `json:"id,omitempty"`
	Side    string    `json:"side,omitempty"`
	Mint    string    `json:"mint,omitempty"`
	Amount  string    `json:"amount,omitempty"`
	Minimum string    `json:"minimum,omitempty"`
	Wire    []byte    `json:"wire,omitempty"`
	Expires time.Time `json:"expiresAt,omitzero"`
}
type walletSignal struct {
	terms                                execution.SwapTerms
	id                                   int64
	side, mint, signal, reason, strategy string
	parent                               *string
	deadline                             time.Time
}

func (s Store) phantomEntry(ctx context.Context, wallet string, plan WalletTradePlan, q Quoter) (walletSignal, error) {
	return s.phantomEntryAfter(ctx, wallet, plan, q, 0, false)
}

func (s Store) phantomEntryAfter(ctx context.Context, wallet string, plan WalletTradePlan, q Quoter, after int64, classicOnly bool) (walletSignal, error) {
	return s.walletEntryAfter(ctx, wallet, plan, q, after, classicOnly, shield.USDC, paper.Notional, paper.Fee)
}

func (s Store) walletEntryAfter(ctx context.Context, wallet string, plan WalletTradePlan, q Quoter, after int64, classicOnly bool, base string, size, fee int64) (walletSignal, error) {
	var sig walletSignal
	rows, err := s.DB.QueryContext(ctx, `SELECT p.id,p.mint,pred.prediction->>'action',pred.prediction->>'reason' FROM token_security_snapshots p
 LEFT JOIN paper_screen_model r ON $2=$3 AND r.screen_id=p.id LEFT JOIN research_predictions pred ON pred.run_id=r.run_id AND pred.screen_id=p.id AND pred.prediction->>'mint'=p.mint
 WHERE p.id>$5 AND (NOT $6 OR p.evidence#>>ARRAY['chain','values',p.mint,'owner']=$7) AND p.rule_version=$1 AND p.report->>'verdict'='PASS' AND p.observed_at BETWEEN now()-interval '90 seconds' AND now()
 AND (NOT $8 OR (p.evidence#>>'{pair,quoteToken,address}'=$9 AND p.report->>'dex' IN ('pumpswap','orca')))
 AND ($2<>$3 OR pred.prediction->>'action'='BUY') AND NOT EXISTS(SELECT 1 FROM token_security_snapshots n WHERE n.discovery=p.discovery AND n.id>p.id)
 AND NOT EXISTS(SELECT 1 FROM phantom_swaps f WHERE f.wallet=$4 AND f.screen_id=p.id AND f.side='BUY')
 ORDER BY p.id DESC LIMIT 16`, shield.Version, plan.Strategy, paper.CandidatePolicy, wallet, after, classicOnly, shield.SPL, base == shield.WrappedSOL, shield.WrappedSOL)
	if err != nil {
		return sig, err
	}
	type candidate struct {
		id           int64
		mint         string
		pred, reason sql.NullString
	}
	var candidates []candidate
	for rows.Next() {
		var item candidate
		if err = rows.Scan(&item.id, &item.mint, &item.pred, &item.reason); err != nil {
			rows.Close()
			return sig, err
		}
		candidates = append(candidates, item)
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return sig, err
	}
	for _, c := range candidates {
		entry, err := s.phantomCandidate(ctx, wallet, plan, q, c.id, c.mint, c.pred, c.reason, base, size, fee)
		if err != nil || entry.side != "" {
			return entry, err
		}
	}
	return sig, nil
}

func (s Store) phantomCandidate(ctx context.Context, wallet string, plan WalletTradePlan, q Quoter, id int64, mint string, pred, reason sql.NullString, base string, size, fee int64) (walletSignal, error) {
	var sig walletSignal
	d, err := s.Token(ctx, mint, id)
	if err != nil {
		return sig, err
	}
	if d.Replay != "VERIFIED" || !paper.FreshScreen(d.Evidence, time.Now()) {
		return sig, nil
	}
	var smart bool
	if plan.Strategy != paper.SamplePolicy {
		smart, err = s.buyerHistory(ctx, d)
		if err != nil {
			return sig, err
		}
	}
	decision, sample, momentum, signal := assessStrategy(d, plan.Strategy, pred, reason, smart)
	if decision.Reason != "QUALIFIED" || signal == "" {
		return sig, nil
	}
	amount := strconv.FormatInt(size, 10)
	buy, err := q.PaperQuote(ctx, base, mint, amount)
	if err != nil {
		return sig, err
	}
	floor, ok := paper.Minimum(buy, base, mint, amount, time.Now())
	if !ok {
		return sig, nil
	}
	sell, err := q.PaperQuote(ctx, mint, base, floor)
	if err != nil {
		return sig, err
	}
	momentum = momentum || (sample && paper.EarlyPool(d.Evidence))
	if base == shield.WrappedSOL {
		_, ok = paper.SOLEntryQuotes(buy, sell, mint, size, fee, time.Now(), momentum, d.Evidence.Pair.PriceChange["m5"])
	} else if momentum {
		_, ok = paper.MomentumEntryQuotes(buy, sell, mint, size, time.Now(), d.Evidence.Pair.PriceChange["m5"])
	} else {
		_, ok = paper.EntryQuotes(buy, sell, mint, time.Now())
	}
	if !ok {
		return sig, nil
	}
	n, err := strconv.ParseInt(floor, 10, 64)
	if err != nil {
		return sig, err
	}
	return walletSignal{terms: execution.SwapTerms{Wallet: wallet, Input: base, Output: mint, Pool: d.Report.Pool, Amount: size, Floor: n}, id: id, mint: mint, side: "BUY", signal: signal, reason: "QUALIFIED", strategy: plan.Strategy, deadline: d.Evidence.DecisionAt.Add(90 * time.Second)}, nil
}

func (s Store) phantomSignal(ctx context.Context, subject, wallet string, plan WalletTradePlan, q Quoter) (walletSignal, error) {
	var sig walletSignal
	var pos string
	var e exposure
	var pool string
	err := s.DB.QueryRowContext(ctx, `SELECT b.id,b.strategy,b.screen_id,b.mint,b.received,b.input_units,b.filled_at,b.peak_net,p.report->>'pool'
 FROM phantom_swaps b JOIN token_security_snapshots p ON p.id=b.screen_id WHERE b.google_subject=$1 AND b.wallet=$2 AND b.side='BUY' AND b.state='FILLED'
 AND NOT EXISTS(SELECT 1 FROM phantom_swaps x WHERE x.parent=b.id AND x.state='FILLED') ORDER BY b.created_at LIMIT 1`, subject, wallet).Scan(&pos, &sig.strategy, &sig.id, &sig.mint, &sig.terms.Amount, &e.Notional, &e.Opened, &e.Peak, &pool)
	if errors.Is(err, sql.ErrNoRows) {
		return s.phantomEntry(ctx, wallet, plan, q)
	}
	if err != nil {
		return sig, err
	}
	reason, latest, err := s.liveSecurityExit(ctx, sig.id, sig.mint)
	if err != nil {
		return sig, err
	}
	var net int64
	sig.reason, sig.terms.Floor, net, err = liveExitQuote(ctx, q, sig.mint, sig.strategy, sig.terms.Amount, e, reason, latest)
	if err != nil || sig.terms.Floor == 0 {
		return walletSignal{}, err
	}
	if net > e.Peak {
		_, err = s.DB.ExecContext(ctx, "UPDATE phantom_swaps SET peak_net=greatest(peak_net,$2) WHERE id=$1", pos, net)
		if err != nil {
			return sig, err
		}
	}
	if sig.reason == "" {
		return walletSignal{}, nil
	}
	sig.side = "SELL"
	sig.signal = pos
	sig.parent = &pos
	sig.terms = execution.SwapTerms{Wallet: wallet, Input: sig.mint, Output: shield.USDC, Pool: pool, Amount: sig.terms.Amount, Floor: sig.terms.Floor}
	return sig, nil
}

// Read the traded pool, including a block that arrived while the worker was offline.
func (s Store) liveSecurityExit(ctx context.Context, screen int64, mint string) (string, SecurityDetail, error) {
	var id int64
	var blocked, reserveWarning bool
	err := s.DB.QueryRowContext(ctx, `SELECT n.id,EXISTS(SELECT 1 FROM token_security_snapshots risk
 WHERE risk.discovery=e.discovery AND risk.id>e.id AND risk.report->>'verdict'='BLOCK'),reserve_warning(e.id,now()) IS NOT NULL
 FROM token_security_snapshots e JOIN LATERAL (SELECT id FROM token_security_snapshots
 WHERE discovery=e.discovery ORDER BY id DESC LIMIT 1) n ON true WHERE e.id=$1 AND e.mint=$2`, screen, mint).Scan(&id, &blocked, &reserveWarning)
	if err != nil {
		return "", SecurityDetail{}, err
	}
	d, err := s.Token(ctx, mint, id)
	if err != nil {
		return "", d, err
	}
	if reserveWarning {
		return "RESERVE_OUTFLOW", d, nil
	}
	if blocked || d.Replay != "VERIFIED" || d.Report.Verdict != "PASS" {
		return "SECURITY_BLOCK", d, nil
	}
	if !paper.Fresh(d.Report.AsOf, time.Now(), 90*time.Second) {
		return "SECURITY_STALE", d, nil
	}
	return "", d, nil
}

func liveExitQuote(ctx context.Context, q Quoter, mint, strategy string, units int64, e exposure, reason string, latest SecurityDetail) (string, int64, int64, error) {
	amount := strconv.FormatInt(units, 10)
	price, err := q.PaperQuote(ctx, mint, shield.USDC, amount)
	if err != nil {
		return reason, 0, 0, err
	}
	floor, ok := paper.Minimum(price, mint, shield.USDC, amount, time.Now())
	if !ok {
		return reason, 0, 0, nil
	}
	n, err := strconv.ParseInt(floor, 10, 64)
	if err != nil {
		return reason, 0, 0, err
	}
	net := n - e.Notional - 2*paper.Fee
	e.BuyFee = paper.Fee
	if strategy == paper.CandidatePolicy {
		e.Profile = exitAdaptiveProfile
	}
	if reason == "" {
		momentum := paper.Fresh(latest.Report.AsOf, time.Now(), 90*time.Second) && latest.Evidence.Pair.PriceChange["m5"] > 0 && latest.Report.Features["netVolumeFlow1h"] > 0
		reason = e.priceExit(net, momentum, time.Now())
	}
	return reason, n, net, nil
}

// Serialize final checks and order reservation with start, stop and signature acceptance.
func (s Store) NextPhantomSwap(ctx context.Context, subject, wallet string, rev int64, q Quoter, v PhantomVenue) (PhantomOffer, error) {
	wait := PhantomOffer{Status: "WAIT"}
	plan, err := s.WalletTradePlan(ctx, subject, wallet)
	if err != nil {
		return wait, err
	}
	if plan == nil || !plan.Enabled || plan.Revision != rev {
		return wait, ErrPlanChanged
	}
	_, err = s.DB.ExecContext(ctx, "UPDATE phantom_swaps SET state='CANCELLED' WHERE wallet=$1 AND google_subject=$2 AND state='OFFERED' AND expires_at<=now()", wallet, subject)
	if err != nil {
		return wait, err
	}
	var state string
	err = s.DB.QueryRowContext(ctx, "SELECT state FROM phantom_swaps WHERE wallet=$1 AND state IN ('SIGNED','OFFERED','UNCONFIRMED','MISMATCH')", wallet).Scan(&state)
	if err == nil {
		return PhantomOffer{Status: state}, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return wait, err
	}
	signal, err := s.phantomSignal(ctx, subject, wallet, *plan, q)
	var issue market.Issue
	if errors.As(err, &issue) {
		return PhantomOffer{Status: "PROVIDER_UNAVAILABLE"}, nil
	}
	if err != nil || signal.side == "" {
		return wait, err
	}
	built, err := v.Prepare(ctx, signal.terms)
	if errors.Is(err, execution.ErrPolicy) {
		return PhantomOffer{Status: "ROUTE_OUTSIDE_LIMITS"}, nil
	}
	if errors.Is(err, execution.ErrUnavailable) {
		return PhantomOffer{Status: "PROVIDER_UNAVAILABLE"}, nil
	}
	if err != nil {
		return wait, err
	}
	expires := time.Now().Add(25 * time.Second)
	if !signal.deadline.IsZero() && signal.deadline.Before(expires) {
		expires = signal.deadline
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return wait, err
	}
	defer tx.Rollback()
	var current int64
	err = tx.QueryRowContext(ctx, "SELECT revision FROM wallet_trade_plans WHERE google_subject=$1 AND wallet=$2 AND enabled FOR UPDATE", subject, wallet).Scan(&current)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && current != rev) {
		return wait, ErrPlanChanged
	}
	if err != nil {
		return wait, err
	}
	offer := PhantomOffer{Status: "OFFERED", ID: uuid.NewString(), Side: signal.side, Mint: signal.mint, Amount: strconv.FormatInt(signal.terms.Amount, 10), Minimum: strconv.FormatInt(built.Minimum, 10), Wire: built.Wire, Expires: expires}
	res, err := tx.ExecContext(ctx, `INSERT INTO phantom_swaps(id,google_subject,wallet,revision,strategy,screen_id,signal,side,parent,mint,reason,input_units,minimum_out,wire,last_height,expires_at)
 SELECT $1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16 WHERE clock_timestamp()<$16 AND
 CASE WHEN $8='BUY' THEN NOT EXISTS(SELECT 1 FROM phantom_swaps b WHERE b.wallet=$3 AND b.side='BUY' AND b.state='FILLED' AND NOT EXISTS(SELECT 1 FROM phantom_swaps x WHERE x.parent=b.id AND x.state='FILLED'))
 AND coalesce((SELECT sum(input_units) FROM phantom_swaps WHERE wallet=$3 AND side='BUY' AND state='FILLED' AND filled_at>=now()-interval '24 hours'),0)+$12::bigint<=$17::bigint
 AND NOT EXISTS(SELECT 1 FROM token_security_snapshots old JOIN token_security_snapshots n ON n.discovery=old.discovery AND n.id>old.id WHERE old.id=$6)
 ELSE NOT EXISTS(SELECT 1 FROM phantom_swaps x WHERE x.parent=$9 AND x.state='FILLED') END
 ON CONFLICT DO NOTHING`, offer.ID, subject, wallet, rev, signal.strategy, signal.id, signal.signal, signal.side, signal.parent, signal.mint, signal.reason, signal.terms.Amount, built.Minimum, built.Wire, built.Height, expires, plan.Budget)
	if err != nil {
		return wait, err
	}
	rows, err := res.RowsAffected()
	if err != nil || rows != 1 {
		return wait, err
	}
	return offer, tx.Commit()
}

func (s Store) AcceptPhantomSwap(ctx context.Context, subject, wallet, id string, signed []byte) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var rev int64
	err = tx.QueryRowContext(ctx, "SELECT revision FROM wallet_trade_plans WHERE google_subject=$1 AND wallet=$2 AND enabled FOR UPDATE", subject, wallet).Scan(&rev)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrPlanChanged
	}
	if err != nil {
		return err
	}
	var original []byte
	err = tx.QueryRowContext(ctx, `SELECT wire FROM phantom_swaps f WHERE id=$1 AND google_subject=$2 AND wallet=$3 AND revision=$4 AND state='OFFERED' AND expires_at>clock_timestamp()
 AND (side='SELL' OR NOT EXISTS(SELECT 1 FROM token_security_snapshots p JOIN token_security_snapshots n ON p.discovery=n.discovery AND n.id>p.id WHERE p.id=f.screen_id)) FOR UPDATE`, id, subject, wallet, rev).Scan(&original)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrPlanChanged
	}
	if err != nil {
		return err
	}
	sig, err := execution.VerifyPhantomSignature(wallet, original, signed)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, "UPDATE phantom_swaps SET signature=$2,wire=$3,state='SIGNED' WHERE id=$1", id, sig, signed)
	if err != nil {
		return err
	}
	return tx.Commit()
}

// Restart recovery reuses the same persisted signature. A receipt mismatch blocks new offers.
func (s Store) SettleNextPhantom(ctx context.Context, v PhantomVenue) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var id, side, mint, signature string
	var height int64
	var wire []byte
	var t execution.SwapTerms
	err = tx.QueryRowContext(ctx, `SELECT id,side,mint,wallet,input_units,minimum_out,wire,signature,last_height FROM phantom_swaps WHERE state='SIGNED' OR (state='UNCONFIRMED' AND checked_at < now()-interval '30 seconds') ORDER BY checked_at NULLS FIRST,created_at FOR UPDATE SKIP LOCKED LIMIT 1`).Scan(&id, &side, &mint, &t.Wallet, &t.Amount, &t.Floor, &wire, &signature, &height)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	t.Input, t.Output = shield.USDC, mint
	if side == "SELL" {
		t.Input, t.Output = mint, shield.USDC
	}
	r, networkErr := v.Settle(ctx, t, wire, signature, height)
	if networkErr != nil || r.State == "" {
		_, err = tx.ExecContext(ctx, "UPDATE phantom_swaps SET checked_at=now() WHERE id=$1", id)
	} else {
		_, err = tx.ExecContext(ctx, "UPDATE phantom_swaps SET state=$2,received=CASE WHEN $2='FILLED' THEN $3::bigint END,fee_lamports=CASE WHEN $2 IN ('FILLED','FAILED') THEN $4::bigint END,filled_at=CASE WHEN $2='FILLED' THEN now() END,checked_at=now() WHERE id=$1", id, r.State, r.Received, r.Fee)
	}
	if err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	return networkErr
}
