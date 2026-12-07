-- +goose Up
ALTER TABLE paper_positions
    ADD COLUMN entry_notional bigint NOT NULL DEFAULT 1000000 CHECK (entry_notional > 0),
    ADD COLUMN exit_profile text NOT NULL DEFAULT 'micro/1' CHECK (exit_profile IN ('micro/1','paper-growth/1')),
    ADD COLUMN peak_net bigint NOT NULL DEFAULT 0 CHECK (peak_net >= 0);
DROP INDEX paper_one_exposure;
CREATE UNIQUE INDEX paper_one_open_mint ON paper_positions(session_id,mint) WHERE state <> 'CLOSED';

CREATE OR REPLACE VIEW paper_strategy_positions AS
SELECT p.id, p.state, p.closed_at, p.payload || jsonb_build_object(
    'policy',coalesce(d.policy,'AR-S1/micro-1'), 'researchRun',d.research_run,
    'entryNotional',pos.entry_notional::text,'exitProfile',pos.exit_profile
) AS payload
FROM paper_position_rows p JOIN paper_positions pos USING(id)
LEFT JOIN paper_decisions d ON d.screen_id=p.screen_id;

CREATE VIEW paper_capacity AS
WITH allocation AS (
 SELECT e.session_id,e.strategy,b.cash,b.reserve,b.fees,
   ((s.active_usd+s.reserve_usd+s.fees_usd)*1000000)::bigint+b.realized AS settled,
   pos.slots,pos.exposure,pos.pending_cost,pos.fee_commitment,
   b.cash+b.reserve+b.fees+pos.mark AS equity
 FROM paper_engine e JOIN paper_balances b USING(session_id)
 JOIN workspace_sessions s ON s.id=e.session_id
 CROSS JOIN LATERAL (
   SELECT count(*)::int slots,coalesce(sum(entry_notional),0)::bigint exposure,
     coalesce(sum(entry_notional) FILTER (WHERE state='BUY_PENDING'),0)::bigint pending_cost,
     (count(*)+count(*) FILTER (WHERE state='BUY_PENDING'))*1000 AS fee_commitment,
     CASE WHEN count(*) FILTER (WHERE state<>'BUY_PENDING' AND
           (value_units IS NULL OR valued_at IS NULL OR valued_at<clock_timestamp()-interval '2 seconds' OR state='STRANDED'))=0
       THEN coalesce(sum(value_units-1000) FILTER (WHERE state<>'BUY_PENDING'),0)::bigint END AS mark
   FROM paper_positions WHERE session_id=e.session_id AND state<>'CLOSED'
 ) pos
), limits AS (
 SELECT allocation.*,CASE WHEN strategy='AR-S2/micro-candidate-1' AND settled>=100000000 THEN 6 ELSE 1 END AS slot_limit
 FROM allocation
)
SELECT limits.*,
 CASE WHEN slots>=slot_limit OR fees-fee_commitment<2000 THEN 0::bigint
      WHEN strategy='AR-S2/micro-candidate-1' THEN greatest(0::bigint,least(cash-pending_cost,
           (settled/10-exposure)/(slot_limit-slots)))
      WHEN cash-pending_cost>=1000000 AND settled/20>=1000000 THEN 1000000::bigint
      ELSE 0::bigint END AS next_entry
FROM limits;

-- +goose Down
DROP VIEW paper_capacity;
-- The prior schema only represents one open position and one-USDC cost.
-- Reject rollback if it would discard the accounting policy of a recorded trade.
-- +goose StatementBegin
DO $$ BEGIN
 IF EXISTS (SELECT 1 FROM paper_positions WHERE exit_profile<>'micro/1' OR entry_notional<>1000000) THEN
   RAISE EXCEPTION 'paper growth positions require the versioned ledger schema';
 END IF;
END $$;
-- +goose StatementEnd
CREATE OR REPLACE VIEW paper_strategy_positions AS SELECT p.id,p.state,p.closed_at,p.payload ||
 jsonb_build_object('policy',coalesce(d.policy,'AR-S1/micro-1'),'researchRun',d.research_run) AS payload
 FROM paper_position_rows p LEFT JOIN paper_decisions d ON d.screen_id=p.screen_id;
DROP INDEX paper_one_open_mint;
CREATE UNIQUE INDEX paper_one_exposure ON paper_positions(session_id) WHERE state<>'CLOSED';
ALTER TABLE paper_positions DROP COLUMN entry_notional, DROP COLUMN exit_profile, DROP COLUMN peak_net;
