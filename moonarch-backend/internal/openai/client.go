// Package openai reviews simulated entry candidates using a bounded text-only request.
package openai

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"
)

var Client = &http.Client{
	Timeout:       ReviewTimeout,
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

type Result struct {
	Code string
	// Nil means the provider may have billed the request without returning usage.
	Cost *int64
}

func Review(ctx context.Context, client *http.Client, key, model string, features []byte) Result {
	m, ok := Lookup(model)
	if !ok {
		return Result{Code: "MODEL_UNAVAILABLE"}
	}
	instruction := "Review a simulated Solana spot entry that passed the local strategy. Weigh flow, concentration, liquidity and momentum. Reply only PASS to continue or WAIT to skip. Use WAIT when evidence is insufficient."
	input := string(features)
	if len(features) == 0 {
		instruction = "This is a connection test. Reply only PASS."
		input = "Test"
	}
	// Keeping visible text below 1,024 bytes also keeps GPT-5.6+ below
	// its cache-write threshold. The reservation includes message framing.
	if len(instruction)+len(input) > 896 {
		return Result{Code: "INVALID_INPUT"}
	}
	if !m.usesReasoning() {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
	}
	path := "chat/completions"
	payload := map[string]any{"model": model, "store": false, "service_tier": "default"}
	if m.responsesOnly {
		path = "responses"
		payload["instructions"] = instruction
		payload["input"] = input
		payload["max_output_tokens"] = m.outputLimit()
		payload["reasoning"] = map[string]string{"effort": m.effort}
	} else {
		role := "system"
		if m.effort != "" {
			role = "developer"
			payload["reasoning_effort"] = m.effort
		}
		payload["messages"] = []map[string]string{{"role": role, "content": instruction}, {"role": "user", "content": input}}
		payload["max_completion_tokens"] = m.outputLimit()
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return Result{Code: "INVALID_INPUT"}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://api.openai.com/v1/"+path, bytes.NewReader(body))
	if err != nil {
		return Result{Code: "OPENAI_UNAVAILABLE"}
	}
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return Result{Code: "OPENAI_UNAVAILABLE"}
	}
	defer resp.Body.Close()
	zero := int64(0)
	switch resp.StatusCode {
	case 401:
		return Result{"KEY_REJECTED", &zero}
	case 403, 404:
		return Result{"MODEL_UNAVAILABLE", &zero}
	case 429:
		return Result{"OPENAI_LIMIT", &zero}
	case 400:
		return Result{"REQUEST_REJECTED", &zero}
	}
	if resp.StatusCode != 200 {
		return Result{Code: "OPENAI_UNAVAILABLE"}
	}
	decoder := json.NewDecoder(io.LimitReader(resp.Body, 128<<10))
	if m.responsesOnly {
		return m.readResponse(decoder)
	}
	return m.readChat(decoder)
}

type tokenDetails struct {
	Cached int64 `json:"cached_tokens"`
}

func (m Model) readChat(decoder *json.Decoder) Result {
	var data struct {
		Choices []struct {
			Finish  string                   `json:"finish_reason"`
			Message struct{ Content string } `json:"message"`
		} `json:"choices"`
		Usage struct {
			Input   int64        `json:"prompt_tokens"`
			Output  int64        `json:"completion_tokens"`
			Details tokenDetails `json:"prompt_tokens_details"`
		} `json:"usage"`
	}
	if decoder.Decode(&data) != nil {
		return Result{Code: "INVALID_REPLY"}
	}
	var answer string
	if len(data.Choices) == 1 && data.Choices[0].Finish == "stop" {
		answer = data.Choices[0].Message.Content
	}
	return m.result(answer, data.Usage.Input, data.Usage.Details.Cached, data.Usage.Output)
}

func (m Model) readResponse(decoder *json.Decoder) Result {
	var data struct {
		Status string
		Output []struct {
			Type, Role string
			Content    []struct{ Type, Text string }
		}
		Usage struct {
			Input   int64        `json:"input_tokens"`
			Output  int64        `json:"output_tokens"`
			Details tokenDetails `json:"input_tokens_details"`
		}
	}
	if decoder.Decode(&data) != nil {
		return Result{Code: "INVALID_REPLY"}
	}
	var answer strings.Builder
	if data.Status == "completed" {
		for _, item := range data.Output {
			if item.Type != "message" || item.Role != "assistant" {
				continue
			}
			for _, part := range item.Content {
				if part.Type == "output_text" {
					answer.WriteString(part.Text)
				}
			}
		}
	}
	return m.result(answer.String(), data.Usage.Input, data.Usage.Details.Cached, data.Usage.Output)
}

func (m Model) result(answer string, input, cached, output int64) Result {
	result := Result{Code: "INVALID_REPLY"}
	if input > 0 && cached >= 0 && cached <= input && output >= 0 {
		cost := (input-cached)*m.price.input + cached*m.price.cached + output*m.price.output
		result.Cost = &cost
	}
	switch reply := strings.TrimSpace(answer); reply {
	case "PASS", "WAIT":
		result.Code = reply
	}
	return result
}
