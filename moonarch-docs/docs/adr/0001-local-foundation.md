# ADR 0001 · Local Auto Trade foundation

Accepted for Phase 0 on 2026-12-06.

## Context

The initial workspace contained a Go module, a separate Next.js App Router starter and the blueprint. The operator needs to switch between a virtual account and a view of the current Solana market during UI testing.

## Decisions

- Keep one backend module. Run Fiber HTTP and a bounded, read-only market worker in one process for this phase. PostgreSQL and Goose own session persistence and migrations. A single latest observation is sufficient for this UI. Replay, durable event ingestion and executable quotes belong to Phase 1.
- Provision one PAPER session with the research profile’s opening virtual allocation and one SHADOW session without balances. The UI selects a session using a read request. A mode change never transfers funds or changes a server execution setting. The database constrains the permitted modes. The application has no signer, broadcast client or order worker.
- Use one fixed Orca SOL/USDC pool for the first live-data integration. Verify chain, pool and both mint addresses on each response. Derive freshness from HTTP observation and cache age because the provider omits trade timestamps. Keep the last good snapshot across failures. Market displays can share public observations while private session state stays mode-scoped.
- Run a local single-operator stack on loopback with a private database and a same-origin Next.js gateway. A deployment with remote operators requires the control-plane authentication and authorization specified in the [data API](../08-data-api.md). Surface status and timestamps independently for API, market worker and upstream data.

## P0 delivery order

1. Pin dependencies, apply the initial migration, establish mode isolation and enforce the disabled live setting.
2. Run the market worker, expose session and feed health, and connect the Paper and Live Market controls to the stored read models.
3. Verify migration replay, restart, stale inputs, disabled signing, responsive switching and repeatable CI and Compose builds. Operational commands are in the [backend runbook](../../../moonarch-backend/README.md).
4. Continue with replayable, deduplicated observations and quote-only provider adapters in [Phase 1](../11-roadmap.md). AR-S1 simulated entry and full exit are Phase 3 deliverables.
