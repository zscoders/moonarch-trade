# Anti-stuck and fault-tolerant execution
## Core invariants
No indefinite waiting, duplicate financial effects, unbounded retries or orphan positions. Network timeout is ambiguous, not failed. Persist intent and validated signed payload/signature encrypted where appropriate before broadcast; all writes versioned/idempotent. One unresolved buy per reserved allocation and one active exit per position. Wallet/mint ownership uses fenced leases, transactional capital reservation and execution coordinator. A stale lease cannot authorize a new signature or ledger mutation. Watchdog must not blindly retry or transfer ownership of an in-flight signing/broadcast operation; reconcile first. Do not kill worker by unsafe goroutine termination. Cancel cooperative task, quarantine stalled worker/process and recover through supervisor and durable state. Isolate non-cooperative dependencies in separate processes. No automatic restart loop for permanent errors.

## Recovery table
| Failure | Response |
|---|---|
| HTTP timeout before signing | cancel, check deadline, bounded re-quote if still eligible |
| Timeout during sign | investigate signer request by idempotency key; do not issue competing intent |
| Timeout after submit | UNKNOWN; check signature, blockhash validity and chain/balance; retry exact signed tx only when valid and supported |
| Expired blockhash | verify no landed transaction with reliable evidence before replacement; fresh quote and risk checks |
| RPC stream disconnect | reconnect with jitter, backfill cursor, dedupe; block stale entries |
| Quote provider unavailable | circuit breaker, independently validated fallback; never bypass transaction policy |
| No sell route | STRANDED/exit pending, alert, controlled recheck; no promise of sell |
| DB unavailable | block new orders that cannot be durably recorded; monitor and alert; exit only via separately validated durable recovery mechanism, otherwise no new signing |
| Redis/NATS failure | degrade optional components; restore durable outbox and resync before entries |
| Inference or LLM failure | approved local fallback or no new entries; independent exit path |
| Process crash | restore positions, pending intents, ledger and signer ownership before enabling entries |
| Signer failure | pause signing and alert; no unsafe fallback using main seed |
| Balance mismatch | lock entries, reconcile actual balances, audit corrective ledger |
| UI websocket disconnect | reconnect/resnapshot; no effect on server execution |

## Watchdog and deadlines
Heartbeat interval 1s and short-job stuck threshold 5s starting values. Track work ID, start/deadline, last progress, dependency and queue age; healthy idle worker is not stuck, long valid reconciliation is not automatically dead. Alert on overdue deadline and repeated failures. Per-stage retry limit, exponential jitter and global retry budget; classify retryable/transient vs permanent. Dead-letter failed durable events only with alert, preserved state and operator replay; unresolved positions remain visible and monitored. Readiness separate from liveness; degraded mode may allow safe exit but block buy. Circuit breakers per endpoint and lane; half-open probes bounded. Rate-limit retries to avoid storm.

## Paper startup and recovery
Startup checks persisted receipt quantities, posting sides, account deltas, profit allocation and inventory residuals. Pending buy and sell receipts can settle from their original quotes after restart. A ledger mismatch prevents settlement and new entries until the inconsistency is resolved. The separate exit worker continues across an entry pause and retries stranded positions. A watchdog checks every three seconds and pauses a running entry lane on an exit heartbeat older than twelve seconds. The operator can resume after recovery. [Test evidence](../VALIDATION.md)

## Transaction recovery flow
```mermaid
stateDiagram-v2
  [*] --> CREATED
  CREATED --> SIGNED
  SIGNED --> SUBMITTED
  SUBMITTED --> UNKNOWN
  SUBMITTED --> CONFIRMED
  UNKNOWN --> CONFIRMED
  UNKNOWN --> EXPIRED
  UNKNOWN --> FAILED
  CONFIRMED --> RECONCILED
  RECONCILED --> [*]
```
EXPIRED and FAILED require evidence. Once a transaction reconciles, apply the [position state machine](06-trading-engine.md#state-machine). A reconciled buy opens the position. Only a reconciled full exit can close it. Confirmation may be provisional until finalized. Exact same signed transaction can be retransmitted only while valid and supported. Never replace on HTTP error alone. Maintain unresolved inventory and reserve amounts. Fallback RPC is validated for chain/commitment; direct DEX adapters optional and separately audited. Provider failover cannot guarantee recovery in chain halt or liquidity collapse.

## Operational runbook
On overload: pause entries, shed stale discovery, preserve exit/reconcile lanes, alert. On worker crash: isolate, restore durable state, verify signer fencing, reconcile open/unknown positions, then resume after policy gate. On critical incident: choose PAUSE_ENTRIES, EXIT_ONLY or STOP_SIGNING explicitly (last blocks sells too); record actor and reason. Keep main reserve untouched. Graceful shutdown: block new entries, drain bounded in-flight work, save cursor and intents, mark unknown if uncertain, restore before next start. Backup/restore exercises, dependency outage, duplicate events, fencing and slow client tests required. No guarantee of uninterrupted 24/7 service or lossless exits.
