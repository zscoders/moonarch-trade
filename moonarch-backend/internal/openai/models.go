package openai

import "time"

const maxInput = 1500
const ReviewTimeout = 48 * time.Second

// Standard short-context text rates in USD nanodollars per token.
// Source: https://developers.openai.com/api/docs/pricing (2026-12-09).
type rates struct{ input, cached, output int64 }

type Model struct {
	id            string
	price         rates
	effort        string
	responsesOnly bool
}

// Canonical text model IDs, newest first. The UI, validation, request format
// and budget reservation all use this catalog.
var catalog = []Model{
	{"gpt-6.2-astra", rates{8000, 400, 40000}, "low", false},
	{"gpt-6.2-sol", rates{2000, 100, 10000}, "low", false},
	{"gpt-6.1-sol", rates{2000, 100, 10000}, "low", false},
	{"gpt-6.1-terra", rates{1000, 50, 5000}, "none", false},
	{"gpt-6-astra", rates{10000, 1000, 50000}, "low", false},
	{"gpt-6-sol", rates{2000, 200, 10000}, "none", false},
	{"gpt-6-luna", rates{100, 10, 500}, "none", false},
	{"gpt-5.6-sol", rates{5000, 500, 30000}, "none", false},
	{"gpt-5.6-terra", rates{2000, 200, 12000}, "none", false},
	{"gpt-5.6-luna", rates{200, 20, 1200}, "none", false},
	{"gpt-5.5", rates{5000, 500, 30000}, "none", false},
	{"gpt-5.5-pro", rates{30000, 30000, 180000}, "medium", true},
	{"gpt-5.4", rates{2500, 250, 15000}, "none", false},
	{"gpt-5.4-pro", rates{30000, 30000, 180000}, "medium", true},
	{"gpt-5.4-mini", rates{750, 75, 4500}, "none", false},
	{"gpt-5.4-nano", rates{200, 20, 1250}, "none", false},
	{"gpt-5.3-codex", rates{1750, 175, 14000}, "low", true},
	{"gpt-5.2", rates{1750, 175, 14000}, "none", false},
	{"gpt-5.2-pro", rates{21000, 21000, 168000}, "medium", true},
	{"gpt-5.1", rates{1250, 125, 10000}, "none", false},
	{"gpt-5", rates{1250, 125, 10000}, "minimal", false},
	{"gpt-5-pro", rates{15000, 15000, 120000}, "high", true},
	{"gpt-5-mini", rates{250, 25, 2000}, "minimal", false},
	{"gpt-5-nano", rates{50, 5, 400}, "minimal", false},
	{"gpt-4.1", rates{2000, 500, 8000}, "", false},
	{"gpt-4.1-mini", rates{400, 100, 1600}, "", false},
	{"gpt-4o", rates{2500, 1250, 10000}, "", false},
	{"gpt-4o-mini", rates{150, 75, 600}, "", false},
}

func Models() []string {
	ids := make([]string, len(catalog))
	for i, m := range catalog {
		ids[i] = m.id
	}
	return ids
}

func Lookup(id string) (Model, bool) {
	for _, m := range catalog {
		if m.id == id {
			return m, true
		}
	}
	return Model{}, false
}

func (m Model) usesReasoning() bool { return m.effort != "" && m.effort != "none" }

func (m Model) outputLimit() int64 {
	if !m.usesReasoning() {
		return 32
	}
	// Reasoning tokens count against the same ceiling as the visible decision.
	return 300
}

func (m Model) Reservation() int64 {
	return maxInput*m.price.input + m.outputLimit()*m.price.output
}
