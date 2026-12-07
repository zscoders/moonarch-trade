# Performance qualification, fault injection and release evidence
## Existing environment only
Inventory existing CPU/RAM/storage and provider plans without requiring server upgrade; record exact test environment and code/model/config hashes. Run on current allocation, not an invented high-end server. If targets miss, profile and tune concurrency, polling, queue bounds, cache, SQL or feature workload; pause noncritical work. Do not weaken risk checks or increase hardware automatically. Mark unachieved targets as blockers or agree on narrower scope before live.

## Test matrix (targets, not benchmarks)
| Scenario | Acceptance evidence |
|---|---|
| Normal synthetic replay | target 10k normalized events/sec, 10k tracked tokens, bounded state and p95/p99 by stage; no provider throughput implied |
| Burst | 3x measured normal traffic, bounded queues, discovery shed, exit/reconcile capacity retained |
| Soak | 168h continuous simulated/paper run, no unbounded memory/goroutine growth; resource trends and restart count |
| Latency | compare stage targets in doc 18, report timeout/error distributions and end-to-end confirmation separately |
| Stuck dependency | short-job detection target 5s, cancel/quarantine, no orphan financial intent |
| Duplicate events and races | zero duplicate financial effects in tests; Go race detector clean |
| Signer/submit timeout | unknown resolution and same-signature retry; no unsafe replacement |
| Restart at every order state | restore and reconcile before entry; verify balances and reservations |
| Provider 429/outage | backoff, reserved exit capacity, failover or safe pause |
| LLM/ML unavailable | exit path stays independent; optional entries pause |
| DB outage | no non-durable orders; explicit degraded/stranded alert |
| WebSocket slow client/gap | resync; no execution backpressure |
| AI budget races | cap never oversubscribed by concurrent reserved costs |
| No sell route/rug | no fake closure, alert and conservative risk treatment |

## Harness and commands (implementation tasks)
`go test ./...`, `go test -race ./...`, `go test -bench=. -benchmem ./...`, CPU/heap/block/mutex pprof profiles; k6 API and stream scenarios, Toxiproxy faults, Python inference benchmark and feature parity, local validator transaction fixtures. Use deterministic replay with synthetic and recorded traffic; record seeds and fixtures, no live broadcast from tests. Prometheus/Grafana dashboards and OTel trace samples. Start with current server baseline; tune one factor at a time and save before/after. Instrument p50/p95/p99, errors, queue age, exit trigger to submit/confirm, GC, CPU, memory, DB waits and provider quotas. Validate that emergency events under burst are handled within configured policy and do not compete with same-position exits. No benchmark result may be inferred from UI mock metrics.

## Release gates
CI correctness/security, replay and paper, shadow, chaos/soak, independent signer review, operator approval, tiny live canary and reconciled round trip. Document failed tests and mitigation. Existing quantitative gates in doc 09 apply in addition to performance gates, not instead. No forced trade count, growth target or server upgrade. Live disabled by default; use manual approval before any live broadcast.

## Phase 6 results

The [decision record](adr/0007-qualification.md) links measured throughput, tail latency, fault recovery and soak coverage to the canary gate. The [qualification runbook](../../moonarch-backend/README.md#phase-6-qualification) reproduces the tests.
