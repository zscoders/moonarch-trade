# moonarch.trade backend specification
## Technology decisions
| Layer | Choice | Scope |
|---|---|---|
| Core | Go, Fiber | HTTP API, ingestion, trading workers |
| Persistence | PostgreSQL, pgx, sqlc, Goose | Durable ledger, positions, intents, migrations |
| Messaging | NATS JetStream | Durable delivery, retry, replay, outbox |
| Cache | Redis | Short-lived market data, optional locks with fencing; not ledger |
| Real-time UI | SSE and WebSocket | SSE for server events; WebSocket where bidirectional or high-frequency streams are needed |
| Quant | Python, LightGBM, XGBoost; PyTorch for later experiments | Offline training and versioned inference |
| RPC | gRPC + Protobuf | Go → quant inference with deadlines and versioned contracts |
| Chain | TypeScript, Solana SDK compatible with Jupiter | Quote, transaction parsing and reconciliation |
| Signer | Separate policy-scoped managed or isolated signer | Independent validation; never expose main Phantom seed |
| UI | Next.js + TypeScript + Onest | Terminal, server-backed read models |
| Analytics | ClickHouse optional | Only after measuring PostgreSQL replay/storage bottlenecks |
| Operations | Docker Compose, OpenTelemetry, Prometheus, Grafana, GitHub Actions | Build, deploy, metrics, tracing and alerts |

Phase 0 pins Fiber, pgx and Goose in the backend Go module. sqlc and gRPC enter when the later phases need generated queries and model RPC. The [foundation ADR](adr/0001-local-foundation.md) describes the first entrypoint and market worker. Start with PostgreSQL outbox; add NATS/Redis as needed for persistent stream and caching. No Kafka or Kubernetes requirement.

## Logical services
| Name | Responsibility |
|---|---|
| moonarch-api | Auth, control plane, read models, events |
| moonarch-engine | AR-S1 baseline and approved AR-S2 policies, risk, orders, exits, reconciliation |
| moonarch-ingestion | Provider adapters, normalization, replay and quality flags |
| moonarch-quant | Feature schema, model inference, uncertainty and prediction version |
| moonarch-research | Dataset generation, model fitting, backtest, calibration, promotion |
| moonarch-chain | Jupiter quote/order/execute, Solana reads and transaction decoding |
| moonarch-signer | Independently verified approved transactions; private network |

## Workspace layout

| Existing path under `moonarch-platform/` | Ownership |
|---|---|
| `moonarch-frontend/` | Next.js terminal. Build Auto Trade and the other operator views in the existing app. |
| `moonarch-backend/` | Existing Go module. Add API, engine and ingestion entrypoints under `cmd/`. Domain packages, provider adapters and persistence belong under this backend. |
| `moonarch-docs/` | Product and engineering specifications, shared decision schema, research profile and UI prototype. |

The service names above identify runtime responsibilities. As phases require them, place the TypeScript chain adapter, isolated signer and Python quant/research services under `moonarch-backend/services/`. Keep migrations, versioned RPC/event contracts, deployment files and integration tests with the backend. The [decision schema](../contracts/decision.schema.json) stays canonical in this package.

The Go engine owns execution policy and durable position state. The isolated signer enforces the [wallet and transaction policy](07-wallet.md#signing-policy) independently. Python and cloud models have no signing authority.

## Worker design
- Bound goroutines per provider and per wallet; rate-limit quote requests. Prioritize exits and reconciliation over discovery. Context cancellation, per-call deadlines, retry budgets and jitter. Deduplicate observed events and order intents. Store exact integer atomic units and decimal costs; no float ledger.
- Commit each accepted session or intent change with its outbox record before acknowledging the command. Open or close a position only after the corresponding fill is reconciled. At-least-once events; idempotent consumers and unique constraints. Acquire fenced per-wallet/position lease; reject stale worker writes. Do not assume exactly-once broadcast.
- Restore all open and unknown positions after restart. Reconcile signature status, expiry, fees and actual balances before retry. No duplicate exit or buy after ambiguous timeout. Keep unknown/stranded positions visible until resolved.
- Separate PAPER/SHADOW/LIVE credentials, event streams, storage scope and sessions. Shadow and Paper record virtual fills in separate accounts. Shadow also supports unsigned order previews. Live default off. Mode changes cannot abandon existing live positions.
- Model RPC returns calibrated probability, distribution/uncertainty, model/feature version and expiry. Missing or stale inference blocks entry; deterministic approved risk-reducing exits do not depend on AI uptime. Research jobs isolated from trading workers.
- API auth and role checks, recent MFA for live arming, idempotency keys on mutations, append-only audit, least privilege. No arbitrary-sign endpoint or seed phrase field. SSE cursors, heartbeat, snapshot/reconnect and per-user authorization.

## Delivery and tests
Foundation: repo inventory, dependency pinning, Docker, migrations, API/worker health, mode isolation and tests. Build provider adapters and deterministic security first; paper buy → monitor → full exit → reconciliation before ML. Test bounded concurrency, outbox replay, stale provider, rate limiting, duplicate events, lost response after submit, expired blockhash, process crash, fork/reorg, quote mismatch, fee starvation, no sell route, signer denial and unauthorized activation. Benchmark p95/p99 decision/quote/confirmation separately, heap, provider budgets and recovery. Validate paper/shadow then reviewed live canary. VPS sizing is a hypothesis in [deployment](10-deployment.md), not a measured throughput guarantee.

## Runtime modules
Portfolio valuation, inference and AI budgets, worker supervision, health and execution coordination are packages within the backend. Use the [portfolio](16-realtime-portfolio.md), [AI budget](17-ai-cost-management.md), [performance](18-performance-architecture.md) and [recovery](19-reliability-recovery.md) contracts for their behavior.
