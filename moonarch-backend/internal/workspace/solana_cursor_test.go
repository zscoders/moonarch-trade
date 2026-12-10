package workspace

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"moonarch-backend/internal/market"
)

type cursorTestTransport func(*http.Request) (*http.Response, error)

func (f cursorTestTransport) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func TestSolanaCheckpointRecoveryPreservesJournalAndExactHead(t *testing.T) {
	ctx, open := testSchema(t)
	db := open()
	defer db.Close()
	s := Store{db}
	legacy := market.Cursor{Head: "sig100", Target: "sig90", Before: "sig1"}
	row := func(slot int) map[string]any {
		return map[string]any{"signature": fmt.Sprint("sig", slot), "slot": slot, "confirmationStatus": "finalized", "blockTime": slot}
	}
	var events []market.Event
	for _, slot := range []int{100, 90, 1} {
		r := row(slot)
		if slot == 90 {
			r["memo"] = "preserve\x00history"
		}
		raw, _ := json.Marshal(map[string]any{"transaction": r})
		events = append(events, market.Event{Key: fmt.Sprint("sig", slot), Kind: "pool.transaction", Payload: raw})
	}
	cp, err := s.checkpoint(ctx, "solana")
	if err != nil {
		t.Fatal(err)
	}
	if err = s.commit(ctx, "solana", cp, time.Now(), market.Batch{Cursor: legacy, Events: events}, nil); err != nil {
		t.Fatal(err)
	}
	fingerprint := func() string {
		var hash string
		if err := db.QueryRowContext(ctx, `SELECT md5(string_agg(sequence::text || payload::text,',' ORDER BY sequence))
			FROM market_events WHERE source='solana' AND event_key IN ('sig100','sig90','sig1')`).Scan(&hash); err != nil {
			t.Fatal(err)
		}
		return hash
	}
	original := fingerprint()
	stale, _ := s.checkpoint(ctx, "solana")
	requests := 0
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		var call struct {
			Method string
			Params []json.RawMessage
		}
		if json.NewDecoder(req.Body).Decode(&call) != nil {
			t.Error("invalid RPC request")
			return
		}
		var result any = "5eykt4UsFv8P8NJdTREpY1vzqKqZKvdpKuc147dw2N9d"
		if call.Method == "getSignaturesForAddress" {
			var cfg struct {
				Before         string
				MinContextSlot uint64
				Limit          int
			}
			if json.Unmarshal(call.Params[1], &cfg) != nil || cfg.MinContextSlot != 100 {
				t.Error("head boundary lost")
				return
			}
			rows := []map[string]any{}
			high, low := 300, 173
			if requests == 0 {
				if cfg.Before != "" || cfg.Limit != 128 {
					t.Error("invalid legacy pagination was reused")
				}
			} else {
				if cfg.Before != "sig173" || cfg.Limit != 1000 {
					t.Error("valid continuation was lost")
				}
				high, low = 172, 100
			}
			for slot := high; slot >= low; slot-- {
				rows = append(rows, row(slot))
			}
			requests++
			result = rows
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"id": 1, "jsonrpc": "2.0", "result": result})
	}))
	defer server.Close()
	client := server.Client()
	baseTransport := client.Transport
	client.Transport = cursorTestTransport(func(req *http.Request) (*http.Response, error) {
		if req.URL.Scheme+"://"+req.URL.Host != server.URL {
			return nil, fmt.Errorf("unexpected RPC origin in isolated test")
		}
		return baseTransport.RoundTrip(req)
	})
	reader, err := market.NewSolanaFeed(client, server.URL, "fixture")
	if err != nil {
		t.Fatal(err)
	}
	source := market.Source{Name: "solana", Read: reader.Read}
	status, err := s.pollOnce(ctx, source)
	if err != nil || status != "BACKFILL" {
		t.Fatal(status, err)
	}
	partial, _ := s.checkpoint(ctx, "solana")
	if partial.Cursor.Head != "sig100" || partial.Cursor.HeadSlot != 100 || partial.Cursor.TargetSlot != 300 || partial.Cursor.BeforeSlot != 173 {
		t.Fatalf("head advanced before overlap was proven: %+v", partial.Cursor)
	}
	// A worker holding the pre-recovery revision cannot undo the repair.
	if err := s.commit(ctx, "solana", stale, time.Now(), market.Batch{Cursor: legacy}, nil); err != nil {
		t.Fatal(err)
	}
	if after, _ := s.checkpoint(ctx, "solana"); after != partial {
		t.Fatal("stale worker overwrote recovery")
	}
	status, err = s.pollOnce(ctx, source)
	if err != nil || status != "" {
		t.Fatal(status, err)
	}
	complete, _ := s.checkpoint(ctx, "solana")
	if complete.Cursor != (market.Cursor{Head: "sig300", HeadSlot: 300}) {
		t.Fatal("failed to meet exact old head", complete.Cursor)
	}
	if fingerprint() != original {
		t.Fatal("historical evidence or sequence changed")
	}
	var count, recorded int
	var state string
	if err := db.QueryRowContext(ctx, `SELECT event_count,status FROM ingestion_sources WHERE source='solana'`).Scan(&count, &state); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM market_events WHERE source='solana'`).Scan(&recorded); err != nil {
		t.Fatal(err)
	}
	if count != 203 || recorded != 203 || state != "OK" {
		t.Fatal("recovery lost or duplicated history", count, recorded, state)
	}
}

func TestUnknownSolanaCheckpointCannotDiscardHistory(t *testing.T) {
	ctx, open := testSchema(t)
	db := open()
	defer db.Close()
	s := Store{db}
	original := market.Cursor{Head: "missing-evidence"}
	cp, _ := s.checkpoint(ctx, "solana")
	if err := s.commit(ctx, "solana", cp, time.Now(), market.Batch{Cursor: original}, nil); err != nil {
		t.Fatal(err)
	}
	_, err := s.pollOnce(ctx, market.Source{Name: "solana", Read: func(_ context.Context, _ market.Cursor) (market.Batch, error) {
		t.Fatal("unknown head reached network")
		return market.Batch{}, nil
	}})
	if market.IssueCode(err) != "CURSOR_BOUNDARY_UNKNOWN" {
		t.Fatal("unknown head silently reset", err)
	}
	after, _ := s.checkpoint(ctx, "solana")
	var status string
	if err := db.QueryRowContext(ctx, `SELECT status FROM ingestion_sources WHERE source='solana'`).Scan(&status); err != nil {
		t.Fatal(err)
	}
	if after.Cursor != original || status != "CURSOR_BOUNDARY_UNKNOWN" {
		t.Fatal(after.Cursor, status)
	}
}
