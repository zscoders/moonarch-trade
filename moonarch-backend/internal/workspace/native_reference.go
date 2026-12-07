package workspace

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"moonarch-backend/internal/shield"
)

func (s Store) nativeReference(ctx context.Context, at time.Time) (*shield.NativeReference, error) {
	var r shield.NativeReference
	var buy, sell []byte
	err := s.DB.QueryRowContext(ctx, `WITH recent AS (
    SELECT sequence,kind,payload,observed_at FROM market_events
    WHERE source='jupiter' ORDER BY sequence DESC LIMIT 16
) SELECT b.sequence,r.sequence,b.payload,r.payload FROM recent r
JOIN market_events b ON b.source='jupiter' AND b.event_key='quote.buy/'||(r.payload->>'parentRequestId')
WHERE r.kind='quote.reverse' AND b.kind='quote.buy' AND b.sequence<r.sequence
  AND r.observed_at BETWEEN $1::timestamptz-interval '45 seconds' AND $1
  AND b.observed_at BETWEEN $1::timestamptz-interval '45 seconds' AND $1
  AND r.payload#>>'{order,inputMint}'=$2 AND r.payload#>>'{order,outputMint}'=$3
ORDER BY r.sequence DESC LIMIT 1`, at, shield.WrappedSOL, shield.USDC).Scan(&r.BuySequence, &r.SellSequence, &buy, &sell)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if json.Unmarshal(buy, &r.Buy) != nil || json.Unmarshal(sell, &r.Sell) != nil {
		return nil, nil
	}
	return &r, nil
}
