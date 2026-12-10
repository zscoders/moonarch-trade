package workspace

import (
	sol "github.com/gagliardetto/solana-go"
	"moonarch-backend/internal/paper"
	"testing"
)

// The archived candidate passes its AR screen but its pool uses a different
// quote mint. The SOL path must not offer that original stablecoin order.
func TestSOLSignalRequiresSOLPool(t *testing.T) {
	ctx, open := testSchema(t)
	store := Store{open()}
	defer store.DB.Close()
	SeedPaperCandidate(t, store, ctx)
	request := SOLSignalRequest{Wallet: sol.NewWallet().PublicKey().String(), Strategy: paper.Policy, Cost: 5_000_000}
	s, err := store.SOLSignal(ctx, request, CycleQuote{})
	if err != nil || s.Side != "" {
		t.Fatalf("unexpected SOL entry %+v, error %v", s, err)
	}
}
