-- +goose Up
-- Keep each legacy mode unique. Agent books cannot become wallet trading policies.
ALTER TABLE workspace_sessions DROP CONSTRAINT workspace_sessions_mode_check,
  ADD CHECK(mode IN ('PAPER','SHADOW','PAPER_BLITZ','PAPER_SAGE','PAPER_HYPE','PAPER_HEX','PAPER_GHOST'));
ALTER TABLE paper_engine DROP CONSTRAINT paper_engine_strategy_check,
  ADD CONSTRAINT paper_engine_book_policy CHECK ((mode IN ('PAPER','SHADOW') AND strategy IN ('AR-S1/micro-1','AR-S2/micro-candidate-1','AR-Sample/1'))
    OR (mode LIKE 'PAPER\_%' AND strategy='AR-' || initcap(substr(mode,7)) || '/1'));
WITH books AS (
 INSERT INTO workspace_sessions(mode,active_usd,reserve_usd,fees_usd)
 SELECT 'PAPER_'||agent,8,20,2 FROM unnest(ARRAY['BLITZ','SAGE','HYPE','HEX','GHOST']) agent
 RETURNING id,mode
) INSERT INTO paper_engine(session_id,mode,strategy,state)
 SELECT id,mode,'AR-'||initcap(substr(mode,7))||'/1','RUNNING' FROM books;

CREATE TABLE paper_agent_desk (
 singleton boolean PRIMARY KEY DEFAULT true CHECK(singleton),
 started_at timestamptz NOT NULL DEFAULT now(),
 last_screen bigint NOT NULL, evaluated bigint NOT NULL DEFAULT 0,
 checked_at timestamptz
);
INSERT INTO paper_agent_desk(last_screen) SELECT coalesce(max(id),0) FROM token_security_snapshots;
CREATE INDEX paper_agent_decision_time ON paper_decisions(session_id,observed_at DESC);
CREATE INDEX paper_agent_settlements ON paper_positions(session_id,closed_at,id) WHERE state='CLOSED';

-- +goose Down
-- Refuse rollback if it would delete recorded experiment history.
-- +goose StatementBegin
DO $$ BEGIN
 IF EXISTS (SELECT 1 FROM paper_decisions d JOIN paper_engine e USING(session_id) WHERE e.mode LIKE 'PAPER\_%')
 OR EXISTS (SELECT 1 FROM paper_commands c JOIN paper_engine e USING(session_id) WHERE e.mode LIKE 'PAPER\_%') THEN
  RAISE EXCEPTION 'Paper agent history exists';
 END IF;
END $$;
-- +goose StatementEnd
DROP INDEX paper_agent_settlements,paper_agent_decision_time;
DROP TABLE paper_agent_desk;
DELETE FROM paper_events WHERE session_id IN (SELECT session_id FROM paper_engine WHERE mode LIKE 'PAPER\_%');
DELETE FROM paper_engine WHERE mode LIKE 'PAPER\_%';
DELETE FROM workspace_sessions WHERE mode LIKE 'PAPER\_%';
ALTER TABLE paper_engine DROP CONSTRAINT paper_engine_book_policy,
  ADD CONSTRAINT paper_engine_strategy_check CHECK(strategy IN ('AR-S1/micro-1','AR-S2/micro-candidate-1','AR-Sample/1'));
ALTER TABLE workspace_sessions DROP CONSTRAINT workspace_sessions_mode_check,
  ADD CHECK(mode IN ('PAPER','SHADOW'));
