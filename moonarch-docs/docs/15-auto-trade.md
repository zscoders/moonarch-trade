# moonarch.trade Auto Trade workspace

Auto Trade is the operator workspace directly after Overview. It shows the engine state, capital, decisions and token lifecycle for the selected session. Positions opens the same holdings for detailed inspection. The engine follows the [execution and capital policy](06-trading-engine.md) and the [recovery rules](19-reliability-recovery.md) for unresolved transactions.

## Implemented workspace

The local UI defaults to **Paper** and maps **Live Market** to SHADOW. Both read current Solana pool observations. The session read below accepts `?mode=PAPER` or `?mode=SHADOW`. It returns the durable session identity, creation time, capability flags and mode-scoped virtual allocation. The switch selects an existing session. The five lifecycle tabs use the layout in the [Auto Trade preview](../ui/previews/05-auto-trade.png). Scanning shows discoveries awaiting a screen. Candidates and Rejected show the archived PASS and BLOCK decisions with an Inspect action. Active Trades opens by default. Active Trades shows pending buys, open positions, pending exits and stranded positions. Closed Trades shows the reason, gross proceeds and realized net P&L after reconciliation. The [foundation ADR](adr/0001-local-foundation.md) records the boundary.

Both workspaces expose the same public Market feeds panel. Select a source under Event replay, start a frozen read and expand a row to inspect the recorded payload. Next events continues within that snapshot. Restart replay opens a new snapshot. Session identity and virtual capital remain mode-scoped. [Replay contract](08-data-api.md#market-replay)

Auto Trade opens on **Portfolio growth** with **15m** selected on each visit or refresh. It shows the selected simulation’s recorded executable equity. Select **Market price** to inspect the Orca SOL/USDC reference price. The header and Engine controls select the same mode. **Strategies** lists the three simulation policies, the applied policy and their exit limits. **Smart Money** reads up to 256 recent screens and shows distinct attributable PumpSwap observations by wallet and pool. Cycle counts and gross wins use earlier slots from this sample. Repeated signatures count once. Each row identifies its source screen and slot. Both views retain the selected workspace. [Recorded security decisions](08-data-api.md#recorded-security-decisions)

In **Autonomous Trade**, choose **AR-S1**, **AR-S2** or **AR-Sample** under **Simulation strategy** in either workspace. The engine header shows the applied strategy and Engine controls shows its full version. The selection persists across reloads and restarts. **Start / resume Paper** enables entries. Changing the strategy preserves the current running or paused state and applies to subsequent entry decisions. Each screen can produce one decision per account across strategies. Open positions keep their entry policy and exit through the existing worker and ledger.

AR-S1 uses the micro baseline score. AR-S2 consumes the local Research Lab prediction for the same screen and mint from the newest eligible model run available at screen time. The engine waits for the prediction while the screen is fresh. Only a qualified model BUY can proceed to fresh quotes and the shared security and capital checks. The decision records its policy version and model run. AR-Sample collects virtual fills independently of model BUY decisions. Both sessions size orders from their own available virtual capital. [Research policy](05-quant-engine.md#phase-4-replay-experiment)

Open **Inspect** on a position for its mint, atomic quantity, policy, quote identifiers and exit reason. **Pause entries** keeps the exit worker running. **Full simulated exit** requests liquidation at a fresh executable quote. **Exit only** closes current exposure when a route is available. The Paper ledger lists the resulting cash, reserve, fee and token movements. Live Market shares the public screening archive and keeps its own simulated fills, ledger, and compounding state.

The local terminal sends versioned commands through its same-origin server route. The backend accepts a server-held capability for commands and portfolio stream access. Each transaction snapshot includes positions, totals, ledger postings and equity history from one repeatable-read transaction. The [paper baseline ADR](adr/0004-paper-baseline.md) records the implemented wire format and assumptions.

## Layout and lifecycle

When Paper is running with zero active trades and zero screened candidates, Active Trades shows how many pools were rejected or still await screening. Open **Rejected → Inspect** for the checks on each pool. The [discovery feeds](03-integrations.md#phase-1-market-ingestion) include a PumpSwap listing matched to the Paper entry profile.

1. Engine hero: selected policy (AR-S1 baseline or approved AR-S2), mode, current state, Start/Resume/Pause Entries, Exit-only, Stop Signing. Distinguish engine liveness from entry permission and signer state.
2. Metrics: initial capital, equity including reserve, realized net profit, exposure; optional realized/unrealized split, net ROI, drawdown, win rate, fees and counts on detailed view. Never use mock figures in live.
3. Equity chart + engine configuration: allocated capital, mode, model version, compounding, policy caps, protected reserve, signer. Capital inputs are prospective, not retroactive funding. Mode changes require validation and cannot abandon live exits.
4. Token lifecycle tabs: Scanning (discovered/being enriched), Candidates (screened, not necessarily risk-approved), Active Trades (confirmed open positions plus pending exits and stranded positions), Closed Trades (confirmed and reconciled exits), Rejected (reason and stage). Counts from same paginated snapshot; a token can re-enter lifecycle as a different decision/position ID. Display a state label and timestamp for pending buys rather than pretending filled.
5. AI decision feed: time, token/mint, action, reason, model/config/feature versions, uncertainty and risk gate. Recent exits: net realized P&L, reason, confirmation, ledger entry and signature (only actual live chain transactions).

## Active trade fields
Token symbol + mint/chain, position ID, strategy, quantity, actual cost basis, estimated executable net exit value and quote age, unrealized net P&L and %, TP/SL trigger and progress, holding duration, risk/health, execution status, AI rationale, fill/signature/confirmation, approved exit policy, emergency exit control. Use the [portfolio valuation contract](16-realtime-portfolio.md) for P&L and quote freshness. Use stale/unknown indicator instead of fabricated price. Do not imply a guaranteed stop fill. Default full position exit. Open positions remain monitored during pause; emergency sell is independently risk-validated. For unavailable routes show stranded and alert, not zero balance or closed.

## Session, lifecycle and control API

Apply the shared [API authorization, idempotency and audit requirements](08-data-api.md) to these routes. Operator commands target a session in its authorized mode. Start and resume validate funds, fee reserve, policy and data health. A live session also requires prior arming, readiness and signer scope. Paper sessions have no access to a live signer.

| Method | Path | Contract |
|---|---|---|
| GET | /v1/auto-trade/session | session ID, mode, status, entryAllowed, exitAllowed, signingAllowed, model/config, health, version |
| POST | /v1/auto-trade/sessions | proposed mode, allocated capital decimal, currency, approved policy ID, compound flag; idempotent; paper by default |
| POST | /v1/auto-trade/session/resume | session ID + expected version; authorization and readiness checks |
| PATCH | /v1/auto-trade/session/config | prospective allowed fields and expected version. Audit changes and enforce immutable limits and the reserve boundary. |
| GET | /v1/auto-trade/lifecycle?stage=ACTIVE&cursor=... | paginated rows, counts, snapshot sequence, asOf, mode; stage enums SCANNING/CANDIDATES/ACTIVE/CLOSED/REJECTED |
| GET | /v1/positions/{id} | position, fills, executable quote, exit policy, reconciliation, risks |
| POST | /v1/positions/{id}/exit | audited full-exit intent with expected position version. Deduplicate, check fresh quote and signer policy, then confirm and reconcile. |
| GET | /v1/agent/decisions | session decision feed with trace, versions and reasons |
| POST | /v1/agent/pause | block new buys and continue monitoring and approved exits |
| POST | /v1/agent/exit-only | permit approved risk-reducing sells and reconciliation. Each exit still needs an executable route. |
| POST | /v1/agent/stop-signing | block every signature, including emergency exits. Show the consequence and require confirmation in live. Reconciliation continues. |
| POST | /v1/agent/arm-live | require owner approval, current readiness gates, recent MFA and signed config |

Commands return an accepted or pending status with a correlation ID. Observe completion on the shared SSE stream defined in the [data API](08-data-api.md).

## Lifecycle events

Protobuf/event JSON fields: eventId, type, sessionId, mode, sequence, occurredAt, observedAt, positionId/mint when applicable, schemaVersion, payload. Events include SESSION_CHANGED, TOKEN_STAGE_CHANGED, POSITION_UPDATED, ORDER_STATE_CHANGED, LEDGER_RECONCILED, RISK_ALERT, METRICS_UPDATED. Snapshot before stream; ignore duplicate/old sequences, refetch after gap. No secrets in events.

## UI acceptance
Active Trades visible by default on Auto Trade, accessible via navigation without leaving page. All five tabs render actual state with counts, pagination and loading/empty/stale/error feedback. With a populated test fixture, inspect an active row and verify its TP/SL and net exit value. Mobile horizontal table scroll must not overflow the entire page. Engine status, mode and approval remain visible. Test keyboard, contrast, screen reader, reconnect, restart and pending exit. Prototype data is fictional; controls simulate local state, not real wallet, model or trading. Screenshots include default, each lifecycle tab, expanded position and mobile.

## Shared portfolio and health views

Load metrics and the equity chart from the [portfolio summary, history and WebSocket stream](16-realtime-portfolio.md). Overview uses the same session and valuation basis for the same figures. Link to [AI Usage & Cost](17-ai-cost-management.md) and [Engine Health](18-performance-architecture.md) for budget and exit readiness. The backend keeps monitoring open positions across UI disconnects.

Auto Trade requests the optional scanner payload on the session stream. The backend checks committed discovery and screening watermarks every second and sends a coherent snapshot on change, on reconnect, or after 15 seconds to refresh rolling counts. Pool discovery can appear before an AR-Shield decision. The client falls back to the HTTP snapshot at four-second intervals when the stream is unavailable.

For AR-S2 Paper, Engine controls reads the eligible training count and feature coverage from the most recent local model artifact. Building coverage requires at least four eligible training observations with realized replay labels before the calibration cutoff and at least four finite observations for a feature. The observer can collect exit quotes without an open Paper position.
