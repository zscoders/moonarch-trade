package workspace

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"reflect"
	"time"

	"moonarch-backend/internal/paper"
	"moonarch-backend/internal/shield"
)

// ResearchCohort freezes discovery membership and the first successor per pool.
// Rule is used for evaluation only. The original report must verify first.
type ResearchCohort struct {
	From, Through, After int64
	Rule                 string
}

// ExportResearch produces a compact, chronological projection of immutable replay
// inputs. The trainer never reads mutable balances, current quotes or live trades.
func (s Store) ExportResearch(ctx context.Context, w io.Writer, screens, quotes int64, latestOnly bool) error {
	limit := 4096
	if latestOnly {
		limit = 16
	}
	return s.exportResearch(ctx, w, screens, quotes, limit, nil, "")
}

// ExportInferenceWindow includes prior screens for causal comparison. Exit
// observations are deliberately excluded from the inference input.
func (s Store) ExportInferenceWindow(ctx context.Context, w io.Writer, limit int) error {
	if limit < 1 || limit > 4096 {
		return ErrCursor
	}
	return s.exportResearch(ctx, w, -1, 0, limit, nil, "")
}

// ExportResearchRecentRule compares the same sixteen archived observations. It
// does not pair them with a later refresh or add present-day evidence.
func (s Store) ExportResearchRecentRule(ctx context.Context, w io.Writer, screens, quotes int64, rule string) error {
	if screens < 0 || quotes < 0 || !shield.SupportsVersion(rule) {
		return ErrCursor
	}
	return s.exportResearch(ctx, w, screens, quotes, 16, nil, rule)
}

func (s Store) ExportResearchCohort(ctx context.Context, w io.Writer, screens, quotes int64, cohort ResearchCohort) error {
	if cohort.From < 1 || cohort.Through < cohort.From || cohort.After < cohort.Through || screens < cohort.After || quotes < 0 || !shield.SupportsVersion(cohort.Rule) {
		return ErrCursor
	}
	return s.exportResearch(ctx, w, screens, quotes, 4096, &cohort, cohort.Rule)
}

func (s Store) exportResearch(ctx context.Context, w io.Writer, screens, quotes int64, limit int, cohort *ResearchCohort, rule string) error {
	tx, err := s.DB.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var sh, qh int64
	err = tx.QueryRowContext(ctx, "SELECT coalesce((SELECT max(id) FROM token_security_snapshots),0),coalesce((SELECT max(id) FROM research_exit_quotes),0)").Scan(&sh, &qh)
	if err != nil {
		return err
	}
	if screens < 0 {
		screens = sh
	}
	if quotes < 0 {
		quotes = qh
	}
	if screens > sh || quotes > qh {
		return ErrCursor
	}
	enc := json.NewEncoder(w)
	header := map[string]any{"schema": "ar-replay/1", "screenThrough": screens, "quoteThrough": quotes, "baseline": paper.Policy}
	if cohort != nil {
		header["cohortFrom"], header["cohortThrough"], header["afterScreen"] = cohort.From, cohort.Through, cohort.After
	}
	if rule != "" {
		header["evaluationRule"] = rule
	}
	if err = enc.Encode(header); err != nil {
		return err
	}
	selection := `SELECT * FROM token_security_snapshots WHERE id<=$1 ORDER BY id DESC LIMIT $3`
	args := []any{screens, quotes, limit}
	traceCondition := "p.report->>'verdict'='PASS'"
	if cohort != nil {
		selection = `SELECT pick.* FROM (SELECT DISTINCT discovery FROM token_security_snapshots WHERE id BETWEEN $3 AND $4) targets
		CROSS JOIN LATERAL (SELECT * FROM token_security_snapshots s WHERE s.discovery=targets.discovery AND s.id>$5 AND s.id<=$1 ORDER BY s.id LIMIT 1) pick`
		args = []any{screens, quotes, cohort.From, cohort.Through, cohort.After}
	}
	if rule != "" {
		traceCondition = "true"
	}
	rows, err := tx.QueryContext(ctx, `SELECT p.id,p.discovery,m.observed_at,m.payload,p.report,p.evidence - 'jupiterResponses',
 CASE WHEN `+traceCondition+` THEN
 (SELECT jsonb_agg(prev.tr) FROM (SELECT evidence->'trace' tr FROM token_security_snapshots WHERE discovery=p.discovery AND id<p.id AND observed_at<=p.observed_at AND evidence->'trace' IS NOT NULL ORDER BY id DESC LIMIT 256) prev)
 END,
 (SELECT jsonb_agg(jsonb_build_object('tick',q.tick,'at',q.observed_at,'quantity',q.quantity::text,'quote',q.quote,'issue',q.issue) ORDER BY q.tick) FROM research_exit_quotes q WHERE q.screen_id=p.id AND q.id<=$2)
 FROM (`+selection+`) p
 JOIN market_events m ON m.sequence=p.discovery ORDER BY p.observed_at,p.id`, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var c shield.Candidate
		var pair, rep, ev, traces, path []byte
		if err = rows.Scan(&id, &c.Sequence, &c.ObservedAt, &pair, &rep, &ev, &traces, &path); err != nil {
			return err
		}
		decodeDiscovery(&c, pair)
		var r shield.Report
		var e shield.Evidence
		if err = json.Unmarshal(rep, &r); err != nil {
			return err
		}
		if err = json.Unmarshal(ev, &e); err != nil {
			return err
		}
		verified := shield.SupportsVersion(r.RuleVersion) && reflect.DeepEqual(r, shield.EvaluateVersion(r.RuleVersion, c, e))
		originalRule, originalVerdict := r.RuleVersion, r.Verdict
		if rule != "" {
			r = shield.EvaluateVersion(rule, c, e)
		}
		smart := false
		if len(traces) > 0 {
			var hist []*shield.Trace
			if err = json.Unmarshal(traces, &hist); err != nil {
				return err
			}
			p := e.Pair
			current, ok := shield.SampleSwap(e.Trace, p.PairAddress, p.BaseToken.Address, p.QuoteToken.Address)
			if ok {
				var swaps []shield.WalletSwap
				for _, t := range hist {
					if sw, ok := shield.SampleSwap(t, p.PairAddress, p.BaseToken.Address, p.QuoteToken.Address); ok {
						swaps = append(swaps, sw)
					}
				}
				smart = paper.QualifiedBuyer(current, swaps)
			}
		}
		at := e.DecisionAt
		d := paper.Assess(r, e, smart, at)
		quantity, pairEligible := screeningProbe(e, r.Mint)
		type probe struct {
			Tick     int
			At       time.Time
			Quantity string
			Quote    *shield.Quote
			Issue    string
		}
		var probes []probe
		if len(path) > 0 {
			if err = json.Unmarshal(path, &probes); err != nil {
				return err
			}
		}
		outcomes := make([]map[string]any, 0, len(probes))
		for _, v := range probes {
			if v.Quantity != quantity {
				continue
			}
			proceeds := ""
			issue := v.Issue
			if v.Quote != nil {
				var ok bool
				proceeds, ok = paper.Minimum(*v.Quote, r.Mint, shield.USDC, quantity, v.At)
				if !ok {
					issue = "INVALID_OR_STALE"
				}
			}
			outcomes = append(outcomes, map[string]any{"tick": v.Tick, "at": v.At, "proceeds": proceeds, "issue": issue})
		}
		signal := ""
		if e.Trace != nil && len(e.Trace.Transaction.Signatures) > 0 {
			signal = e.Trace.Transaction.Signatures[0]
		}
		// Report features contain only metrics actually observed by the evaluator.
		features := r.Features
		if features == nil {
			features = map[string]float64{}
		}
		if e.Stats.ID == r.Mint && paper.Fresh(e.Stats.UpdatedAt, at, 5*time.Minute) && e.Stats.OrganicScore != nil {
			features["organicScore"] = *e.Stats.OrganicScore
		}
		if e.Issues["dex"] == "" && paper.Fresh(e.PairAt, at, 90*time.Second) && e.Pair.ChainID == "solana" && e.Pair.DexID == r.DEX && e.Pair.PairAddress == r.Pool && e.Pair.BaseToken.Address == r.Mint && e.Pair.QuoteToken.Address == c.Pair.QuoteToken.Address {
			for key, v := range map[string]*float64{"liquidityUsd": e.Pair.Liquidity.USD, "marketCap": e.Pair.MarketCap} {
				if v != nil {
					features[key] = *v
				}
			}
			for _, window := range []string{"m5", "h1", "h24"} {
				if n, ok := e.Pair.PriceChange[window]; ok {
					features["momentum_"+window] = n
				}
			}
			short, hour := e.Pair.Txns["m5"], e.Pair.Txns["h1"]
			if short.Buys != nil && short.Sells != nil && hour.Buys != nil && hour.Sells != nil &&
				*short.Buys >= 0 && *short.Sells >= 0 && *hour.Buys >= *short.Buys && *hour.Sells >= *short.Sells {
				total := float64(*hour.Buys) + float64(*hour.Sells)
				if total > 0 {
					features["txnShare5mOf1h"] = (float64(*short.Buys) + float64(*short.Sells)) / total
				}
			}
		} else {
			for _, key := range []string{"liquidityChangePct", "baseReserveChangePct", "quoteReserveChangePct", "countImbalance5m"} {
				delete(features, key)
			}
		}
		entryGate := verified && r.Verdict == "PASS" && pairEligible && d.InProfile()
		sampleEligible := verified && !d.InProfile() && paper.SampleProbe(r, e)
		if sampleEligible {
			signal = paper.SampleSignal(e)
		}
		record := map[string]any{"id": id, "pool": c.Sequence, "mint": r.Mint, "symbol": r.Symbol, "at": at, "verified": verified, "shield": r.Verdict, "entryGate": entryGate || sampleEligible, "simulationEligible": sampleEligible, "simulationScreen": shield.SimulationScreen(r), "quantity": quantity, "signal": signal, "s1": d.Reason == "QUALIFIED" && entryGate, "score": d.Score, "features": features, "path": outcomes}
		if paper.EarlyPool(e) {
			record["earlyPool"] = true
		}
		if rule != "" {
			record["archivedRule"], record["archivedVerdict"], record["evaluationRule"] = originalRule, originalVerdict, rule
			record["gates"] = r.Gates
		}
		if err = enc.Encode(record); err != nil {
			return fmt.Errorf("write replay: %w", err)
		}
	}
	if err = rows.Err(); err != nil {
		return err
	}
	rows.Close()
	return tx.Commit()
}

// screeningProbe verifies the archived one-USDC entry pair at decision time.
func screeningProbe(e shield.Evidence, mint string) (string, bool) {
	if len(e.Quotes) != 2 {
		return "", false
	}
	buy, sell := e.Quotes[0], e.Quotes[1]
	if sell.Parent != buy.Order.RequestID || sell.ReceivedAt.Before(buy.ReceivedAt) {
		return "", false
	}
	quantity, _ := paper.Minimum(buy, shield.USDC, mint, "1000000", e.DecisionAt)
	_, eligible := paper.EntryQuotes(buy, sell, mint, e.DecisionAt)
	return quantity, eligible
}
