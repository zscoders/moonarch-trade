# Implementation backlog and release gates
| Phase | Deliverables | Definition of done |
|---|---|---|
| 0 Foundation | repo, ADRs, mode config, CI, local compose | CI green, live disabled |
| 1 Ingestion | Helius/RPC, Jupiter quotes, DEX Screener, persistence | bounded ingestion, replayable feed, reconnect and dedupe |
| 2 Shield & features | mint decoder, pool risk, flow, wallet clusters | hard gates and provenance tests |
| 3 Paper baseline | AR-S1, ledger, dedicated exit worker, watchdog, portfolio stream, Auto Trade lifecycle views, AI budget (cloud off), usage and health screens | paper buy through reconciled full exit, recovery after restart and consistent UI snapshots |
| 4 Quant research | datasets, labels, isolated training, local inference, AR-Shield/Alpha/Exit, AR-S2 | calibrated walk-forward comparison |
| 5 Execution | Phantom connect, signer, Jupiter, reconciliation | local/shadow tests and signer review |
| 6 Qualification | paper/shadow, security, chaos and performance on the existing server | documented approval; no target forced |
| 7 Live canary | limited wallet, alerts, incident response | actual reconciled buy/sell, review before scale |

## Local implementation

Phase 0 has a runnable [local stack](../../moonarch-backend/README.md) and a [foundation ADR](adr/0001-local-foundation.md). Phase 1 adds finalized Solana pool activity, DEX Screener snapshots and pool discovery, paired Jupiter quotes, checkpoint recovery and a paginated replay view in both workspaces. The [ingestion ADR](adr/0002-replayable-ingestion.md) records the coverage and delivery guarantees. Phase 2 runs [deterministic screening](04-security-intelligence.md#implemented-phase-2-screen) from the Phase 1 archive in Paper and Live Market. The [screening ADR](adr/0003-replayable-shield.md) records replay and coverage. Phase 3 runs the AR-S1 paper baseline from a replay-verified candidate through a reconciled full exit. The [paper baseline ADR](adr/0004-paper-baseline.md) records the policy, recovery checks and browser acceptance.

Phase 4 adds the [local AR-S2 experiment](05-quant-engine.md#phase-4-replay-experiment) and Research Lab in Paper and Live Market. The [validation record](../VALIDATION.md#phase-4-implementation--2026-12-06) tracks calibration coverage and holdout results. Model qualification remains open while class and eligible trade coverage are insufficient.

Phase 5 implements Phantom login, [unsigned Jupiter Shadow previews and the dedicated local signer](07-wallet.md#phase-5-local-boundaries), with [finalized local settlement](06-trading-engine.md#phase-5-settlement). Local and Shadow acceptance are recorded in [validation](../VALIDATION.md#phase-5-implementation--2026-12-06). Independent signer review is still pending.

Phase 6 ran the qualification harness and recorded a **NO-GO** for Phase 7. The [decision record](adr/0007-qualification.md) tracks local results and the outstanding target-server, soak, signer and market evidence.

The [local end-to-end acceptance](../VALIDATION.md#local-end-to-end-acceptance) covers a private-validator deposit and full exit with managed signing, replay equivalence, the duration-controlled journal load and the two terminal workspaces. The [private validator drill](../../moonarch-backend/README.md#private-validator-settlement-drill) runs independently of the market observer.

## Priority tickets
- P0: mode isolation, quote-only adapter, security hard gates, atomic units, durable order state machine, fee reserve, full exit, reconciliation, deterministic risk, research reproducibility, UI safety states.
- P1: smart money graph, calibrated prediction, regime selection, dynamic exit, model registry, Phantom login/deposit, secure signer, monitoring and recovery.
- P2: optional GMGN/Birdeye, narrative, external trigger orders, advanced ML, scaling analytics, multi-chain only after Solana validation.

No schedule commitment. Each release must have tests, documentation, migration/rollback plan and reviewed acceptance evidence. Do not enable live simply because phases are coded.

Use the [workspace layout](14-backend-spec.md#workspace-layout) for Phase 0 and the [Auto Trade contract](15-auto-trade.md) for the paper workspace in Phase 3. Record [research acceptance](09-testing.md) and [performance and recovery evidence](20-performance-testing.md) before live approval.
