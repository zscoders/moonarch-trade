-- +goose Up
ALTER VIEW paper_capacity RENAME TO paper_capacity_base;
CREATE VIEW paper_capacity AS
SELECT c.session_id,c.strategy,c.cash,c.reserve,c.fees,c.settled,c.slots,c.exposure,
       c.pending_cost,c.fee_commitment,c.equity,c.slot_limit,
       CASE WHEN c.strategy <> 'AR-S2/micro-candidate-1' THEN c.next_entry
            WHEN c.slots < c.slot_limit AND c.fees-c.fee_commitment >= 2000
                 AND ticket.units >= 5000000 THEN ticket.units
            ELSE 0::bigint END AS next_entry
FROM paper_capacity_base c JOIN paper_balances b USING(session_id)
CROSS JOIN LATERAL (
    SELECT least(7500000::bigint, 5000000 + greatest(0::bigint,b.realized)/10,
                 c.cash-c.pending_cost,
                 (floor(c.settled * 0.30)::bigint-c.exposure)/nullif(c.slot_limit-c.slots,0)
           ) AS units
) ticket;

-- +goose Down
DROP VIEW paper_capacity;
ALTER VIEW paper_capacity_base RENAME TO paper_capacity;
