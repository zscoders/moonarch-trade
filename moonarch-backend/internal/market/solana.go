package market

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

const publicRPC = "https://solana-rpc.publicnode.com"
const mainnetGenesis = "5eykt4UsFv8P8NJdTREpY1vzqKqZKvdpKuc147dw2N9d"
const signatureLimit = 128

type Solana struct {
	client    *http.Client
	endpoints []string
	verifyMu  sync.Mutex
	verified  map[string]bool
	wsURL     string
}

// Configured URLs may contain credentials. Archive only the source label.
func rpcProvider(endpoint string) string {
	if endpoint == publicRPC {
		return "publicnode-mainnet"
	}
	return "configured-rpc"
}

func NewSolana(client *http.Client, primary string) (*Solana, error) {
	if primary == "" {
		primary = publicRPC
	}
	u, err := url.Parse(primary)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.Fragment != "" {
		return nil, errors.New("MOONARCH_SOLANA_RPC_URL must be an HTTPS RPC endpoint")
	}
	s := &Solana{client: client, endpoints: []string{primary}, verified: map[string]bool{}}
	if primary != publicRPC {
		s.endpoints = append(s.endpoints, publicRPC)
	}
	u.Scheme = "wss"
	s.wsURL = u.String()
	return s, nil
}

func (s *Solana) rpc(ctx context.Context, endpoint, method string, params any, target any) error {
	body, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": params})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return Issue("INVALID_CONFIG")
	}
	req.Header.Set("Content-Type", "application/json")
	var response struct {
		Result  json.RawMessage
		Error   *struct{ Code int }
		ID      int
		JSONRPC string
	}
	limit := int64(2 << 20)
	if method == "getProgramAccounts" {
		limit = 8 << 20 // one finalized, mint-filtered holder inventory
	}
	if err := fetchBounded(s.client, req, &response, limit); err != nil {
		return err
	}
	if response.Error != nil {
		if method == "getProgramAccountsV2" && (response.Error.Code == -32601 || response.Error.Code == -32602) {
			return Issue("RPC_METHOD_UNSUPPORTED")
		}
		if response.Error.Code == 429 {
			return Issue("RATE_LIMITED")
		}
		return Issue("RPC_ERROR")
	}
	if response.ID != 1 || response.JSONRPC != "2.0" || len(response.Result) == 0 || bytes.Equal(response.Result, []byte("null")) || json.Unmarshal(response.Result, target) != nil {
		return Issue("INVALID_RESPONSE")
	}
	return nil
}

type signatureRow struct {
	Signature          string
	Slot               uint64
	BlockTime          *int64
	ConfirmationStatus string
}

func (s *Solana) verify(ctx context.Context, endpoint string) error {
	s.verifyMu.Lock()
	defer s.verifyMu.Unlock()
	if !s.verified[endpoint] {
		var genesis string
		if err := s.rpc(ctx, endpoint, "getGenesisHash", []any{}, &genesis); err != nil {
			return err
		}
		if genesis != mainnetGenesis {
			return Issue("WRONG_NETWORK")
		}
		s.verified[endpoint] = true
	}
	return nil
}

func (s *Solana) page(ctx context.Context, endpoint string, cursor Cursor) (Batch, error) {
	if err := s.verify(ctx, endpoint); err != nil {
		return Batch{}, err
	}
	cfg := map[string]any{"limit": signatureLimit, "commitment": "finalized"}
	if cursor.Before != "" {
		cfg["before"] = cursor.Before
	}
	var rows []json.RawMessage
	if err := s.rpc(ctx, endpoint, "getSignaturesForAddress", []any{Pool, cfg}, &rows); err != nil {
		return Batch{}, err
	}
	if len(rows) > signatureLimit {
		return Batch{}, Issue("INVALID_RESPONSE")
	}
	result := Batch{Cursor: cursor}
	next := cursor
	var oldest string
	var metHead bool
	for i, raw := range rows {
		var row signatureRow
		if json.Unmarshal(raw, &row) != nil || row.Signature == "" || row.Slot == 0 || row.ConfirmationStatus != "finalized" {
			return Batch{}, Issue("INVALID_RESPONSE")
		}
		if row.Signature == cursor.Head {
			metHead = true
			break
		}
		if i == 0 && next.Target == "" {
			next.Target = row.Signature
		}
		oldest = row.Signature
		payload, err := json.Marshal(struct {
			Provider    string          `json:"provider"`
			Chain       string          `json:"chain"`
			Pool        string          `json:"pool"`
			Transaction json.RawMessage `json:"transaction"`
		}{rpcProvider(endpoint), "solana-mainnet", Pool, raw})
		if err != nil {
			return Batch{}, err
		}
		event := Event{Key: row.Signature, Kind: "pool.transaction", Payload: payload}
		if row.BlockTime != nil {
			at := time.Unix(*row.BlockTime, 0).UTC()
			event.EventTime = &at
		}
		result.Events = append(result.Events, event)
	}
	slices.Reverse(result.Events)
	switch {
	case cursor.Head == "" || metHead:
		if next.Target != "" {
			result.Cursor = Cursor{Head: next.Target}
		}
	case len(rows) < signatureLimit:
		// History did not overlap the durable head. Retry the same boundary; never skip the gap.
		result.Status = "HISTORY_GAP"
	case oldest != "" && oldest != cursor.Before:
		next.Before = oldest
		result.Cursor = next
		result.Status = "BACKFILL"
	default:
		return Batch{}, Issue("INVALID_RESPONSE")
	}
	return result, nil
}

func (s *Solana) Read(ctx context.Context, cursor Cursor) (Batch, error) {
	var err error
	var batch Batch
	for _, endpoint := range s.endpoints {
		batch, err = s.page(ctx, endpoint, cursor)
		if err == nil && batch.Status != "HISTORY_GAP" {
			return batch, nil
		}
		if ctx.Err() != nil {
			break
		}
	}
	if err != nil {
		return Batch{Cursor: cursor}, err
	}
	return batch, nil
}

// WebSocket notifications wake the bounded HTTP reader. HTTP finalized history is
// authoritative across disconnects and covers the subscribe/backfill race.
func (s *Solana) Listen(ctx context.Context, wake chan<- struct{}) {
	delay := time.Second
	for ctx.Err() == nil {
		start := time.Now()
		s.listenOnce(ctx, wake)
		if time.Since(start) > time.Minute {
			delay = time.Second
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(delay):
		}
		delay = min(delay*2, 30*time.Second)
	}
}
func (s *Solana) listenOnce(ctx context.Context, wake chan<- struct{}) {
	dialCtx, cancel := context.WithTimeout(ctx, 6*time.Second)
	conn, resp, err := websocket.DefaultDialer.DialContext(dialCtx, s.wsURL, nil)
	cancel()
	if err != nil {
		if resp != nil {
			resp.Body.Close()
		}
		return
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	conn.SetReadLimit(256 << 10)
	if err = conn.SetWriteDeadline(time.Now().Add(4 * time.Second)); err != nil {
		return
	}
	if err = conn.WriteJSON(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "logsSubscribe", "params": []any{map[string]any{"mentions": []string{Pool}}, map[string]string{"commitment": "finalized"}}}); err != nil {
		return
	}
	for ctx.Err() == nil {
		if conn.SetReadDeadline(time.Now().Add(50*time.Second)) != nil {
			return
		}
		var msg struct {
			Method string
			Error  json.RawMessage
		}
		if conn.ReadJSON(&msg) != nil || len(msg.Error) > 0 {
			return
		}
		if msg.Method == "logsNotification" {
			select {
			case wake <- struct{}{}:
			default:
			}
		}
	}
}
