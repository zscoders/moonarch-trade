package market

import (
	"context"
	"encoding/json"
	"moonarch-backend/internal/shield"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

type Jupiter struct {
	CatalogMintPage func(context.Context, string) ([]string, error)
	Client          *http.Client
	DEXClient       *http.Client
	APIKey          string
}

func (j Jupiter) dexClient() *http.Client {
	if j.DEXClient != nil {
		return j.DEXClient
	}
	return j.Client
}

type observedQuote struct {
	event                  Event
	attempt                shield.QuoteAttempt
	outAmount, minimum, id string
}

func (j Jupiter) quote(ctx context.Context, in, out, amount, kind, parent string) (result observedQuote, err error) {
	result.attempt = shield.QuoteAttempt{Direction: kind, InputMint: in, OutputMint: out, Amount: amount, Parent: parent}
	defer func() {
		if result.attempt.ReceivedAt.IsZero() {
			result.attempt.ReceivedAt = time.Now().UTC()
		}
		if err != nil {
			result.attempt.Issue = IssueCode(err)
		}
	}()
	switch {
	case kind == "paper.quote" && out == usdc, kind == "quote.reverse":
		ctx = context.WithValue(ctx, quotePriority{}, 0)
	case kind == "paper.quote":
		ctx = context.WithValue(ctx, quotePriority{}, 70)
	}
	values := url.Values{"inputMint": {in}, "outputMint": {out}, "amount": {amount}}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://api.jup.ag/swap/v2/order?"+values.Encode(), nil)
	if err != nil {
		return result, err
	}
	if j.APIKey != "" {
		req.Header.Set("x-api-key", j.APIKey)
	}
	var raw json.RawMessage
	resp, err := j.Client.Do(req)
	if err != nil {
		return result, Issue(IssueCode(err))
	}
	defer resp.Body.Close()
	result.attempt.HTTPStatus = resp.StatusCode
	bodyErr := readJSON(resp.Body, &raw)
	result.attempt.ReceivedAt = time.Now().UTC()
	// Only archive JSON objects returned to a quote-only request. Do not
	// retain any response that carries a taker or an assembled transaction.
	var envelope map[string]json.RawMessage
	if bodyErr == nil && json.Unmarshal(raw, &envelope) == nil && envelope != nil {
		safe := true
		for k, v := range envelope {
			if (strings.EqualFold(k, "transaction") || strings.EqualFold(k, "taker")) && string(v) != "null" {
				safe = false
			}
		}
		if safe {
			result.attempt.Response = raw
		}
	}
	if err := statusError(resp.StatusCode); err != nil {
		return result, err
	}
	if result.attempt.Response == nil {
		return result, Issue("INVALID_RESPONSE")
	}
	var quote struct {
		InputMint, OutputMint, InAmount, OutAmount, OtherAmountThreshold, RequestID, SwapMode string
		RoutePlan                                                                             []struct {
			SwapInfo struct{ AmmKey, Label string }
		}
		Transaction, Taker *string
		ErrorCode          int
		ErrorMessage       string
	}
	if json.Unmarshal(raw, &quote) != nil || quote.Transaction != nil || quote.Taker != nil {
		return result, Issue("INVALID_RESPONSE")
	}
	if quote.ErrorCode != 0 || len(quote.RoutePlan) == 0 {
		message := strings.ToLower(strings.TrimSpace(quote.ErrorMessage))
		explicit := message == "no routes found" || message == "could_not_find_any_route" || message == "no route found"
		empty := quote.ErrorCode == 0 && quote.RoutePlan != nil && len(quote.RoutePlan) == 0 && quote.InputMint == in && quote.OutputMint == out && quote.InAmount == amount
		if !explicit && !empty {
			return result, Issue("INVALID_RESPONSE")
		}
		return result, Issue("NO_ROUTE")
	}
	max, e1 := strconv.ParseUint(quote.OutAmount, 10, 64)
	min, e2 := strconv.ParseUint(quote.OtherAmountThreshold, 10, 64)
	if e1 != nil || e2 != nil || min == 0 || max < min || quote.InAmount != amount || quote.InputMint != in || quote.OutputMint != out || quote.RequestID == "" || quote.SwapMode != "ExactIn" {
		return result, Issue("INVALID_RESPONSE")
	}
	for _, route := range quote.RoutePlan {
		if route.SwapInfo.AmmKey == "" || route.SwapInfo.Label == "" {
			return result, Issue("INVALID_RESPONSE")
		}
	}
	received := result.attempt.ReceivedAt
	payload, err := json.Marshal(struct {
		Order      json.RawMessage `json:"order"`
		ReceivedAt time.Time       `json:"receivedAt"`
		Parent     string          `json:"parentRequestId,omitempty"`
	}{raw, received, parent})
	result.event = Event{Key: kind + "/" + quote.RequestID, Kind: kind, Payload: payload}
	result.outAmount, result.minimum, result.id = quote.OutAmount, quote.OtherAmountThreshold, quote.RequestID
	return result, err
}

func (j Jupiter) Read(ctx context.Context, _ Cursor) (Batch, error) {
	batch, _, err := j.roundTrip(ctx, sol, false)
	return batch, err
}

func (j Jupiter) roundTrip(ctx context.Context, mint string, reverseAtMinimum bool) (Batch, []shield.QuoteAttempt, error) {
	buy, err := j.quote(ctx, usdc, mint, "1000000", "quote.buy", "")
	attempts := []shield.QuoteAttempt{buy.attempt}
	if err != nil {
		return Batch{}, attempts, err
	}
	b := Batch{Events: []Event{buy.event}}
	units := buy.outAmount
	if reverseAtMinimum {
		units = buy.minimum
	}
	reverse, err := j.quote(ctx, mint, usdc, units, "quote.reverse", buy.id)
	attempts = append(attempts, reverse.attempt)
	if err == nil {
		b.Events = append(b.Events, reverse.event)
	}
	return b, attempts, err
}

// PaperQuote only obtains a quote. The adapter rejects assembled transactions.
func (j Jupiter) PaperQuote(ctx context.Context, in, out, amount string) (shield.Quote, error) {
	result, err := j.quote(ctx, in, out, amount, "paper.quote", "")
	var q shield.Quote
	if err == nil {
		err = json.Unmarshal(result.event.Payload, &q)
	}
	return q, err
}
