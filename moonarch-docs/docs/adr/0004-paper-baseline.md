# 0004 · AR-S1 paper execution

Use the existing Paper session and PostgreSQL as the source of truth. Implement in order: a replay-verified screening and deterministic entry policy, durable simulated fill intents, an independent full-exit and reconciliation worker, startup audit and watchdog, then session-scoped portfolio updates and operator controls. Exercise a passing screen in an isolated database when the market archive contains only rejected candidates.

The micro policy probes one USDC, charges a modeled 0.001 USDC per side against the fee buffer and fills at Jupiter's minimum output. Paper reports in nominal USDC with the opening allocation modeled at USD parity. Network transaction costs and fills are simulations. Use atomic amounts for every posting. The local operator can pause entries while exits continue. Shadow observes public market data. Cloud AI stays disabled.

## Operator contract

The Paper engine starts in Standby on a new database. A resume command enables candidate evaluation after an exit-worker heartbeat and successful recovery audit. AR-S1 uses the eight weights in the quantitative chapter and requires at least 85 points. The wallet component uses prior matched buy/sell cycles from the same pool and actor, with at least three completed samples and at least 75% profitable samples in quote units. Missing narrative evidence contributes zero. This baseline yields a deterministic score. Probability calibration belongs to Phase 4.

A buy intent records a replay-verified screen and fresh Jupiter buy and reverse quotes. The reverse probe uses the conservative buy quantity. A sell intent records a fresh quote for all remaining units. Each receipt and state transition is durable before ledger settlement. One outstanding position per session and a unique posting per side protect retries. A missing route leaves the position stranded and its executable value unavailable. Startup and recurring audits check postings, token residuals and account totals. The watchdog can pause entries while the exit lane keeps working.

The terminal reads `/v1/portfolio/summary?sessionId=…`. Amount fields for balances, P&L and fees are strings in USDC millionths. Position quantities are strings in the token's raw units. Equity chart points are decimal nominal dollars. The API sends complete snapshots on `/v1/ws`. The same-origin frontend relays them as server-sent events and reads a fresh snapshot on reconnect. The lifecycle read supports `stage=ACTIVE` and `stage=CLOSED` with a frozen event watermark. Every Paper command carries a request ID, session ID and expected version.

## Acceptance and rollback

The [validation record](../../VALIDATION.md#phase-3-implementation--2026-12-06) gives the live archive watermark, isolated PASS trace, observed crash recovery and exact ledger balances. The [quant policy](../05-quant-engine.md#implemented-paper-score) owns the entry thresholds.

Goose migration 004 adds the paper tables and read views. Operational rollback can stop the new workers and restore the previous application image while retaining all evidence. Back up the database before applying the destructive Down migration, which removes paper history.
