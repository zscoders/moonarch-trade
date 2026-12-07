# Real-time portfolio valuation and streaming
## Scope and invariants
Compute portfolio equity continuously, even when no orders execute. Distinguish marked NAV, executable liquidation NAV estimate, realized P&L, unrealized P&L, spendable cash, reserved/locked balances, external reserve and operational expenses. External treasury reserve may be shown as a separate user-reported asset, never spendable by the bot. Track SOL/USD and USDC/USD rather than assuming either is constant. Define portfolio scope and reporting currency consistently; label paper vs shadow vs live. Use raw integer token units and exact decimal arithmetic for ledger, prices and returns.

For a position, estimated liquidation proceeds = executable reverse quote minus costs not included in quote, converted at timestamped FX rate. Unrealized net P&L = estimated remaining proceeds minus remaining cost basis. Realized net P&L = actual confirmed/reconciled proceeds minus allocated cost basis and uncovered fees. Portfolio NAV = cash + token value + other scoped assets - liabilities. Do not double count reserved cash, escrow, rent or fees. Show provisional values until finalized, then reconcile corrections. Net business P&L additionally deducts AI/provider/server expenses, without double-counting transaction fees. Use time-weighted returns across external deposits/withdrawals; if data incomplete, mark returns unavailable. A missing sell route is not zero price or a guaranteed sale: flag unavailable, expose conservative stress valuation separately, alert and block entries as appropriate.

## Implemented Paper valuation
The local terminal values one USDC at one nominal USD. Open positions use the minimum output of a fresh full-size sell quote less the exit fee. A stale or unavailable exit valuation leaves equity unknown. PostgreSQL supplies the ledger, positions, realized P&L and equity history in one repeatable-read snapshot. The WebSocket sends portfolio updates every second. With `compact=1`, a connection starts with a full snapshot and receives another whenever the event sequence changes. Between snapshots, `portfolio.update` omits unchanged rows, recent exits, decisions, history and ledger entries. An empty array clears the corresponding list. Clients without this option receive complete snapshots. The browser receives it through the same-origin SSE relay, falls back to reads during an outage and reconnects automatically. Shadow returns empty holdings and an unvalued account. [Paper wire contract](adr/0004-paper-baseline.md)

## Runtime path
```mermaid
flowchart LR
  A[RPC and provider events] --> B[Go in-memory market state]
  B --> C[Position valuation]
  D[Jupiter executable quote] --> C
  C --> E[Portfolio aggregator]
  E --> F[WebSocket gateway]
  E --> G[(PostgreSQL equity snapshots)]
  F --> H[Next.js terminal]
```
| Signal | Starting cadence / target |
|---|---|
| On-chain observations | event-driven; maintain slot, commitment, observed time |
| Market ticks | 100–1000 ms if provider supports it; not an API polling promise |
| Position and equity refresh | 1 s p95 target with fresh inputs |
| UI WebSocket fanout | coalesce every 250 ms; chart update 1–5 s |
| Equity history persistence | 15 s default, also on ledger/external-flow changes |
| Exit quote | adaptive by risk, freshness, active position and reserved quota |
| Realized P&L | after actual fill reconciliation |

Quote polling must not compete with emergency exit or trigger an LLM. Use separate mark and executable fields, age, quality, and provider provenance. Redis optional; in-memory cache is reconstructible. Coalesce ephemeral updates per token; never silently drop durable execution events. On restart load ledger, open/unknown positions and last confirmed cursor; replay/resync before new entries. Track data staleness independently of UI connection state.

## API and stream contract
Overview and Auto Trade use the same authenticated, mode-scoped reads.

| Method | Path | Contract |
|---|---|---|
| GET | /v1/portfolio/summary | For the selected `sessionId`, return mode, currency, scope, snapshotId, sequence, asOf, initialCapital, cash, reserved, feeReserve, externalReserve, exposure, markNav, executableNav (nullable), realizedPnl, unrealizedPnl (nullable), netFlows, fees, freshness and missingPositions. |
| GET | /v1/portfolio/equity | For `sessionId`, `range` (1H, 4H, 1D, 7D, 30D or ALL) and `basis` (mark or executable), return a downsampled timestamped series with coverage, gaps and cash-flow markers. |

The [positions list](08-data-api.md) and [position detail](15-auto-trade.md) use the same per-position valuation, including cost basis, executable value, quote age and freshness.

WebSocket /v1/ws supports authenticated subscriptions to portfolio.snapshot, portfolio.delta, position.valuation, order.state and risk.alert. Message envelope: schemaVersion, mode, sessionId, streamId, sequence, eventTime, observedAt, payload. Decimal amounts serialized as strings. Authorize session subscriptions server-side. Snapshot then ordered deltas; on gap/reconnect request fresh snapshot, ignore duplicates; heartbeat and exponential reconnect. Slow client gets latest coalesced ephemeral values or disconnect/resync, never stalls execution. Chart gaps remain gaps, not interpolated fake profit.

## UI acceptance
Overview and Auto Trade share the same equity read model. Display timestamp, stream state, estimated/realized labels, mark vs executable view, range selector, fees, net flows and stale/no-route warnings. Update open positions in place (no full-page repaint). When data goes stale show last valid time, do not display green LIVE solely because socket is connected. Prototype includes a synthetic ticking demonstration, not actual market data.
