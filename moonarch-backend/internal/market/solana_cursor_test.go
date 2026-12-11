package market

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"testing"
)

func cursorRow(signature string, slot uint64) map[string]any {
	return map[string]any{"signature": signature, "slot": slot, "blockTime": slot, "confirmationStatus": "finalized"}
}

func cursorClient(t *testing.T, page func(*http.Request, map[string]any) any) *http.Client {
	t.Helper()
	return &http.Client{Transport: transport(func(req *http.Request) (*http.Response, error) {
		var call struct {
			Method string
			Params []json.RawMessage
		}
		if err := json.NewDecoder(req.Body).Decode(&call); err != nil {
			t.Fatal(err)
		}
		var result any = mainnetGenesis
		if call.Method != "getGenesisHash" {
			if call.Method != "getSignaturesForAddress" {
				t.Fatalf("unexpected method %s", call.Method)
			}
			var cfg map[string]any
			if json.Unmarshal(call.Params[1], &cfg) != nil || cfg["commitment"] != "finalized" {
				t.Fatal("invalid request")
			}
			result = page(req, cfg)
		}
		return providerResponse(map[string]any{"jsonrpc": "2.0", "id": 1, "result": result}), nil
	})}
}

func TestSolanaRejectsBackwardOrUnorderedPages(t *testing.T) {
	for _, tc := range []struct {
		name          string
		rows          []map[string]any
		issue, status string
	}{
		{"lagging node", []map[string]any{cursorRow("older", 190)}, "RPC_BEHIND", ""},
		{"missing exact head", []map[string]any{cursorRow("newer", 210), cursorRow("older", 199)}, "", "HISTORY_GAP"},
		{"same slot missing head", []map[string]any{cursorRow("same-slot", 200), cursorRow("older", 199)}, "", "HISTORY_GAP"},
		{"unordered", []map[string]any{cursorRow("a", 210), cursorRow("b", 211)}, "INVALID_RESPONSE", ""},
		{"duplicate", []map[string]any{cursorRow("a", 210), cursorRow("a", 210)}, "INVALID_RESPONSE", ""},
		{"wrong head slot", []map[string]any{cursorRow("head", 201)}, "INVALID_RESPONSE", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := cursorClient(t, func(_ *http.Request, cfg map[string]any) any {
				if cfg["minContextSlot"] != float64(200) || cfg["before"] != nil {
					t.Fatal("committed boundary missing from request")
				}
				return tc.rows
			})
			s, _ := NewSolana(client, "")
			original := Cursor{Head: "head", HeadSlot: 200}
			for range 2 {
				b, err := s.Read(context.Background(), original)
				if (err != nil) != (tc.issue != "") || (err != nil && IssueCode(err) != tc.issue) ||
					b.Status != tc.status || b.Cursor != original || len(b.Events) != 0 {
					t.Fatalf("unsafe page accepted: %+v %v", b, err)
				}
			}
		})
	}
}

func TestSolanaRepairsOnlyInvalidPaginationAndRetainsHead(t *testing.T) {
	for _, original := range []Cursor{
		{Head: "head", HeadSlot: 200, Target: "old-target", TargetSlot: 190, Before: "old-page", BeforeSlot: 1},
		{Head: "head", HeadSlot: 200, Target: "valid-target", TargetSlot: 400, Before: "past-head", BeforeSlot: 199},
	} {
		client := cursorClient(t, func(_ *http.Request, cfg map[string]any) any {
			if cfg["before"] != nil || cfg["minContextSlot"] != float64(200) {
				t.Fatal("recovery reused invalid pagination or dropped head")
			}
			rows := []map[string]any{}
			for slot := uint64(500); slot > 500-signatureLimit; slot-- {
				rows = append(rows, cursorRow(fmt.Sprint(slot), slot))
			}
			return rows
		})
		s, _ := NewSolana(client, "")
		b, err := s.Read(context.Background(), original)
		if err != nil || b.Status != "BACKFILL" || b.Cursor.Head != "head" || b.Cursor.HeadSlot != 200 ||
			b.Cursor.TargetSlot != 500 || b.Cursor.BeforeSlot != 373 || len(b.Events) != signatureLimit {
			t.Fatalf("recovery skipped the committed boundary: %+v %v", b, err)
		}
	}
}

func TestSolanaSameSlotBoundaryAndFallback(t *testing.T) {
	client := cursorClient(t, func(req *http.Request, cfg map[string]any) any {
		if req.URL.Host == "lagging.example" {
			return []map[string]any{cursorRow("stale", 199)}
		}
		return []map[string]any{cursorRow("new", 200), cursorRow("head", 200), cursorRow("older", 199)}
	})
	s, _ := NewSolana(client, "https://lagging.example")
	b, err := s.Read(context.Background(), Cursor{Head: "head", HeadSlot: 200})
	if err != nil || b.Cursor != (Cursor{Head: "new", HeadSlot: 200}) || len(b.Events) != 1 {
		t.Fatalf("same-slot exact boundary lost: %+v %v", b, err)
	}
	// A legitimate continuation may remain in the same slot as the head.
	s, _ = NewSolana(client, "")
	b, err = s.Read(context.Background(), Cursor{Head: "head", HeadSlot: 200,
		Target: "newer", TargetSlot: 210, Before: "same-slot", BeforeSlot: 200})
	if err != nil || b.Cursor != (Cursor{Head: "newer", HeadSlot: 210}) || len(b.Events) != 1 {
		t.Fatalf("valid same-slot continuation rejected: %+v %v", b, err)
	}
}

func TestSolanaUnknownBoundaryDoesNotBootstrap(t *testing.T) {
	client := cursorClient(t, func(_ *http.Request, _ map[string]any) any {
		t.Fatal("unknown checkpoint reached the network")
		return nil
	})
	s, _ := NewSolana(client, "")
	original := Cursor{Head: "unresolved"}
	b, err := s.Read(context.Background(), original)
	if IssueCode(err) != "CURSOR_BOUNDARY_UNKNOWN" || b.Cursor != original || len(b.Events) != 0 {
		t.Fatal("unknown checkpoint was treated as an empty feed")
	}
}

func TestSolanaBoundedBackfillResumesWithoutGaps(t *testing.T) {
	client := cursorClient(t, func(_ *http.Request, cfg map[string]any) any {
		limit := int(cfg["limit"].(float64))
		if limit > 256 || cfg["minContextSlot"] != float64(100) {
			t.Fatal("write batch or committed boundary was not bounded")
		}
		high := 1000
		if before, ok := cfg["before"].(string); ok {
			if _, err := fmt.Sscanf(before, "sig%d", &high); err != nil {
				t.Fatal(err)
			}
			high--
		}
		rows := []map[string]any{}
		for slot := high; slot > 0 && len(rows) < limit; slot-- {
			rows = append(rows, cursorRow(fmt.Sprint("sig", slot), uint64(slot)))
		}
		return rows
	})
	cursor := Cursor{Head: "sig100", HeadSlot: 100}
	seen := map[string]bool{}
	for page := 0; page < 10; page++ {
		// Recreate the reader to prove persisted pagination survives a restart.
		reader, _ := NewSolana(client, "")
		batch, err := reader.Read(context.Background(), cursor)
		if err != nil {
			t.Fatal(err)
		}
		for _, event := range batch.Events {
			if seen[event.Key] || event.Key == "sig100" {
				t.Fatal("duplicate event or committed head emitted")
			}
			seen[event.Key] = true
		}
		cursor = batch.Cursor
		if batch.Status != "BACKFILL" {
			break
		}
		if cursor.Head != "sig100" || cursor.HeadSlot != 100 {
			t.Fatal("head advanced before overlap")
		}
	}
	if cursor != (Cursor{Head: "sig1000", HeadSlot: 1000}) || len(seen) != 900 {
		t.Fatalf("incomplete bounded recovery: cursor=%+v events=%d", cursor, len(seen))
	}
	for slot := 101; slot <= 1000; slot++ {
		if !seen[fmt.Sprint("sig", slot)] {
			t.Fatalf("missing event %d", slot)
		}
	}
}

func TestSolanaFeedUsesExistingHeliusKeyWithoutExposingIt(t *testing.T) {
	for _, tc := range []struct{ primary, key, host string }{
		{"", "key+/fixture", "mainnet.helius-rpc.com"},
		{"https://explicit.example/rpc", "fixture", "explicit.example"},
		{"", "", "solana-rpc.publicnode.com"},
	} {
		s, err := NewSolanaFeed(&http.Client{}, tc.primary, tc.key)
		if err != nil {
			t.Fatal(err)
		}
		u, _ := url.Parse(s.endpoints[0])
		if u.Host != tc.host {
			t.Fatal("explicit endpoint preference lost")
		}
		if tc.primary == "" && tc.key != "" {
			if u.Query().Get("api-key") != tc.key || rpcProvider(s.endpoints[0]) != "helius-mainnet" || len(s.endpoints) != 2 {
				t.Fatal("credential encoding, safe provider label, or fallback incorrect")
			}
		}
	}
}
