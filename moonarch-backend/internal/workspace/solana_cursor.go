package workspace

import (
	"context"
	"encoding/json"

	"moonarch-backend/internal/market"
)

// Upgrade legacy checkpoints from their already-persisted finalized evidence.
// Reads use the (source,event_key) unique index, never a scan of the journal.
func (s Store) solanaCursor(ctx context.Context, cursor market.Cursor) (market.Cursor, error) {
	missing := map[string][]*uint64{}
	for _, boundary := range []struct {
		key  string
		slot *uint64
	}{{cursor.Head, &cursor.HeadSlot}, {cursor.Target, &cursor.TargetSlot}, {cursor.Before, &cursor.BeforeSlot}} {
		if boundary.key != "" && *boundary.slot == 0 {
			missing[boundary.key] = append(missing[boundary.key], boundary.slot)
		}
	}
	if len(missing) == 0 {
		return cursor, nil
	}
	keys := make([]string, 0, len(missing))
	for key := range missing {
		keys = append(keys, key)
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT event_key,payload FROM market_events
		WHERE source='solana' AND event_key=ANY($1)`, keys)
	if err != nil {
		return cursor, err
	}
	defer rows.Close()
	for rows.Next() {
		var key string
		var raw []byte
		if err := rows.Scan(&key, &raw); err != nil {
			return cursor, err
		}
		if len(raw) > 0 && raw[0] == '"' {
			var encoded string
			if err := json.Unmarshal(raw, &encoded); err != nil {
				return cursor, err
			}
			raw = []byte(encoded)
		}
		var evidence struct {
			Transaction struct {
				Signature, ConfirmationStatus string
				Slot                          uint64
			}
		}
		if json.Unmarshal(raw, &evidence) != nil || evidence.Transaction.Signature != key ||
			evidence.Transaction.Slot == 0 || evidence.Transaction.ConfirmationStatus != "finalized" {
			return cursor, market.Issue("CURSOR_BOUNDARY_UNKNOWN")
		}
		for _, slot := range missing[key] {
			*slot = evidence.Transaction.Slot
		}
		delete(missing, key)
	}
	if err := rows.Err(); err != nil {
		return cursor, err
	}
	if len(missing) != 0 {
		return cursor, market.Issue("CURSOR_BOUNDARY_UNKNOWN")
	}
	return cursor, nil
}
