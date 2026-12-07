package httpapi

import (
	"net/http/httptest"
	"testing"

	"moonarch-backend/internal/workspace"
)

func TestModeAndMethodBoundary(t *testing.T) {
	app := New(workspace.Store{})
	for _, tc := range []struct {
		method, path string
		want         int
	}{
		{"GET", "/healthz", 200}, {"GET", "/v1/auto-trade/session?mode=LIVE", 403},
		{"GET", "/v1/auto-trade/session?mode=unknown", 400},
		{"GET", "/v1/ingestion/replay?limit=101", 400},
		{"GET", "/v1/ingestion/replay?source=other", 400},
		{"GET", "/v1/ingestion/replay?after=4&through=3", 400},
		{"GET", "/v1/ingestion/replay?after=-1", 400},
		{"GET", "/v1/ingestion/replay?through=x", 400},
		{"GET", "/v1/tokens?limit=51", 400}, {"GET", "/v1/tokens?verdict=unknown", 400}, {"GET", "/v1/tokens?after=-1", 400}, {"GET", "/v1/tokens?through=x", 400}, {"GET", "/v1/tokens/invalid", 400}, {"GET", "/v1/tokens/So11111111111111111111111111111111111111112?snapshot=0", 400}, {"POST", "/v1/tokens", 405},
		{"POST", "/v1/agent/arm-live", 404}, {"POST", "/v1/auto-trade/session", 405},
	} {
		res, err := app.Test(httptest.NewRequest(tc.method, tc.path, nil))
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != tc.want {
			t.Errorf("%s %s = %d, want %d", tc.method, tc.path, res.StatusCode, tc.want)
		}
	}
}
