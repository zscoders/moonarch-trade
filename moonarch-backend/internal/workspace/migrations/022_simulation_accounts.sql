-- +goose Up
ALTER TABLE workspace_sessions DROP CONSTRAINT workspace_sessions_check;
UPDATE workspace_sessions SET active_usd=8,reserve_usd=20,fees_usd=2 WHERE mode='SHADOW';
ALTER TABLE workspace_sessions ADD CONSTRAINT simulation_allocation CHECK (
    num_nonnulls(active_usd,reserve_usd,fees_usd)=3 AND least(active_usd,reserve_usd,fees_usd)>=0
);
ALTER TABLE workspace_sessions ADD UNIQUE(id,mode);
ALTER TABLE paper_engine DROP CONSTRAINT paper_engine_mode_check,
    ADD FOREIGN KEY(session_id,mode) REFERENCES workspace_sessions(id,mode);
ALTER TABLE paper_engine DROP CONSTRAINT paper_engine_strategy_check,
    ADD CHECK(strategy IN ('AR-S1/micro-1','AR-S2/micro-candidate-1','AR-Sample/1'));
INSERT INTO paper_engine(session_id,mode,strategy)
SELECT id,mode,'AR-Sample/1' FROM workspace_sessions WHERE mode='SHADOW';

ALTER TABLE paper_decisions DROP CONSTRAINT paper_decisions_pkey, ADD PRIMARY KEY(session_id,screen_id);
ALTER TABLE paper_positions DROP CONSTRAINT paper_positions_screen_id_key, ADD UNIQUE(session_id,screen_id);
CREATE OR REPLACE VIEW paper_strategy_positions AS
SELECT p.id,p.state,p.closed_at,p.payload || jsonb_build_object(
    'policy',coalesce(d.policy,'AR-S1/micro-1'),'researchRun',d.research_run,
    'entryNotional',pos.entry_notional::text,'exitProfile',pos.exit_profile
) AS payload, pos.session_id
FROM paper_position_rows p JOIN paper_positions pos USING(id)
LEFT JOIN paper_decisions d ON d.session_id=pos.session_id AND d.screen_id=p.screen_id;

-- Sample at one USDC initially. Only settled gains increase the ticket.
ALTER VIEW paper_capacity RENAME TO paper_strategy_capacity;
CREATE VIEW paper_capacity AS
SELECT c.session_id,c.strategy,c.cash,c.reserve,c.fees,c.settled,c.slots,c.exposure,
       c.pending_cost,c.fee_commitment,c.equity,c.slot_limit,
       CASE WHEN c.strategy='AR-Sample/1' AND c.slots=0 AND c.fees>=2000
            THEN greatest(0::bigint,least(c.cash, c.settled/20,
                 1000000 + greatest(0::bigint,b.realized)/10))
            ELSE c.next_entry END AS next_entry
FROM paper_strategy_capacity c JOIN paper_balances b USING(session_id);
ALTER TABLE token_security_snapshots ADD COLUMN sample_eligible boolean NOT NULL DEFAULT false;
CREATE INDEX simulation_candidates ON token_security_snapshots(id DESC) WHERE sample_eligible;
ALTER TABLE paper_positions ADD COLUMN simulation_screen boolean NOT NULL DEFAULT false;

-- +goose Down
-- +goose StatementBegin
DO $$ BEGIN
 IF EXISTS (SELECT 1 FROM paper_positions p JOIN paper_engine e USING(session_id)
            WHERE e.mode='SHADOW' OR p.simulation_screen)
 OR EXISTS (SELECT 1 FROM paper_decisions d JOIN paper_engine e USING(session_id)
            WHERE e.mode='SHADOW' OR d.policy='AR-Sample/1')
 OR EXISTS (SELECT 1 FROM paper_commands c JOIN paper_engine e USING(session_id)
            WHERE e.mode='SHADOW' OR c.strategy='AR-Sample/1') THEN
   RAISE EXCEPTION 'Existing simulation history requires the multi-account schema';
 END IF;
END $$;
-- +goose StatementEnd
DROP VIEW paper_capacity;
ALTER VIEW paper_strategy_capacity RENAME TO paper_capacity;
DROP VIEW paper_strategy_positions;
CREATE VIEW paper_strategy_positions AS SELECT p.id,p.state,p.closed_at,p.payload || jsonb_build_object(
    'policy',coalesce(d.policy,'AR-S1/micro-1'),'researchRun',d.research_run,
    'entryNotional',pos.entry_notional::text,'exitProfile',pos.exit_profile
) AS payload FROM paper_position_rows p JOIN paper_positions pos USING(id)
LEFT JOIN paper_decisions d ON d.screen_id=p.screen_id;
ALTER TABLE paper_positions DROP COLUMN simulation_screen,
    DROP CONSTRAINT paper_positions_session_id_screen_id_key, ADD UNIQUE(screen_id);
ALTER TABLE paper_decisions DROP CONSTRAINT paper_decisions_pkey, ADD PRIMARY KEY(screen_id);
ALTER TABLE token_security_snapshots DROP COLUMN sample_eligible;
DELETE FROM paper_events WHERE session_id IN (SELECT session_id FROM paper_engine WHERE mode='SHADOW');
DELETE FROM paper_engine WHERE mode='SHADOW';
ALTER TABLE paper_engine DROP CONSTRAINT paper_engine_session_id_mode_fkey,
    DROP CONSTRAINT paper_engine_strategy_check,
    ADD CHECK(strategy IN ('AR-S1/micro-1','AR-S2/micro-candidate-1')), ADD CHECK(mode='PAPER');
ALTER TABLE workspace_sessions DROP CONSTRAINT workspace_sessions_id_mode_key, DROP CONSTRAINT simulation_allocation;
UPDATE workspace_sessions SET active_usd=NULL,reserve_usd=NULL,fees_usd=NULL WHERE mode='SHADOW';
ALTER TABLE workspace_sessions ADD CONSTRAINT workspace_sessions_check CHECK (
    (mode='PAPER' AND num_nonnulls(active_usd,reserve_usd,fees_usd)=3 AND least(active_usd,reserve_usd,fees_usd)>=0)
    OR (mode='SHADOW' AND num_nonnulls(active_usd,reserve_usd,fees_usd)=0)
);
