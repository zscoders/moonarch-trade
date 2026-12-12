package workspace

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"moonarch-backend/internal/shield"
)

// Each engine serializes its own writes. Independent watermarks prevent a slower
// transaction on one book from being skipped when another book commits first.
type AgentCursor [11]int64 // five decision/fill pairs, then the shared scanner

func ParseAgentCursor(s string) (AgentCursor, error) {
	var c AgentCursor
	parts := strings.Split(s, ".")
	// Existing clients resume with ten book watermarks and no scanner cursor.
	if (len(parts) != len(c) && len(parts) != 10) || len(s) > 220 {
		return c, ErrCursor
	}
	for i, p := range parts {
		n, err := strconv.ParseInt(p, 10, 64)
		if err != nil || n < 0 {
			return c, ErrCursor
		}
		c[i] = n
	}
	return c, nil
}
func (c AgentCursor) String() string {
	parts := make([]string, len(c))
	for i, v := range c {
		parts[i] = strconv.FormatInt(v, 10)
	}
	return strings.Join(parts, ".")
}

type AgentEvent struct {
	Score        *int      `json:"score,omitempty"`
	SignalReason string    `json:"signalReason,omitempty"`
	Screen       string    `json:"screen"`
	ID           string    `json:"id"`
	Policy       string    `json:"policy"`
	Kind         string    `json:"kind"`
	Action       string    `json:"action"`
	Mint         string    `json:"mint"`
	Pool         string    `json:"pool"`
	Symbol       string    `json:"symbol"`
	Reason       string    `json:"reason"`
	At           time.Time `json:"at"`
	Net          *int64    `json:"net"`
}

const agentPageSize = 16

// Read a bounded tail on first connect and drain forward on resume. Pending
// positions have no ledger receipt and never produce a fill marker.
func (s Store) AgentEvents(ctx context.Context, cursor AgentCursor, initial bool) ([]AgentEvent, AgentCursor, bool, error) {
	order := "ASC"
	if initial {
		order = "DESC"
	}
	rows, err := s.DB.QueryContext(ctx, `WITH books AS (
 SELECT session_id,strategy,(row_number() OVER(ORDER BY mode))::int slot
 FROM paper_engine WHERE mode IN `+agentModes+`)
 SELECT b.slot,b.strategy,x.seq,x.kind,x.action,x.at,x.mint,x.pool,x.symbol,x.reason,x.net,x.score,x.signal,x.screen
 FROM books b CROSS JOIN LATERAL (
 (SELECT d.screen_id seq,'decision' kind,d.action,d.observed_at at,s.mint,s.report->>'pool' pool,
 s.report->>'symbol' symbol,d.reason,NULL::bigint net,d.score,coalesce(d.signal_reason,'') signal,d.screen_id::text screen
 FROM paper_decisions d JOIN token_security_snapshots s ON s.id=d.screen_id
 WHERE d.session_id=b.session_id AND d.screen_id>($1::bigint[])[2*b.slot-1]
 ORDER BY d.screen_id `+order+` LIMIT $2)
 UNION ALL
 (SELECT e.sequence,'fill',l.side,l.posted_at,p.mint,s.report->>'pool',p.symbol,
 CASE WHEN l.side='SELL' THEN p.exit_reason ELSE '' END,
 CASE WHEN l.side='SELL' THEN l.realized END,NULL::int,'',p.screen_id::text
 FROM paper_events e JOIN paper_positions p ON p.id=e.position_id AND p.session_id=e.session_id
 JOIN paper_ledger l ON l.position_id=p.id AND l.side=CASE WHEN e.kind='BUY_RECONCILED' THEN 'BUY' ELSE 'SELL' END
 JOIN token_security_snapshots s ON s.id=p.screen_id
 WHERE e.session_id=b.session_id AND e.kind IN ('BUY_RECONCILED','SELL_RECONCILED')
 AND e.sequence>($1::bigint[])[2*b.slot] ORDER BY e.sequence `+order+` LIMIT $2)) x`, cursor[:], agentPageSize)
	if err != nil {
		return nil, cursor, false, err
	}
	defer rows.Close()
	events := make([]AgentEvent, 0)
	counts := [10]int{}
	full := false
	for rows.Next() {
		var slot int
		var seq int64
		var evt AgentEvent
		var pool, symbol sql.NullString
		if err := rows.Scan(&slot, &evt.Policy, &seq, &evt.Kind, &evt.Action, &evt.At, &evt.Mint, &pool, &symbol, &evt.Reason, &evt.Net, &evt.Score, &evt.SignalReason, &evt.Screen); err != nil {
			return nil, cursor, false, err
		}
		index := (slot - 1) * 2
		if evt.Kind == "fill" {
			index++
		}
		evt.ID = fmt.Sprintf("%d.%d", index, seq)
		evt.Pool, evt.Symbol = pool.String, symbol.String
		cursor[index] = max(cursor[index], seq)
		counts[index]++
		full = full || counts[index] == agentPageSize
		events = append(events, evt)
	}
	sort.Slice(events, func(i, j int) bool {
		if events[i].At.Equal(events[j].At) {
			return events[i].ID < events[j].ID
		}
		return events[i].At.Before(events[j].At)
	})
	return events, cursor, full && !initial, rows.Err()
}

// AgentQuoteHistory supplies a clearly labelled sampled chart if exchange OHLC
// is unavailable. Use observed USDC buy quotes and the mint's recorded decimals.
type AgentQuotePoint struct {
	Time  int64   `json:"time"`
	Price float64 `json:"price"`
}

func (s Store) AgentQuoteHistory(ctx context.Context, mint, pool string) ([]AgentQuotePoint, error) {
	rows, err := s.DB.QueryContext(ctx, `WITH recent AS MATERIALIZED (
 SELECT id,evidence FROM token_security_snapshots WHERE mint=$1 AND report->>'pool'=$2
 AND observed_at>now()-interval '2 hours' ORDER BY id DESC LIMIT 360
 ), quotes AS (
 SELECT id,evidence#>'{quotes,0,order}' q,evidence#>>'{quotes,0,receivedAt}' AS quoted_at,
 evidence#>>ARRAY['chain','values',$1,'data','parsed','info','decimals'] decimals FROM recent
 )
 SELECT floor(extract(epoch FROM quoted_at::timestamptz))::bigint,
 (q->>'InAmount')::float8/1e6*power(10::float8,decimals::int)/(q->>'OutAmount')::float8
 FROM quotes WHERE q->>'InputMint'=$3 AND q->>'OutputMint'=$1 AND quoted_at IS NOT NULL
 AND quoted_at::timestamptz BETWEEN now()-interval '2 hours' AND now() AND decimals~'^[0-9]{1,2}$'
 AND q->>'InAmount'~'^[1-9][0-9]{0,19}$' AND q->>'OutAmount'~'^[1-9][0-9]{0,19}$'
 ORDER BY quoted_at::timestamptz,id`, mint, pool, shield.USDC)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	points := make([]AgentQuotePoint, 0)
	for rows.Next() {
		var p AgentQuotePoint
		if err := rows.Scan(&p.Time, &p.Price); err != nil {
			return nil, err
		}
		points = append(points, p)
	}
	return points, rows.Err()
}

// AgentChartPair binds the subscription to the exact pair seen by the screener.
func (s Store) AgentChartPair(ctx context.Context, mint, pool string) (shield.Pair, error) {
	var raw []byte
	err := s.DB.QueryRowContext(ctx, `SELECT evidence->'pair' FROM token_security_snapshots
 WHERE mint=$1 AND report->>'pool'=$2 ORDER BY id DESC LIMIT 1`, mint, pool).Scan(&raw)
	var p shield.Pair
	if err == nil {
		err = json.Unmarshal(raw, &p)
	}
	if err == nil && (p.ChainID != "solana" || p.PairAddress != pool || p.BaseToken.Address != mint || !shield.ValidKey(p.QuoteToken.Address)) {
		return p, sql.ErrNoRows
	}
	return p, err
}
