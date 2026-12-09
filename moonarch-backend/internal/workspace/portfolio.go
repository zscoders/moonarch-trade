package workspace

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"moonarch-backend/internal/paper"
)

var ErrSession = errors.New("unknown workspace session")

type AIBudget struct {
	CloudEnabled bool   `json:"cloudEnabled"`
	DailyUSD     string `json:"dailyUsd"`
	MonthlyUSD   string `json:"monthlyUsd"`
	Requests     int64  `json:"requests"`
	ReservedUSD  string `json:"reservedUsd"`
	SpentUSD     string `json:"spentUsd"`
}

func readAIBudget(ctx context.Context, q interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}) (AIBudget, error) {
	b := AIBudget{DailyUSD: "0.20", MonthlyUSD: "5.00"}
	err := q.QueryRowContext(ctx, `SELECT enabled,u.requests,u.spent,u.reserved FROM ai_integration
		CROSS JOIN LATERAL (SELECT count(*) requests,
		round(coalesce(sum(spent_nusd),0)/1000000000.0,8)::text spent,
		round(coalesce(sum(reserved_nusd) FILTER(WHERE spent_nusd IS NULL),0)/1000000000.0,8)::text reserved
		FROM ai_reviews WHERE started_at>=`+monthStart+`) u WHERE singleton`).Scan(&b.CloudEnabled, &b.Requests, &b.SpentUSD, &b.ReservedUSD)
	return b, err
}

func (s Store) AIBudget(ctx context.Context) (AIBudget, error) { return readAIBudget(ctx, s.DB) }

type Portfolio struct {
	Growth         *PaperGrowth `json:"growth,omitempty"`
	Strategy       string       `json:"strategy,omitempty"`
	Session        string       `json:"sessionId"`
	Mode           string       `json:"mode"`
	State          string       `json:"state"`
	Version        int64        `json:"version,string"`
	Sequence       int64        `json:"sequence,string"`
	AsOf           time.Time    `json:"asOf"`
	Cash           *string      `json:"cash"`
	Reserve        *string      `json:"reserve"`
	Fees           *string      `json:"feeReserve"`
	Equity         *string      `json:"equity"`
	Realized       *string      `json:"realized"`
	Expenses       *string      `json:"fees"`
	Exposure       *string      `json:"exposure"`
	Active, Closed int
	Rows           json.RawMessage `json:"rows,omitempty"`
	Recent         json.RawMessage `json:"recent,omitempty"`
	Ledger         json.RawMessage `json:"ledger,omitempty"`
	History        json.RawMessage `json:"history,omitempty"`
	Decisions      json.RawMessage `json:"decisions,omitempty"`
	Fault          string          `json:"fault"`
	Heartbeat      *time.Time      `json:"heartbeat"`
	Recovered      *time.Time      `json:"recoveredAt"`
	Audit          *time.Time      `json:"auditAt"`
	LocalDecisions int64           `json:"localDecisions"`
	Budget         AIBudget        `json:"budget"`
}

type PaperGrowth struct {
	ReturnTargetPct      int               `json:"returnTargetPct,omitempty"`
	MaxReturnMultiple    int               `json:"maxReturnMultiple,omitempty"`
	ReturnProfileClosed  int               `json:"returnProfileClosed"`
	ReturnTargetHits     int               `json:"returnTargetHits"`
	ModelSupport         *TrainingSupport  `json:"modelSupport,omitempty"`
	ModelPerformance     *ModelPerformance `json:"modelPerformance,omitempty"`
	SettledEquity        int64             `json:"settledEquity,string"`
	NextEntry            int64             `json:"nextEntry,string"`
	ProfitTargetMin      int64             `json:"profitTargetMin,string"`
	ProfitTargetMax      int64             `json:"profitTargetMax,string"`
	Milestone            int64             `json:"milestone,string"`
	SlotsUsed            int               `json:"slotsUsed"`
	SlotsLimit           int               `json:"slotsLimit"`
	ClosedPositions      int               `json:"closedPositions"`
	PositionsAtTarget    int               `json:"positionsAtTarget"`
	PositionsAboveTarget int               `json:"positionsAboveTarget"`
}

type TrainingSupport struct {
	HasModel    bool `json:"hasModel"`
	Eligible    int  `json:"eligible"`
	HasBounds   bool `json:"hasBounds"`
	TrialProbes int  `json:"trialProbes"`
}

type ModelPerformance struct {
	Open   int   `json:"open"`
	Closed int   `json:"closed"`
	Wins   int   `json:"wins"`
	Net    int64 `json:"net,string"`
}

// Enrich only the positions on the requested page. Use the entry screen and the
// last pool screen recorded by the exit quote time, including for historical pages.
const positionMarkets = ` LEFT JOIN paper_positions entry ON entry.id=(p.payload->>'id')::bigint
 LEFT JOIN token_security_snapshots origin ON origin.id=(p.payload->>'screen')::bigint
 LEFT JOIN LATERAL (
   SELECT jsonb_object_agg(ref.field, jsonb_build_object('usd', e.pair->'marketCap', 'at', e."pairAt")) AS markets
   FROM (VALUES ('entryMarket', origin.id), ('exitMarket', (
     SELECT id FROM token_security_snapshots
     WHERE discovery=origin.discovery AND observed_at<=(p.payload->>'valuedAt')::timestamptz
     ORDER BY id DESC LIMIT 1
   ))) ref(field,screen_id)
   JOIN token_security_snapshots s ON s.id=ref.screen_id
   CROSS JOIN LATERAL jsonb_to_record(s.evidence) e(pair jsonb, "pairAt" timestamptz, issues jsonb)
   WHERE coalesce(e.issues->>'dex','')='' AND s.mint=p.payload->>'mint'
     AND e.pair->>'chainId'='solana' AND e.pair#>>'{baseToken,address}'=s.mint
     AND e.pair->>'pairAddress'=s.report->>'pool' AND e.pair->>'dexId'=s.report->>'dex'
     AND jsonb_typeof(e.pair->'marketCap')='number' AND (e.pair->'marketCap')>'0'::jsonb
     AND e."pairAt" BETWEEN s.observed_at-interval '90 seconds' AND s.observed_at
 ) caps ON true`

const positionPayload = `p.payload || coalesce(caps.markets,'{}'::jsonb) || jsonb_strip_nulls(jsonb_build_object('entryCapUsd',entry.entry_cap_usd))`

func (s Store) Portfolio(ctx context.Context, session string) (Portfolio, error) {
	p := Portfolio{Session: session, AsOf: time.Now().UTC(), State: "OBSERVING", Rows: json.RawMessage("[]"), Recent: json.RawMessage("[]"), Ledger: json.RawMessage("[]"), History: json.RawMessage("[]"), Decisions: json.RawMessage("[]")}
	tx, err := s.DB.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return p, err
	}
	defer tx.Rollback()
	p.Budget, err = readAIBudget(ctx, tx)
	if err != nil {
		return p, err
	}
	err = tx.QueryRowContext(ctx, "SELECT mode FROM workspace_sessions WHERE id=$1", session).Scan(&p.Mode)
	if errors.Is(err, sql.ErrNoRows) {
		return p, ErrSession
	}
	if err != nil {
		return p, err
	}
	growth := PaperGrowth{ProfitTargetMin: 5_000_000, ProfitTargetMax: 10_000_000, Milestone: 100_000_000, ReturnTargetPct: paperTargetPct, MaxReturnMultiple: maxReturnMultiple}
	err = tx.QueryRowContext(ctx, `SELECT e.strategy,e.state,e.version,e.fault,e.exit_heartbeat,e.recovered_at,e.last_audit,
 b.cash::text,b.reserve::text,b.fees::text,b.realized::text,b.expenses::text,
 cap.equity::text,cap.exposure::text,cl.closed,(SELECT count(*) FROM paper_decisions WHERE session_id=$1),coalesce((SELECT max(sequence) FROM paper_events WHERE session_id=$1),0),
 cap.settled,cap.next_entry,cap.slots,cap.slot_limit,cl.at_target,cl.above_target,cl.return_closed,cl.return_hits
 FROM paper_engine e JOIN paper_balances b USING(session_id) JOIN paper_capacity cap USING(session_id)
 CROSS JOIN LATERAL (SELECT count(*) closed,count(*) FILTER(WHERE pos.realized BETWEEN $2 AND $3) at_target,
 count(*) FILTER(WHERE pos.realized>$3) above_target, count(*) FILTER(WHERE exit_profile IN ($4,$6)) return_closed,
 count(*) FILTER(WHERE exit_profile IN ($4,$6) AND pos.realized::numeric*100>=(entry_notional+buy.fee_cost)*$5::int) return_hits
 FROM paper_positions pos LEFT JOIN paper_ledger buy ON buy.position_id=pos.id AND buy.side='BUY'
 WHERE pos.session_id=e.session_id AND state='CLOSED') cl
 WHERE e.session_id=$1`, session, growth.ProfitTargetMin, growth.ProfitTargetMax, exitReturnProfile, paperTargetPct, exitAdaptiveProfile).Scan(&p.Strategy, &p.State, &p.Version, &p.Fault, &p.Heartbeat, &p.Recovered, &p.Audit, &p.Cash, &p.Reserve, &p.Fees, &p.Realized, &p.Expenses, &p.Equity, &p.Exposure, &p.Closed, &p.LocalDecisions, &p.Sequence, &growth.SettledEquity, &growth.NextEntry, &growth.SlotsUsed, &growth.SlotsLimit, &growth.PositionsAtTarget, &growth.PositionsAboveTarget, &growth.ReturnProfileClosed, &growth.ReturnTargetHits)
	if err != nil {
		return p, err
	}
	p.Active = growth.SlotsUsed
	growth.ClosedPositions = p.Closed
	if p.Strategy == paper.CandidatePolicy {
		var support TrainingSupport
		err = tx.QueryRowContext(ctx, `SELECT coalesce((artifact->>'eligibleTraining')::int,0),
    coalesce(jsonb_typeof(artifact->'coverage')='object' AND artifact->'coverage'<>'{}'::jsonb,false),
    coalesce((artifact#>>'{paperTrial,probes}')::int,0)
   FROM (SELECT coalesce(
     (SELECT c.artifact FROM paper_model_activations a JOIN paper_model_checkpoints c USING(run_id)
      WHERE $2='PAPER' AND a.activated_at<=now() ORDER BY a.activated_at DESC LIMIT 1),
     (SELECT artifact FROM research_runs WHERE report#>>'{manifest,policy}'=$1 AND created_at<=now()
      ORDER BY screen_through DESC,quote_through DESC,created_at DESC,id DESC LIMIT 1)
   ) AS artifact) selected WHERE artifact IS NOT NULL`, p.Strategy, p.Mode).Scan(&support.Eligible, &support.HasBounds, &support.TrialProbes)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return p, err
		}
		support.HasModel = err == nil
		growth.ModelSupport = &support
		var performance ModelPerformance
		err = tx.QueryRowContext(ctx, `SELECT count(*) FILTER(WHERE p.state<>'CLOSED'),
 count(*) FILTER(WHERE p.state='CLOSED'), count(*) FILTER(WHERE p.state='CLOSED' AND p.realized>0),
 coalesce(sum(p.realized) FILTER(WHERE p.state='CLOSED'),0)
 FROM paper_positions p JOIN paper_decisions d USING(session_id,screen_id)
 WHERE p.session_id=$1 AND d.policy=$2 AND d.action='BUY' AND coalesce(d.checkpoint_run,d.research_run) IS NOT NULL`,
			session, p.Strategy).Scan(&performance.Open, &performance.Closed, &performance.Wins, &performance.Net)
		if err != nil {
			return p, err
		}
		growth.ModelPerformance = &performance
	}
	p.Growth = &growth
	for _, set := range []struct {
		out   *json.RawMessage
		query string
	}{
		{&p.Rows, `SELECT ` + positionPayload + ` AS row FROM paper_strategy_positions p ` + positionMarkets + ` WHERE p.session_id=$1 AND p.state<>'CLOSED' ORDER BY p.id`},
		{&p.Recent, `SELECT ` + positionPayload + ` AS row FROM (SELECT payload,closed_at FROM paper_strategy_positions WHERE session_id=$1 AND state='CLOSED' ORDER BY closed_at DESC LIMIT 5) p ` + positionMarkets + ` ORDER BY p.closed_at DESC`},
		{&p.Ledger, `SELECT jsonb_build_object('id',id::text,'position',position_id::text,'side',side,'cash',cash_delta::text,'reserve',reserve_delta::text,'feeBuffer',fee_delta::text,'fee',fee_cost::text,'quantity',token_delta::text,'net',realized::text,'at',posted_at) row FROM paper_ledger WHERE position_id IN (SELECT id FROM paper_positions WHERE session_id=$1) ORDER BY id DESC LIMIT 10`},
		{&p.Decisions, `SELECT jsonb_build_object('screen',screen_id::text,'action',action,'policy',policy,'researchRun',coalesce(checkpoint_run,research_run),'aiModel',ai_model,'score',score,'reason',reason,'components',components,'at',observed_at) row FROM paper_decisions WHERE session_id=$1 ORDER BY observed_at DESC LIMIT 8`},
		{&p.History, `SELECT jsonb_build_object('at',observed_at,'price',(equity_units/1000000.0)::text) row FROM (SELECT observed_at,equity_units FROM paper_events WHERE session_id=$1 ORDER BY sequence DESC LIMIT 300) h ORDER BY observed_at`},
	} {
		var raw []byte
		err = tx.QueryRowContext(ctx, "SELECT coalesce(jsonb_agg(row),'[]') FROM ("+set.query+") x", session).Scan(&raw)
		if err != nil {
			return p, err
		}
		*set.out = raw
	}
	return p, tx.Commit()
}

type TradePage struct {
	Through int64             `json:"through,string"`
	Next    int64             `json:"next,string"`
	Count   int               `json:"count"`
	More    bool              `json:"more"`
	Rows    []json.RawMessage `json:"rows"`
}

func (s Store) TradePage(ctx context.Context, session, stage string, after int64, through *int64) (TradePage, error) {
	p := TradePage{Rows: []json.RawMessage{}}
	var mode string
	err := s.DB.QueryRowContext(ctx, `SELECT mode,coalesce((SELECT max(sequence) FROM paper_events WHERE session_id=$1),0) FROM workspace_sessions WHERE id=$1`, session).Scan(&mode, &p.Through)
	if errors.Is(err, sql.ErrNoRows) {
		return p, ErrSession
	}
	if err != nil {
		return p, err
	}
	if through != nil {
		if *through > p.Through || *through < 0 {
			return p, ErrCursor
		}
		p.Through = *through
	}
	const latest = `WITH latest AS (SELECT DISTINCT ON(position_id) position_id,row_data FROM paper_events WHERE session_id=$1 AND sequence<=$2 AND position_id IS NOT NULL ORDER BY position_id,sequence DESC)
 SELECT position_id,row_data AS payload,count(*) OVER() AS total FROM latest WHERE ((row_data->>'state'='CLOSED')=$3)`
	const page = "SELECT * FROM (" + latest + ") items WHERE ($4::bigint=0 OR position_id<$4) ORDER BY position_id DESC LIMIT 11"
	rows, err := s.DB.QueryContext(ctx, "SELECT p.position_id,"+positionPayload+",p.total FROM ("+page+") p "+positionMarkets+" ORDER BY p.position_id DESC", session, p.Through, stage == "CLOSED", after)
	if err != nil {
		return p, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var b []byte
		if err = rows.Scan(&id, &b, &p.Count); err != nil {
			return p, err
		}
		if len(p.Rows) == 10 {
			p.More = true
			break
		}
		p.Rows = append(p.Rows, b)
		p.Next = id
	}
	return p, rows.Err()
}
