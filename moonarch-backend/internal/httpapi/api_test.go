package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"moonarch-backend/internal/workspace"
)

func TestPortfolioStreamSnapshotAndUpdates(t *testing.T) {
	first := workspace.Portfolio{Sequence: 7, History: json.RawMessage(`[{"price":"30"}]`),
		Rows: json.RawMessage(`[{"id":"1"}]`), Decisions: json.RawMessage("[]"),
		Ledger: json.RawMessage("[]"), Recent: json.RawMessage("[]")}
	next := first
	next.Rows = json.RawMessage("[]")
	frame := portfolioFrame(next, &first)
	raw, err := json.Marshal(frame["payload"])
	if err != nil {
		t.Fatal(err)
	}
	var patch map[string]json.RawMessage
	if err := json.Unmarshal(raw, &patch); err != nil {
		t.Fatal(err)
	}
	if frame["type"] != "portfolio.update" || string(patch["rows"]) != "[]" {
		t.Fatal("update must carry the cleared rows")
	}
	for _, field := range []string{"recent", "decisions", "history", "ledger"} {
		if _, exists := patch[field]; exists {
			t.Fatalf("unchanged %s sent in update", field)
		}
	}
	next.Sequence++
	for _, previous := range []*workspace.Portfolio{nil, &first} {
		frame = portfolioFrame(next, previous)
		p := frame["payload"].(workspace.Portfolio)
		if frame["type"] != "portfolio.snapshot" || string(p.History) != string(first.History) || string(p.Rows) != "[]" {
			t.Fatal("new connection or sequence requires a full snapshot")
		}
	}
}

func TestModeAndMethodBoundary(t *testing.T) {
	s := &testSessions{subject: "fixture-subject", operator: true, token: strings.Repeat("a", 43), email: "operator@gmail.com", expires: time.Now().Add(time.Hour)}
	app := New(workspace.Store{}, "", configuredAuth(t, s))
	for _, tc := range []struct {
		method, path string
		want         int
	}{
		{"GET", "/healthz", 200}, {"GET", "/v1/auto-trade/session?mode=LIVE", 403},
		{"GET", "/v1/auto-trade/session?mode=unknown", 400},
		{"GET", "/v1/paper-agents/socket?after=bad", 400},
		{"GET", "/v1/paper-agents/quotes?mint=invalid", 400},
		{"GET", "/v1/paper-agents/swaps?mint=invalid", 400},
		{"GET", "/v1/ingestion/replay?limit=101", 400},
		{"GET", "/v1/ingestion/replay?source=other", 400},
		{"GET", "/v1/ingestion/replay?after=4&through=3", 400},
		{"GET", "/v1/ingestion/replay?after=-1", 400},
		{"GET", "/v1/ingestion/replay?through=x", 400},
		{"GET", "/v1/tokens?limit=51", 400}, {"GET", "/v1/tokens?verdict=unknown", 400}, {"GET", "/v1/tokens?after=-1", 400}, {"GET", "/v1/tokens?through=x", 400}, {"GET", "/v1/tokens/invalid", 400}, {"GET", "/v1/tokens/So11111111111111111111111111111111111111112?snapshot=0", 400}, {"POST", "/v1/tokens", 405},
		{"POST", "/v1/agent/arm-live", 404}, {"POST", "/v1/auto-trade/session", 405},
	} {
		req := httptest.NewRequest(tc.method, tc.path, nil)
		req.AddCookie(&http.Cookie{Name: operatorCookie, Value: s.token})
		res, err := app.Test(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != tc.want {
			t.Errorf("%s %s = %d, want %d", tc.method, tc.path, res.StatusCode, tc.want)
		}
	}
}

func TestMemberPersonalWallet(t *testing.T) {
	s := &testSessions{subject: "member", token: strings.Repeat("b", 43), email: "member@example.com", expires: time.Now().Add(time.Hour)}
	auth := configuredAuth(t, s)
	key := strings.Repeat("k", 32)
	app := New(workspace.Store{}, key, auth)
	for _, tc := range []struct {
		method, path, body string
		want               int
	}{
		{"GET", "/v1/wallet?mode=PAPER", "", 200},
		{"POST", "/v1/wallet", `{"action":"preview","mode":"SHADOW"}`, 403},
		{"GET", "/v1/portfolio/summary", "", 403},
		{"GET", "/v1/paper-agents", "", 403},
		{"GET", "/v1/paper-agents/socket", "", 403},
		{"GET", "/v1/paper-agents/swaps", "", 403},
		{"GET", "/v1/paper-agents/quotes", "", 403},
		{"POST", "/v1/auto-trade/command", "{}", 403},
		{"GET", "/v1/ai/integration", "", 403},
		{"GET", "/v1/ws", "", 403},
	} {
		req := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
		req.AddCookie(&http.Cookie{Name: operatorCookie, Value: s.token})
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Wallet-Origin", auth.origin)
		req.Header.Set("X-Moonarch-Control", key)
		res, err := app.Test(req)
		if err != nil {
			t.Fatal(err)
		}
		if res.StatusCode != tc.want {
			t.Fatalf("%s: %d", tc.path, res.StatusCode)
		}
		if tc.want == 200 {
			var info map[string]any
			if err := json.NewDecoder(res.Body).Decode(&info); err != nil || len(info) != 4 || info["multiWallet"] != false || info["managedWallets"] != nil || info["mode"] != "PAPER" || info["address"] != "" {
				t.Fatalf("unexpected personal wallet response: %v %v", info, err)
			}
		}
		res.Body.Close()
	}
}
