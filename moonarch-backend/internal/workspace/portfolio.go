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

// AR-S1 executes locally. This build has no metered inference transport.
type AIBudget struct {
	CloudEnabled bool   `json:"cloudEnabled"`
	DailyUSD     string `json:"dailyUsd"`
	MonthlyUSD   string `json:"monthlyUsd"`
	Requests     int64  `json:"requests"`
	SpentUSD     string `json:"spentUsd"`
}

func PaperBudget() AIBudget {
	return AIBudget{DailyUSD: "0.20", MonthlyUSD: "5.00", SpentUSD: "0.00"}
}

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
	Rows           json.RawMessage `json:"rows"`
	Recent         json.RawMessage `json:"recent"`
	Ledger         json.RawMessage `json:"ledger"`
	History        json.RawMessage `json:"history"`
	Decisions      json.RawMessage `json:"decisions"`
	Fault          string          `json:"fault"`
	Heartbeat      *time.Time      `json:"heartbeat"`
	Recovered      *time.Time      `json:"recoveredAt"`
	Audit          *time.Time      `json:"auditAt"`
	LocalDecisions int64           `json:"localDecisions"`
	Budget         AIBudget        `json:"budget"`
}

type PaperGrowth struct {
	ModelSupport         *TrainingSupport `json:"modelSupport,omitempty"`
	SettledEquity        int64            `json:"settledEquity,string"`
	NextEntry            int64            `json:"nextEntry,string"`
	ProfitTargetMin      int64            `json:"profitTargetMin,string"`
	ProfitTargetMax      int64            `json:"profitTargetMax,string"`
	Milestone            int64            `json:"milestone,string"`
	SlotsUsed            int              `json:"slotsUsed"`
	SlotsLimit           int              `json:"slotsLimit"`
	ClosedPositions      int              `json:"closedPositions"`
	PositionsAtTarget    int              `json:"positionsAtTarget"`
	PositionsAboveTarget int              `json:"positionsAboveTarget"`
}

type TrainingSupport struct {
	HasModel  bool `json:"hasModel"`
	Eligible  int  `json:"eligible"`
	HasBounds bool `json:"hasBounds"`
}

func (s Store) Portfolio(ctx context.Context, session string) (Portfolio, error) {
	p := Portfolio{Session: session, AsOf: time.Now().UTC(), State: "OBSERVING", Rows: json.RawMessage("[]"), Recent: json.RawMessage("[]"), Ledger: json.RawMessage("[]"), History: json.RawMessage("[]"), Decisions: json.RawMessage("[]")}
	p.Budget = PaperBudget()
	tx, err := s.DB.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return p, err
	}
	defer tx.Rollback()
	err = tx.QueryRowContext(ctx, "SELECT mode FROM workspace_sessions WHERE id=$1", session).Scan(&p.Mode)
	if errors.Is(err, sql.ErrNoRows) {
		return p, ErrSession
	}
	if err != nil {
		return p, err
	}
	if p.Mode == "SHADOW" {
		return p, tx.Commit()
	}
	growth := PaperGrowth{ProfitTargetMin: 5_000_000, ProfitTargetMax: 10_000_000, Milestone: 100_000_000}
	err = tx.QueryRowContext(ctx, `SELECT e.strategy,e.state,e.version,e.fault,e.exit_heartbeat,e.recovered_at,e.last_audit,
 b.cash::text,b.reserve::text,b.fees::text,b.realized::text,b.expenses::text,
 cap.equity::text,cap.exposure::text,cl.closed,(SELECT count(*) FROM paper_decisions),coalesce((SELECT max(sequence) FROM paper_events),0),
 cap.settled,cap.next_entry,cap.slots,cap.slot_limit,cl.at_target,cl.above_target
 FROM paper_engine e JOIN paper_balances b USING(session_id) JOIN paper_capacity cap USING(session_id)
 CROSS JOIN LATERAL (SELECT count(*) closed,count(*) FILTER(WHERE realized BETWEEN $2 AND $3) at_target,
 count(*) FILTER(WHERE realized>$3) above_target FROM paper_positions WHERE session_id=e.session_id AND state='CLOSED') cl
 WHERE e.session_id=$1`, session, growth.ProfitTargetMin, growth.ProfitTargetMax).Scan(&p.Strategy, &p.State, &p.Version, &p.Fault, &p.Heartbeat, &p.Recovered, &p.Audit, &p.Cash, &p.Reserve, &p.Fees, &p.Realized, &p.Expenses, &p.Equity, &p.Exposure, &p.Closed, &p.LocalDecisions, &p.Sequence, &growth.SettledEquity, &growth.NextEntry, &growth.SlotsUsed, &growth.SlotsLimit, &growth.PositionsAtTarget, &growth.PositionsAboveTarget)
	if err != nil {
		return p, err
	}
	p.Active = growth.SlotsUsed
	growth.ClosedPositions = p.Closed
	if p.Strategy == paper.CandidatePolicy {
		var support TrainingSupport
		err = tx.QueryRowContext(ctx, `SELECT coalesce((artifact->>'eligibleTraining')::int,0),
    coalesce(jsonb_typeof(artifact->'coverage')='object' AND artifact->'coverage'<>'{}'::jsonb,false)
   FROM research_runs WHERE report#>>'{manifest,policy}'=$1 AND created_at<=now()
   ORDER BY screen_through DESC,quote_through DESC,created_at DESC,id DESC LIMIT 1`, p.Strategy).Scan(&support.Eligible, &support.HasBounds)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return p, err
		}
		support.HasModel = err == nil
		growth.ModelSupport = &support
	}
	p.Growth = &growth
	for _, set := range []struct {
		out   *json.RawMessage
		query string
	}{
		{&p.Rows, `SELECT payload AS row FROM paper_strategy_positions WHERE state<>'CLOSED' ORDER BY id`},
		{&p.Recent, `SELECT payload AS row FROM paper_strategy_positions WHERE state='CLOSED' ORDER BY closed_at DESC LIMIT 5`},
		{&p.Ledger, `SELECT jsonb_build_object('id',id::text,'position',position_id::text,'side',side,'cash',cash_delta::text,'reserve',reserve_delta::text,'feeBuffer',fee_delta::text,'fee',fee_cost::text,'quantity',token_delta::text,'net',realized::text,'at',posted_at) row FROM paper_ledger ORDER BY id DESC LIMIT 10`},
		{&p.Decisions, `SELECT jsonb_build_object('screen',screen_id::text,'action',action,'policy',policy,'researchRun',research_run,'score',score,'reason',reason,'components',components,'at',observed_at) row FROM paper_decisions ORDER BY observed_at DESC LIMIT 8`},
		{&p.History, `SELECT jsonb_build_object('at',observed_at,'price',(equity_units/1000000.0)::text) row FROM (SELECT observed_at,equity_units FROM paper_events ORDER BY sequence DESC LIMIT 300) h ORDER BY observed_at`},
	} {
		var raw []byte
		err = tx.QueryRowContext(ctx, "SELECT coalesce(jsonb_agg(row),'[]') FROM ("+set.query+") x").Scan(&raw)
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
 SELECT position_id,row_data,count(*) OVER() FROM latest WHERE ((row_data->>'state'='CLOSED')=$3)`
	rows, err := s.DB.QueryContext(ctx, "SELECT * FROM ("+latest+") p WHERE ($4::bigint=0 OR position_id<$4) ORDER BY position_id DESC LIMIT 11", session, p.Through, stage == "CLOSED", after)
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
