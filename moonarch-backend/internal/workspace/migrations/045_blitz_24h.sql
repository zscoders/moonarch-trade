-- +goose Up
-- A separate paper book keeps the five V2 controls and their ledgers intact.
ALTER TABLE workspace_sessions DROP CONSTRAINT workspace_sessions_mode_check,
 ADD CHECK(mode IN ('PAPER','SHADOW','PAPER_BLITZ','PAPER_SAGE','PAPER_HYPE','PAPER_HEX','PAPER_GHOST',
 'PAPER_V2_BLITZ','PAPER_V2_SAGE','PAPER_V2_HYPE','PAPER_V2_HEX','PAPER_V2_GHOST','PAPER_BLITZ_24H'));
ALTER TABLE paper_engine DROP CONSTRAINT paper_engine_book_policy,
 ADD CONSTRAINT paper_engine_book_policy CHECK (
 (mode IN ('PAPER','SHADOW') AND strategy IN ('AR-S1/micro-1','AR-S2/micro-candidate-1','AR-Sample/1'))
 OR (mode IN ('PAPER_BLITZ','PAPER_SAGE','PAPER_HYPE','PAPER_HEX','PAPER_GHOST')
     AND strategy='AR-'||initcap(substr(mode,7))||'/1')
 OR (mode LIKE 'PAPER\_V2\_%' AND strategy='AR-'||initcap(substr(mode,10))||'/2')
 OR (mode='PAPER_BLITZ_24H' AND strategy='AR-Blitz/24h-1'));
ALTER TABLE paper_positions DROP CONSTRAINT paper_positions_exit_profile_check,
 ADD CHECK(exit_profile IN ('micro/1','paper-growth/1','paper-growth/2','adaptive-growth/1','blitz-24h/1'));
WITH book AS (
 INSERT INTO workspace_sessions(mode,active_usd,reserve_usd,fees_usd)
 VALUES('PAPER_BLITZ_24H',18,10,2) RETURNING id,mode
), engine AS (
 INSERT INTO paper_engine(session_id,mode,strategy,state)
 SELECT id,book.mode,'AR-Blitz/24h-1',CASE WHEN baseline.state='RUNNING' AND baseline.fault='' THEN 'RUNNING' ELSE 'PAUSED' END
 FROM book JOIN paper_engine baseline ON baseline.mode='PAPER_V2_BLITZ' RETURNING session_id
)
INSERT INTO paper_agent_v2(session_id,last_screen)
 SELECT session_id,(SELECT coalesce(max(id),0) FROM token_security_snapshots) FROM engine;

ALTER VIEW paper_capacity RENAME TO paper_standard_capacity;
CREATE VIEW paper_capacity AS
SELECT c.session_id,c.strategy,c.cash,c.reserve,c.fees,c.settled,c.slots,c.exposure,
 c.pending_cost,c.fee_commitment,c.equity,c.slot_limit,
 CASE WHEN c.strategy<>'AR-Blitz/24h-1' THEN c.next_entry
      WHEN c.slots=0 AND c.fees>=2000 AND c.cash>=c.settled/3 AND c.settled>=3000000
      THEN c.settled/3 ELSE 0::bigint END next_entry
FROM paper_standard_capacity c;

-- +goose Down
-- +goose StatementBegin
DO $$ BEGIN
 IF EXISTS(SELECT 1 FROM paper_decisions d JOIN paper_engine e USING(session_id) WHERE e.mode='PAPER_BLITZ_24H')
 OR EXISTS(SELECT 1 FROM paper_commands c JOIN paper_engine e USING(session_id) WHERE e.mode='PAPER_BLITZ_24H')
 OR EXISTS(SELECT 1 FROM paper_positions p JOIN paper_engine e USING(session_id) WHERE e.mode='PAPER_BLITZ_24H') THEN
  RAISE EXCEPTION 'Blitz 24h history exists';
 END IF;
END $$;
-- +goose StatementEnd
DROP VIEW paper_capacity;
ALTER VIEW paper_standard_capacity RENAME TO paper_capacity;
DELETE FROM paper_events WHERE session_id IN (SELECT session_id FROM paper_engine WHERE mode='PAPER_BLITZ_24H');
DELETE FROM paper_agent_v2 WHERE session_id IN (SELECT session_id FROM paper_engine WHERE mode='PAPER_BLITZ_24H');
DELETE FROM paper_engine WHERE mode='PAPER_BLITZ_24H';
DELETE FROM workspace_sessions WHERE mode='PAPER_BLITZ_24H';
ALTER TABLE paper_positions DROP CONSTRAINT paper_positions_exit_profile_check,
 ADD CHECK(exit_profile IN ('micro/1','paper-growth/1','paper-growth/2','adaptive-growth/1'));
ALTER TABLE paper_engine DROP CONSTRAINT paper_engine_book_policy,
 ADD CONSTRAINT paper_engine_book_policy CHECK (
 (mode IN ('PAPER','SHADOW') AND strategy IN ('AR-S1/micro-1','AR-S2/micro-candidate-1','AR-Sample/1'))
 OR (mode IN ('PAPER_BLITZ','PAPER_SAGE','PAPER_HYPE','PAPER_HEX','PAPER_GHOST')
     AND strategy='AR-'||initcap(substr(mode,7))||'/1')
 OR (mode LIKE 'PAPER\_V2\_%' AND strategy='AR-'||initcap(substr(mode,10))||'/2'));
ALTER TABLE workspace_sessions DROP CONSTRAINT workspace_sessions_mode_check,
 ADD CHECK(mode IN ('PAPER','SHADOW','PAPER_BLITZ','PAPER_SAGE','PAPER_HYPE','PAPER_HEX','PAPER_GHOST',
 'PAPER_V2_BLITZ','PAPER_V2_SAGE','PAPER_V2_HYPE','PAPER_V2_HEX','PAPER_V2_GHOST'));
