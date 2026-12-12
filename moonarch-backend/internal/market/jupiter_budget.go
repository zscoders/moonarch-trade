package market

import (
	"context"
	"database/sql"
	"net/http"
	"strconv"
	"time"
)

// JupiterTransport coordinates read-only requests across replicas and research.
// Each claim commits before sleeping or calling Jupiter. A cancelled waiter
// never reserves future capacity.
type JupiterTransport struct {
	DB         *sql.DB
	Base       http.RoundTripper
	Background bool
}

type quotePriority struct{}

func (t JupiterTransport) priorityDelay(r *http.Request) int {
	if t.Background {
		return 300
	}
	if ms, ok := r.Context().Value(quotePriority{}).(int); ok {
		return ms
	}
	return 180
}

func (t JupiterTransport) claim(ctx context.Context, delay int) error {
	for {
		// Keep a short grace window for exits and for completing a two-second
		// pair before allowing a new probe. No grace is needed after idle time.
		res, err := t.DB.ExecContext(ctx, `UPDATE jupiter_budget SET next_at=clock_timestamp()+interval '1050 milliseconds'
    WHERE greatest(next_at,retry_at)+$1*interval '1 millisecond' <= clock_timestamp()`, delay)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err != nil || n == 1 {
			return err
		}
		var micros int64
		err = t.DB.QueryRowContext(ctx, `SELECT greatest(0,ceil(extract(epoch FROM
    (greatest(next_at,retry_at)+$1*interval '1 millisecond'-clock_timestamp()))*1000000))::bigint FROM jupiter_budget`, delay).Scan(&micros)
		if err != nil {
			return err
		}
		wait := time.Duration(micros) * time.Microsecond
		if deadline, ok := ctx.Deadline(); ok && time.Until(deadline) <= wait {
			return Issue("RATE_LIMITED")
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(wait):
		}
	}
}

func (t JupiterTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	base := t.Base
	if base == nil {
		base = http.DefaultTransport
	}
	if r.Method != http.MethodGet || r.URL.Hostname() != "api.jup.ag" {
		return base.RoundTrip(r)
	}
	if err := t.claim(r.Context(), t.priorityDelay(r)); err != nil {
		return nil, err
	}
	res, err := base.RoundTrip(r)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	if until := JupiterRetryAt(res.Header, res.StatusCode, now, 2*time.Second); until.After(now) {
		// Persist a provider cooldown even if the caller's deadline just elapsed.
		ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 500*time.Millisecond)
		defer cancel()
		_, err = t.DB.ExecContext(ctx, `UPDATE jupiter_budget SET retry_at=greatest(retry_at,$1)`, until)
		if err != nil {
			res.Body.Close()
			return nil, err
		}
	}
	return res, nil
}

// JupiterRetryAt returns the later of the quota reset and Retry-After.
func JupiterRetryAt(h http.Header, status int, now time.Time, fallback time.Duration) time.Time {
	if status != http.StatusTooManyRequests && h.Get("X-RateLimit-Remaining") != "0" {
		return time.Time{}
	}
	var resume time.Time
	if reset, err := strconv.ParseInt(h.Get("X-RateLimit-Reset"), 10, 64); err == nil && reset <= now.Unix()+86400 {
		resume = time.Unix(reset, 0)
	}
	value := h.Get("Retry-After")
	if n, err := strconv.Atoi(value); err == nil && n >= 0 && n <= 86400 {
		if t := now.Add(time.Duration(n) * time.Second); t.After(resume) {
			resume = t
		}
	} else if t, err := http.ParseTime(value); err == nil && !t.After(now.Add(24*time.Hour)) && t.After(resume) {
		resume = t
	}
	if !resume.After(now) && status == http.StatusTooManyRequests {
		return now.Add(fallback)
	}
	return resume
}
