-- +goose Up
-- Preserve the original desk and ledgers. Retired sessions can only finish exits.
ALTER TABLE workspace_sessions DROP CONSTRAINT workspace_sessions_mode_check,
 ADD CHECK (mode IN ('PAPER','SHADOW','PAPER_BLITZ','PAPER_SAGE','PAPER_HYPE','PAPER_HEX','PAPER_GHOST',
 'PAPER_V2_BLITZ','PAPER_V2_SAGE','PAPER_V2_HYPE','PAPER_V2_HEX','PAPER_V2_GHOST'));
ALTER TABLE paper_engine DROP CONSTRAINT paper_engine_book_policy,
 ADD CONSTRAINT paper_engine_book_policy CHECK (
 (mode IN ('PAPER','SHADOW') AND strategy IN ('AR-S1/micro-1','AR-S2/micro-candidate-1','AR-Sample/1'))
 OR (mode IN ('PAPER_BLITZ','PAPER_SAGE','PAPER_HYPE','PAPER_HEX','PAPER_GHOST')
     AND strategy='AR-'||initcap(substr(mode,7))||'/1')
 OR (mode LIKE 'PAPER\_V2\_%' AND strategy='AR-'||initcap(substr(mode,10))||'/2'));

ALTER TABLE paper_decisions ADD COLUMN signal_reason text;
CREATE TABLE paper_agent_v2 (
 session_id uuid PRIMARY KEY REFERENCES paper_engine,
 started_at timestamptz NOT NULL DEFAULT now(),
 last_screen bigint NOT NULL, evaluated bigint NOT NULL DEFAULT 0,
 checked_at timestamptz, qualified bigint NOT NULL DEFAULT 0
);
WITH books AS (
 INSERT INTO workspace_sessions(mode,active_usd,reserve_usd,fees_usd)
 SELECT 'PAPER_V2_'||agent,8,20,2 FROM unnest(ARRAY['BLITZ','SAGE','HYPE','HEX','GHOST']) agent
 RETURNING id,mode
), engines AS (
 INSERT INTO paper_engine(session_id,mode,strategy,state)
 SELECT b.id,b.mode,'AR-'||initcap(substr(b.mode,10))||'/2',
 CASE WHEN old.state='RUNNING' AND old.fault='' THEN 'RUNNING' ELSE 'PAUSED' END
 FROM books b JOIN paper_engine old ON old.mode='PAPER_'||substr(b.mode,10)
 RETURNING session_id
)
INSERT INTO paper_agent_v2(session_id,last_screen)
 SELECT session_id,(SELECT coalesce(max(id),0) FROM token_security_snapshots) FROM engines;
UPDATE paper_engine SET state='PAUSED',version=version+1
 WHERE mode IN ('PAPER_BLITZ','PAPER_SAGE','PAPER_HYPE','PAPER_HEX','PAPER_GHOST') AND state='RUNNING';

-- +goose Down
-- +goose StatementBegin
DO $$ BEGIN
 IF EXISTS (SELECT 1 FROM paper_decisions JOIN paper_agent_v2 USING(session_id))
 OR EXISTS (SELECT 1 FROM paper_commands JOIN paper_agent_v2 USING(session_id))
 OR EXISTS (SELECT 1 FROM paper_positions JOIN paper_agent_v2 USING(session_id)) THEN
  RAISE EXCEPTION 'Paper Agents V2 history exists';
 END IF;
END $$;
-- +goose StatementEnd
DELETE FROM paper_events WHERE session_id IN (SELECT session_id FROM paper_agent_v2);
DROP TABLE paper_agent_v2;
ALTER TABLE paper_decisions DROP COLUMN signal_reason;
DELETE FROM paper_engine WHERE mode LIKE 'PAPER\_V2\_%';
DELETE FROM workspace_sessions WHERE mode LIKE 'PAPER\_V2\_%';
ALTER TABLE paper_engine DROP CONSTRAINT paper_engine_book_policy,
 ADD CONSTRAINT paper_engine_book_policy CHECK ((mode IN ('PAPER','SHADOW') AND strategy IN ('AR-S1/micro-1','AR-S2/micro-candidate-1','AR-Sample/1'))
 OR (mode LIKE 'PAPER\_%' AND strategy='AR-' || initcap(substr(mode,7)) || '/1'));
ALTER TABLE workspace_sessions DROP CONSTRAINT workspace_sessions_mode_check,
 ADD CHECK(mode IN ('PAPER','SHADOW','PAPER_BLITZ','PAPER_SAGE','PAPER_HYPE','PAPER_HEX','PAPER_GHOST'));
