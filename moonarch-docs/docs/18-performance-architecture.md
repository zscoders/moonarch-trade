# Low-latency performance architecture
## Constraints
Use existing server allocation; no hardware upgrade requirement or change to prior deployment sizing. Optimize and benchmark on current hardware, then tune worker counts and optional services. No guarantee of provider latency, transaction landing or throughput. Go stays core; no Rust rewrite without profiling evidence. Separate research compute from trading by process/resource quotas or schedule outside trading workload; if resource isolation cannot be achieved, disable research jobs during active trading.

## Paths and priorities
HOT: market state for open positions, risk triggers, buy/sell orchestration, durable intent/signature persistence and reconciliation. No cloud LLM, training, large analytics queries or unbounded fanout. WARM: discovery, enrichment, local inference, strategy ranking, portfolio aggregation. COLD: training, replay, reports, archival, optional LLM. Priorities P0 emergency sell, P1 TP/SL, P2 reconcile (may precede any conflicting order), P3 buy, P4 valuation, P5 scanning, P6 LLM, P7 research. Reserve CPU, queue, connection and provider rate budget for exits and reconciliation; do not let emergency and normal sell produce competing intents. If overloaded, drop/coalesce expired discovery ticks, pause entries, preserve critical durable events. Bounded priority queues with per-position serialization and fair reconciliation scheduling. Never drop financial events silently.

## Starting SLOs (p95; conditional on healthy dependencies)
| Stage | Target |
|---|---|
| In-process event handling | 1–5 ms |
| Cache read | 1–5 ms |
| Quant calculation | 1–10 ms |
| Local ML inference | 5–30 ms |
| Risk validation | 1–10 ms |
| Strategy decision | <=100 ms |
| Jupiter quote | <=500 ms |
| Signing | <=100 ms |
| Signal to submission | <=1.5 s |
| Position P&L / UI equity | <=1 s |
| Internal read API | <=100 ms |
| Worker failure detection | <=5 s for eligible short jobs |

Measure p50/p95/p99, queue wait, processing, external request and end-to-end separately with monotonic clock. Signal-to-submission excludes final confirmation, measured separately; report errors/timeouts and denominator, do not hide slow failures. SLO is not a hard deadline; per-call deadlines are configurable independent of targets. Detect stale sources and degraded health. Prioritize data freshness over stale throughput.

## Implementation
Go bounded goroutine worker pools and channels, context deadlines, transport timeouts, keep-alive, pooled HTTP/gRPC, provider-specific token bucket with reserved exit quota, bounded retries. No network wait while holding portfolio locks. Use immutable snapshots, sharded token state and single ownership/fencing for mutable position and capital reservations. Run race tests. Use integer raw amounts and decimal money. NATS Core/ephemeral or in-process for disposable updates; JetStream/outbox for durable events. Explicit AckWait, MaxAckPending, retry/backoff and DLQ; ack only after durable idempotent effect, never assume exactly once. PostgreSQL pgx pool with bounded connections and query/lock timeouts, indexed reads, batch analytics persistence. Ledger/order/signed transaction durable before broadcast; never async-only persistence of money state. Redis cache not source of truth. ClickHouse optional only after evidence. Inference server limits BLAS threads and concurrency; track model loading/warmup; versioned fallback. Separate web fanout from execution, backpressure slow clients.

## Initial tuning profile (not production validated)
The `performance` section of the [research profile](../config/research.yaml) supplies the initial worker caps and dependency timeouts. Lower concurrency to match available CPU, memory and provider quotas. End-to-end budgets and freshness checks take precedence; no deadline extension to force fills. Measure saturation and tune gradually. Use pprof and CPU/memory/block/mutex profiles, not guesswork.

## Observability
Metrics include queue depth/oldest age, per-worker last progress, goroutine count, heap/GC, CPU throttling, memory, DB pool wait, event lag, provider 429/timeout, quote age, per-stage latency, unknown transaction age, pending exit age, last successful sell, stale/missing data, breaker state, reconciliation drift. Labels bounded by service/provider/stage/mode, not token address or transaction ID. Trace by correlation ID in logs; redact secrets. GET /v1/engine/health and /v1/engine/performance?range=1H; engine.health.updated. Engine Health UI shows p95/p99, event rate, stuck workers, queues, resource/quota use, providers, exit readiness and recent incidents. Mark simulated or unavailable metrics honestly.
