package paper

import (
	"moonarch-backend/internal/shield"
	"testing"
	"time"
)

func TestSOLEntryQuotesChargeLamportsOnBothLegs(t *testing.T) {
	now := time.Now()
	impact := 0.03
	quote := func(in, out, amount, minimum, id string) shield.Quote {
		q := shield.Quote{ReceivedAt: now}
		q.Order.InputMint, q.Order.OutputMint, q.Order.InAmount = in, out, amount
		q.Order.OutAmount, q.Order.OtherAmountThreshold = minimum, minimum
		q.Order.SwapMode, q.Order.RequestID, q.Order.PriceImpact = "ExactIn", id, &impact
		return q
	}
	mint := "position-mint"
	b := quote(shield.WrappedSOL, mint, "5000000", "90000", "buy")
	s := quote(mint, shield.WrappedSOL, "90000", "4965000", "sell")
	accepts := func(mom bool, change float64) bool {
		_, ok := SOLEntryQuotes(b, s, mint, 5_000_000, 20_000, now, mom, change)
		return ok
	}
	if !accepts(false, 0) {
		t.Fatal("round trip at the 1.5 percent limit was rejected")
	}
	if accepts(true, 1.5) || !accepts(true, 1.51) {
		t.Fatal("momentum must cover both fees and the reverse quote")
	}
	s.Order.OtherAmountThreshold = "4964999"
	if accepts(false, 0) {
		t.Fatal("below net floor accepted")
	}
	s.Order.OtherAmountThreshold = s.Order.OutAmount
	s.Order.OutputMint = shield.USDC
	if accepts(false, 0) {
		t.Fatal("USDC return counted as SOL")
	}
}
