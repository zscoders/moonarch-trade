package market

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func TestStreamReconnectsAndWakesHistoryReader(t *testing.T) {
	var subscriptions atomic.Int32
	upgrader := websocket.Upgrader{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		var req struct {
			Method string
			Params []json.RawMessage
		}
		if conn.ReadJSON(&req) != nil || req.Method != "logsSubscribe" || len(req.Params) != 2 {
			return
		}
		var filter struct{ Mentions []string }
		var opts struct{ Commitment string }
		if json.Unmarshal(req.Params[0], &filter) != nil || len(filter.Mentions) != 1 || filter.Mentions[0] != Pool || json.Unmarshal(req.Params[1], &opts) != nil || opts.Commitment != "finalized" {
			return
		}
		subscriptions.Add(1)
		conn.WriteJSON(map[string]any{"jsonrpc": "2.0", "id": 1, "result": 1})
		conn.WriteJSON(map[string]any{"jsonrpc": "2.0", "method": "logsNotification"})
	}))
	defer srv.Close()
	reader, _ := NewSolana(&http.Client{}, "")
	reader.wsURL = "ws" + strings.TrimPrefix(srv.URL, "http")
	wake := make(chan struct{}, 1)
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	done := make(chan struct{})
	go func() { defer close(done); reader.Listen(ctx, wake) }()
	for range 2 {
		select {
		case <-wake:
		case <-ctx.Done():
			t.Fatal("missing wake after reconnect")
		}
	}
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("stream did not stop")
	}
	if subscriptions.Load() < 2 {
		t.Fatal("stream did not resubscribe")
	}
}
