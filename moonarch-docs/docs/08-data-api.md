# Persistence and API contracts
## Core relational entities
| Table | Key / notable fields |
|---|---|
| tokens, token_pools | chain+mint, pool address, program, decimals |
| market_events | provider, slot, signature, instruction index, event/observed time, raw payload |
| token_security_snapshots | mint, observed time, rule version, risk findings |
| wallet_registry, wallet_transactions, wallet_scores | wallet, point-in-time scores and clusters |
| feature_snapshots | mint, as_of, schema_version, vector, quality |
| model_registry, strategy_configs | immutable version/hash, approval state |
| ai_decisions | UUID, feature/model/config refs, action, reason codes, expiry |
| order_intents | UUID, decision, mode, wallet, side, raw amount, idempotency key |
| orders, transactions | state, requestId, signature, blockhash, last valid height |
| positions, fills | mode, mint, actual atomic units, cost basis, realized proceeds |
| portfolio_ledger | journal ID, debit/credit account, currency, amount, signature |
| risk_events, audit_events | severity, action, actor, correlation ID, timestamp |
| paper_trades, performance_metrics | experiment ID, fill model, version, metrics |

Unique indexes on signature/instruction index/event type and mode+wallet+idempotency key, one active exit intent per position. Numeric(38,0) or appropriate arbitrary precision for raw values; decimal for USD/fees; no floating point ledger. UTC timestamps, immutable event times, partition time-series after measuring load. Outbox with transactionally committed state. Separate live and paper namespaces/credentials.

## Proposed API (internal, versioned)
| Method | Path | Purpose |
|---|---|---|
| GET | /v1/tokens | candidate filters and pagination |
| GET | /v1/tokens/{mint} | security, flow, quotes, provenance |
| GET | /v1/positions | mode/session-scoped positions, including stranded holdings and per-position valuation from chapter 16 |
| GET | /v1/orders/{id} | state and reconciliation |
| GET | /v1/ledger | realized and unrealized views |
| GET/POST | /v1/experiments | paper run configs/results |
| GET | /v1/risk | limits, alerts, health |
| GET | /v1/wallets | public addresses and balances only |
| GET | /v1/events | authenticated, mode/session-scoped SSE with cursor, heartbeat and snapshot recovery |

Mutations require auth, role, idempotency key, audit and CSRF protection if cookie-based; live activation requires recent MFA and signed config. No raw arbitrary signing endpoint. Errors include code, correlationId, retryable; distinguish blocked, stale, unknown. UI consumes read models, never keys. Validate decision payloads against the [decision schema](../contracts/decision.schema.json). Check freshness, quote and authorization separately at execution time.

## Market replay

| Method | Path | Contract |
|---|---|---|
| GET | /v1/ingestion/sources | Per-source health, last attempt, count of unique committed records and the most recently recorded event summary. |
| GET | /v1/ingestion/replay | Read archived public events in ascending commit sequence. Optional `source` is one of `solana`, `dex`, `discovery` or `jupiter`. Page size defaults to 25 and is capped at 100. |

Omit `through` on the first request to freeze the committed high-water mark. The response includes `schemaVersion`, `through`, `next`, `more` and `events`. While `more` is true, pass the same `source` and `through` with `after` equal to the previous `next`. Sequence values are decimal strings. Gaps in sequence numbers are expected. Reusing the same bounds returns the same archived data. Each event carries a source, event key, kind, observation time, optional event time and payload. Replay is a read-only operation on the local archive.

Solana signature records can include NUL characters in memo text. For these records the journal stores the serialized payload as a JSON string inside its JSONB column. Replay and source summaries restore the original object. The event key, cursor and deduplication rules apply to both storage representations.

The SOL/USDC feed includes up to 24 hours of observed prices in ascending time order. Each five-minute UTC bucket contributes its last recorded reference snapshot. The chart reads the same history in both modes.

## Feature contracts

- [Auto Trade](15-auto-trade.md) owns session commands, operator controls, lifecycle views, position detail and exit requests. It also defines the decision feed and lifecycle events carried over SSE.
- [Portfolio](16-realtime-portfolio.md) owns the shared summary, equity history, valuation fields and WebSocket stream used by Overview, Auto Trade and Positions.
- [AI usage](17-ai-cost-management.md) owns usage and budget storage and endpoints. [Engine health](18-performance-architecture.md) owns health and performance endpoints.

## Recorded security decisions

`GET /v1/tokens` returns the latest recorded screen for each discovery at a frozen screening watermark. Use optional `verdict=PASS|BLOCK` for screened pools or `verdict=PENDING` for the discovery queue. Set `limit` from 1 to 50 (default 10). Continue with `next` as `after`, retaining both `through` and `discoveryThrough` plus the filter. Counts for scanning, candidates and rejected pools and the four most recently screened pools use those same two watermarks. The cursor addresses a discovery sequence. The watermark addresses a screening snapshot ID. The discovery watermark bounds the Phase 1 journal. All cursors are decimal strings.

`GET /v1/tokens/{mint}?snapshot={id}` returns the recorded report, original discovery, normalized evidence and replay verification. Omitting the snapshot selects the most recent one for the mint. A snapshot belonging to a different mint returns 404. The report includes its pool, rule version, evaluation time, features and per-gate reasons. Verification is VERIFIED for an exact recomputation, MISMATCH for a difference or ARCHIVED_RULE when the matching evaluator is unavailable. The [implemented security rules](04-security-intelligence.md#implemented-phase-2-screen) define the fields and limits.

## Frozen research runs

`GET /v1/research?mode=PAPER|SHADOW` reads the latest local experiment. Supply `run=<sha256>` for a specific manifest. Both workspaces share market evidence and models. Each response includes the requested mode, the immutable fold report, up to 15 recent run identifiers and the six latest decisions scored by the selected artifact. New market observations can extend its inference history. The first run may still be collecting outcomes. Unsupported workspaces return 403, malformed identifiers 400, and unknown runs 404. The [walk-forward protocol](09-testing.md#phase-4-walk-forward) defines nullable metrics and coverage.

## Wallet workspace

`GET /v1/wallet-activity` returns a read-only sample through the most recent recorded screen. Each row groups attributable swaps by pool and wallet, includes the screen and finalized slot of the last unique observation, and counts earlier matched cycles and gross wins. The Smart Money view uses the same public archive in Paper and Shadow. [Wallet activity coverage](15-auto-trade.md)

The terminal serves `GET /api/wallet?mode=PAPER|SHADOW` and same-origin `POST /api/wallet`. Actions are `challenge`, `verify`, `logout` and `preview`. A preview requires SHADOW and a UUID for idempotency. The BFF binds login verification to the browser's challenge cookie and proxies to the capability-protected `/v1/wallet`. The response includes identity, watch address, latest Shadow preview and the five most recent local execution records. The signing key and signed wire payload are confined to the local execution workflow.

`GET /api/wallet?view=balances&mode=PAPER|SHADOW&page=1` proxies to `GET /v1/wallet/balances`. The server resolves the address from the verified session and returns 401 when it expires. Each page includes up to 100 holdings, raw quantities as decimal strings, token decimals, nullable USD values, the subtotal of priced assets, a read timestamp and a next-page indicator. A failed provider read returns 503.
