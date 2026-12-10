package workspace

import (
	"context"
	"errors"
	"math"
	"strconv"
	"time"

	sol "github.com/gagliardetto/solana-go"
	"moonarch-backend/internal/paper"
	"moonarch-backend/internal/shield"
)

// SOLSignalRequest describes one wallet's last reconciled position. All money
// amounts except token quantity are lamports. A zero quantity requests an entry.
type SOLSignalRequest struct {
	Wallet, Strategy, Mint, ExitReason                        string
	AfterScreen, Screen, Quantity, Opened, Cost, BuyFee, Peak int64
}

type SOLSignal struct {
	Side, Mint, Pool, DEX, Reason string
	Screen, Amount, Floor, Peak   int64
	Deadline                      time.Time
}

// Budget for one signature plus a 1M-CU transaction at 8,000 microlamports/CU.
// The transaction builder must reject a network fee above this bound.
const SOLFeeCeiling int64 = 20_000

func (s Store) SOLSignal(ctx context.Context, r SOLSignalRequest, q Quoter) (SOLSignal, error) {
	var result SOLSignal
	if _, err := sol.PublicKeyFromBase58(r.Wallet); err != nil ||
		(r.Strategy != paper.Policy && r.Strategy != paper.CandidatePolicy && r.Strategy != paper.SamplePolicy) ||
		r.Cost <= 0 || r.Cost > math.MaxInt64/100-SOLFeeCeiling || r.AfterScreen < 0 || r.Quantity < 0 {
		return result, ErrTradePlan
	}
	if r.Quantity == 0 {
		v, err := s.walletEntryAfter(ctx, r.Wallet, WalletTradePlan{Strategy: r.Strategy}, q, r.AfterScreen, false, shield.WrappedSOL, r.Cost, SOLFeeCeiling)
		if err != nil || v.side == "" {
			return result, err
		}
		d, err := s.Token(ctx, v.mint, v.id)
		if err != nil {
			return result, err
		}
		return SOLSignal{Side: v.side, Mint: v.mint, Pool: v.terms.Pool, DEX: d.Report.DEX, Reason: v.reason,
			Amount: v.terms.Amount, Floor: v.terms.Floor, Screen: v.id, Deadline: v.deadline}, nil
	}
	if _, err := sol.PublicKeyFromBase58(r.Mint); err != nil || r.Screen <= 0 || r.Opened <= 0 ||
		r.BuyFee < 0 || r.BuyFee > SOLFeeCeiling || r.Peak < 0 {
		return result, ErrTradePlan
	}
	reason, latest, err := s.liveSecurityExit(ctx, r.Screen, r.Mint)
	if err != nil {
		return result, err
	}
	if r.ExitReason != "" {
		reason = r.ExitReason
	}
	result = SOLSignal{Reason: reason, Mint: r.Mint, Pool: latest.Report.Pool, DEX: latest.Report.DEX,
		Amount: r.Quantity, Screen: r.Screen, Peak: r.Peak}
	n := strconv.FormatInt(r.Quantity, 10)
	quote, err := q.PaperQuote(ctx, r.Mint, shield.WrappedSOL, n)
	if err != nil {
		return result, err
	}
	floor, ok := paper.Minimum(quote, r.Mint, shield.WrappedSOL, n, time.Now())
	if !ok {
		return result, errors.New("no fresh SOL exit quote")
	}
	result.Floor, err = strconv.ParseInt(floor, 10, 64)
	if err != nil {
		return result, err
	}
	net := result.Floor - r.Cost - r.BuyFee - SOLFeeCeiling
	e := exposure{Notional: r.Cost, BuyFee: r.BuyFee, Peak: r.Peak, Opened: time.Unix(r.Opened, 0)}
	if r.Strategy == paper.CandidatePolicy {
		e.Profile = exitAdaptiveProfile
	}
	if result.Reason == "" {
		momentum := paper.Fresh(latest.Report.AsOf, time.Now(), 90*time.Second) && latest.Evidence.Pair.PriceChange["m5"] > 0 && latest.Report.Features["netVolumeFlow1h"] > 0
		result.Reason = e.priceExit(net, momentum, time.Now())
	}
	result.Peak = max(net, r.Peak)
	if result.Reason != "" {
		result.Side = "SELL"
		result.Deadline = time.Now().Add(15 * time.Second)
	}
	return result, nil
}
