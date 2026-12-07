# System architecture
The [backend specification](14-backend-spec.md) defines the stack, service boundaries and workspace layout. The diagram follows one decision through execution, valuation and research.

```mermaid
flowchart TD
  A[Helius RPC and market APIs] --> B[Normalize and persist events]
  B --> C[Feature snapshots]
  C --> D[Shield and strategies]
  D --> E[AR-S2 meta-controller]
  E --> F[Deterministic risk gate]
  F --> G[Paper or shadow adapter]
  F --> H[Live execution worker]
  H --> I[Policy signer]
  I --> J[Jupiter and Solana]
  J --> K[Reconciler and ledger]
  G --> K
  K --> L[Position monitor]
  L --> F
  K --> M[Research and UI]
```

## Service boundaries
- Ingestion: WebSocket and REST adapters, reconnect with backfill cursor, dedupe by chain/slot/signature/instruction index; store provider observed time separately from chain time. Record commitment and fork status; finalize/revert derived observations as needed.
- Feature engine: windows 15s/30s/1m/5m, point-in-time joins, quality flags; missing fields are unknown not zero. Use integer atomic units and decimal reporting.
- Intelligence: security hard rules + fraud score, organic flows, wallet graphs, alpha predictions, quote feasibility; feature/model/config hashes in decisions.
- Meta-controller: approved strategy registry, regime probabilities, uncertainty, candidate ranking; WAIT valid. Risk approval and signer independently constrain action.
- Execution: durable intents, one active exit per position, transaction status/reconciliation. Position monitoring survives process restart.
- Ledger: append-only double entry; reconcile balances and cost basis, distinguish reserved/locked/free funds. Store timestamps UTC; show WIB in UI.
- Control plane: authenticated API, audit, config version, separate paper/live credentials, kill switch and alert delivery.

## Event semantics
At-least-once delivery with transactional outbox, unique consumer idempotency keys, per-wallet/mint concurrency locks with fencing. Never claim exactly-once network broadcast; reconcile by signature. Backpressure prioritizes open positions and security events over discovery. Rate budgets per provider, bounded queues, jittered retries, DLQ and replay. Stale inputs block new buys, not risk-reducing exits when fresh executable routes exist.

## Runtime contracts
Use [hot/warm/cold processing](18-performance-architecture.md), [durable recovery](19-reliability-recovery.md), [portfolio streaming](16-realtime-portfolio.md) and [hybrid AI budgets](17-ai-cost-management.md). Resource allocation and server sizing are unchanged.
