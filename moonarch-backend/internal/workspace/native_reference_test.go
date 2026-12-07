package workspace

import (
	"encoding/json"
	"testing"
	"time"

	"moonarch-backend/internal/shield"
)

func TestNativeReferenceUsesArchivedParentAtDecisionTime(t *testing.T) {
	ctx, open := testSchema(t)
	db := open()
	defer db.Close()
	s := Store{DB: db}
	at := time.Now().UTC()
	add := func(id, parent, kind, in, out string, when time.Time) int64 {
		t.Helper()
		raw, err := json.Marshal(map[string]any{
			"receivedAt": when, "parentRequestId": parent,
			"order": map[string]string{"inputMint": in, "outputMint": out, "requestId": id},
		})
		if err != nil {
			t.Fatal(err)
		}
		var seq int64
		err = db.QueryRowContext(ctx, `INSERT INTO market_events(source,event_key,kind,observed_at,payload) VALUES('jupiter',$1,$2,$3,$4) RETURNING sequence`, kind+"/"+id, kind, when, raw).Scan(&seq)
		if err != nil {
			t.Fatal(err)
		}
		return seq
	}
	buy := add("before", "", "quote.buy", shield.USDC, shield.WrappedSOL, at.Add(-5*time.Second))
	sell := add("reverse", "before", "quote.reverse", shield.WrappedSOL, shield.USDC, at.Add(-4*time.Second))
	add("missing-parent", "absent", "quote.reverse", shield.WrappedSOL, shield.USDC, at.Add(-3*time.Second))
	add("future", "before", "quote.reverse", shield.WrappedSOL, shield.USDC, at.Add(time.Second))
	r, err := s.nativeReference(ctx, at)
	if err != nil || r == nil || r.BuySequence != buy || r.SellSequence != sell || r.Sell.Parent != r.Buy.Order.RequestID {
		t.Fatalf("reference %+v, %v", r, err)
	}
	r, err = s.nativeReference(ctx, at.Add(time.Minute))
	if err != nil || r != nil {
		t.Fatal("stale pair returned", r, err)
	}
}
