package market

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"
)

// Event holds one public provider observation. Key is stable across retries.
type Event struct {
	Trending  *TrendingAdmission `json:"trendingAdmission,omitempty"`
	Organic   *OrganicAdmission  `json:"organicAdmission,omitempty"`
	Cohort    string             `json:"cohort,omitempty"`
	Key       string             `json:"key"`
	Kind      string             `json:"kind"`
	EventTime *time.Time         `json:"eventTime"`
	Payload   json.RawMessage    `json:"payload"`
}

type Cursor struct {
	Launches         *LaunchCursor `json:"launches,omitempty"`
	CatalogFlowAfter string        `json:"catalogFlowAfter,omitempty"`
	CatalogFlowNext  int64         `json:"catalogFlowNext,omitempty"`
	ListingsNext     int64         `json:"listingsNext,omitempty"`
	RaydiumRetry     int64         `json:"raydiumRetry,omitempty"`
	OrcaRetry        int64         `json:"orcaRetry,omitempty"`
	RaydiumPage      int           `json:"raydiumPage,omitempty"`
	OrcaNext         string        `json:"orcaNext,omitempty"`
	TrendingOffset   int           `json:"trendingOffset,omitempty"`
	TrendingNext     int64         `json:"trendingNext,omitempty"`
	DailyTrendOffset int           `json:"dailyTrendOffset,omitempty"`
	DailyTrendNext   int64         `json:"dailyTrendNext,omitempty"`
	OrganicNext      int64         `json:"organicNext,omitempty"`
	OrganicOffset    int           `json:"organicOffset,omitempty"`
	Head             string        `json:"head,omitempty"`
	Target           string        `json:"target,omitempty"`
	Before           string        `json:"before,omitempty"`
	HeadSlot         uint64        `json:"headSlot,omitempty"`
	TargetSlot       uint64        `json:"targetSlot,omitempty"`
	BeforeSlot       uint64        `json:"beforeSlot,omitempty"`
	PaperPage        int           `json:"paperPage,omitempty"`
}

type Batch struct {
	Events   []Event
	Cursor   Cursor
	Snapshot *Snapshot
	Status   string
}

type Source struct {
	Name     string
	Interval time.Duration
	Wake     <-chan struct{}
	Read     func(context.Context, Cursor) (Batch, error)
}

// Errors persisted or logged by the worker carry no provider URL, headers or body.
type Issue string

func (e Issue) Error() string { return string(e) }
func IssueCode(err error) string {
	var issue Issue
	if errors.As(err, &issue) {
		return string(issue)
	}
	return "UNAVAILABLE"
}

func fetch(client *http.Client, req *http.Request, target any) error {
	return fetchBounded(client, req, target, 2<<20)
}

func fetchBounded(client *http.Client, req *http.Request, target any, limit int64) error {
	resp, err := client.Do(req)
	if err != nil {
		return Issue(IssueCode(err))
	}
	defer resp.Body.Close()
	if err := statusError(resp.StatusCode); err != nil {
		return err
	}
	return readBoundedJSON(resp.Body, target, limit)
}

func readJSON(body io.Reader, target any) error {
	return readBoundedJSON(body, target, 2<<20)
}

func readBoundedJSON(body io.Reader, target any, limit int64) error {
	raw, err := io.ReadAll(io.LimitReader(body, limit+1))
	if err != nil || int64(len(raw)) > limit || json.Unmarshal(raw, target) != nil {
		return Issue("INVALID_RESPONSE")
	}
	return nil
}

func statusError(code int) error {
	switch code {
	case http.StatusOK:
		return nil
	case http.StatusUnauthorized, http.StatusForbidden:
		return Issue("ACCESS_DENIED")
	case http.StatusTooManyRequests:
		return Issue("RATE_LIMITED")
	default:
		return Issue("PROVIDER_ERROR")
	}
}

func (r Reader) SnapshotBatch(ctx context.Context, _ Cursor) (Batch, error) {
	snap, err := r.Read(ctx)
	if err != nil {
		return Batch{}, err
	}
	payload, err := json.Marshal(struct {
		Pool string `json:"pool"`
		Snapshot
		Raw json.RawMessage `json:"raw,omitempty"`
	}{Pool, snap, snap.Raw})
	if err != nil {
		return Batch{}, err
	}
	ev := Event{Key: fmt.Sprintf("%s/%s/%x", Pool, snap.ObservedAt.Format(time.RFC3339Nano), snapshotDigest(snap)), Kind: "pool.snapshot", EventTime: &snap.ObservedAt, Payload: payload}
	return Batch{Events: []Event{ev}, Snapshot: &snap}, nil
}
