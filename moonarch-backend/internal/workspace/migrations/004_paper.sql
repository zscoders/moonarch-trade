-- +goose Up
CREATE TABLE paper_engine (
 session_id uuid PRIMARY KEY REFERENCES workspace_sessions(id),
 mode text NOT NULL DEFAULT 'PAPER' CHECK(mode='PAPER'),
 state text NOT NULL DEFAULT 'STANDBY' CHECK(state IN ('STANDBY','RUNNING','PAUSED','EXIT_ONLY')),
 version bigint NOT NULL DEFAULT 1,
 recovered_at timestamptz, exit_heartbeat timestamptz, fault text NOT NULL DEFAULT '',
 last_audit timestamptz
);
INSERT INTO paper_engine(session_id) SELECT id FROM workspace_sessions WHERE mode='PAPER';
CREATE TABLE paper_positions (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 session_id uuid NOT NULL REFERENCES paper_engine(session_id),
 screen_id bigint NOT NULL UNIQUE REFERENCES token_security_snapshots(id),
 discovery bigint NOT NULL REFERENCES market_events(sequence), mint text NOT NULL,symbol text NOT NULL,
 state text NOT NULL CHECK(state IN ('BUY_PENDING','OPEN','STRANDED','EXIT_PENDING','CLOSED')),
 quantity numeric(20,0) NOT NULL CHECK(quantity>0 AND quantity<=18446744073709551615),
 entry_quote jsonb NOT NULL, entry_probe jsonb NOT NULL, exit_quote jsonb,
 opened_at timestamptz NOT NULL DEFAULT clock_timestamp(), closed_at timestamptz,
 exit_reason text NOT NULL DEFAULT '', quote_issue text NOT NULL DEFAULT '',
 value_units bigint, valued_at timestamptz, realized bigint,
 next_check timestamptz NOT NULL DEFAULT now(), failures int NOT NULL DEFAULT 0,
 version bigint NOT NULL DEFAULT 1
);
CREATE UNIQUE INDEX paper_one_exposure ON paper_positions(session_id) WHERE state<>'CLOSED';
CREATE TABLE paper_decisions (
 screen_id bigint PRIMARY KEY REFERENCES token_security_snapshots(id),
 session_id uuid NOT NULL REFERENCES paper_engine(session_id),
 policy text NOT NULL, action text NOT NULL, reason text NOT NULL, score int NOT NULL,
 components jsonb NOT NULL, observed_at timestamptz NOT NULL DEFAULT clock_timestamp()
);
CREATE TABLE paper_ledger (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 position_id bigint NOT NULL REFERENCES paper_positions(id), side text NOT NULL CHECK(side IN ('BUY','SELL')),
 cash_delta bigint NOT NULL, reserve_delta bigint NOT NULL CHECK(reserve_delta>=0),
 fee_delta bigint NOT NULL, fee_cost bigint NOT NULL CHECK(fee_cost>=0), token_delta numeric(20,0) NOT NULL,
 proceeds bigint NOT NULL CHECK(proceeds>=0), realized bigint NOT NULL DEFAULT 0,
 posted_at timestamptz NOT NULL DEFAULT clock_timestamp(), UNIQUE(position_id,side),
 CHECK((side='BUY' AND token_delta>0) OR (side='SELL' AND token_delta<0))
);
CREATE TABLE paper_commands (
 request_id uuid PRIMARY KEY, session_id uuid NOT NULL REFERENCES paper_engine(session_id),
 command text NOT NULL, expected bigint NOT NULL, position_id bigint NOT NULL,
 created_at timestamptz NOT NULL DEFAULT clock_timestamp()
);
CREATE TABLE paper_events (
 sequence bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY, session_id uuid NOT NULL REFERENCES paper_engine(session_id),
 kind text NOT NULL, position_id bigint REFERENCES paper_positions(id), row_data jsonb,
 equity_units bigint, observed_at timestamptz NOT NULL DEFAULT clock_timestamp()
);
CREATE INDEX paper_event_positions ON paper_events(position_id, sequence DESC) WHERE position_id IS NOT NULL;
CREATE INDEX paper_pass_candidates ON token_security_snapshots(id DESC) WHERE report->>'verdict'='PASS';
CREATE VIEW paper_balances AS
 SELECT e.session_id, (s.active_usd*1000000)::bigint + coalesce(sum(l.cash_delta),0)::bigint AS cash,
 (s.reserve_usd*1000000)::bigint + coalesce(sum(l.reserve_delta),0)::bigint AS reserve,
 (s.fees_usd*1000000)::bigint + coalesce(sum(l.fee_delta),0)::bigint AS fees,
 coalesce(sum(l.realized),0)::bigint AS realized,coalesce(sum(l.fee_cost),0)::bigint AS expenses
 FROM paper_engine e JOIN workspace_sessions s ON s.id=e.session_id
 LEFT JOIN paper_positions p ON p.session_id=e.session_id LEFT JOIN paper_ledger l ON l.position_id=p.id
 GROUP BY e.session_id,s.id;
CREATE VIEW paper_position_rows AS SELECT p.*,jsonb_build_object(
 'id',id::text,'screen',screen_id::text,'mint',mint,'symbol',symbol,'state',state,'quantity',quantity::text,
 'openedAt',opened_at,'closedAt',closed_at,'reason',exit_reason,'issue',quote_issue,'value',value_units::text,'valuedAt',valued_at,
 'realized',realized::text,'version',version::text,'buyQuote',entry_quote#>>'{order,RequestID}','sellQuote',exit_quote#>>'{order,RequestID}'
 ) AS payload FROM paper_positions p;
-- +goose Down
DROP VIEW paper_position_rows,paper_balances;
DROP INDEX paper_pass_candidates;
DROP TABLE paper_events,paper_commands,paper_ledger,paper_decisions,paper_positions,paper_engine;
