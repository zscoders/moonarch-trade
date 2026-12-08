# Research, simulation and testing
## Modes
BACKTEST: event replay point-in-time, historical chain data including dead tokens; PAPER: current mainnet data with virtual capital, no signing; SHADOW: real quotes/build/validation without signing or broadcasting; LIVE: separately approved small capital. Devnet/local validator tests transaction plumbing, not real memecoin liquidity. No live signer credentials in research.

## Research methodology
Collect historical pools, trades, reserves, holders, security snapshots and actual quotes/fees when available. If unavailable, explicitly model uncertainty and collect forward data; do not fabricate historical quotes. Replay observed latency, fill probability, slippage, price impact, fees/rent/tips, failed tx and stranded positions. Point-in-time joins, chronological walk-forward, purging/embargo around overlapping labels, independent holdout, cluster/day bootstrap. No survivorship/look-ahead leakage; include rejected and dead tokens. Benchmark simple rules and no-trade vs AR-S1 vs AR-S2; equal starting balances and data, costs included. Experiment $10/$30/$100/$500/$1000, horizons 1/3/7/14/30/60/90 days. Report median, 5th/95th percentile, worst drawdown, P(NAV<floor), chance target reached (not quota), net expectancy, profit factor, win rate, turnover, exit latency, stuck capital, CVaR, cost sensitivity. Stress depeg, RPC outage, reserve drain, fee surge, clustered scams, stale data, liquidity gaps.

## Proposed initial live gate (not evidence)
At least 30 days and 500 out-of-sample trades if opportunities exist; no forced trades. Positive net expectancy with uncertainty analysis, PF >=1.5, daily-return Sharpe >=1.5 (annualization explicitly stated), max drawdown <=10%, execution success >=98% on defined eligible attempts, zero unauthorized signatures and duplicate fills, no unresolved balance mismatches before activation. Validate actual costs at intended micro-size. Extend test if sample inadequate. These targets are hypotheses, not guarantees; reject candidate if risk floor or tail tolerance fails. Require independent security review, operator approval, tiny canary with loss budget, then review before scaling.

## Acceptance matrix
| Test | Expected |
|---|---|
| Mint authority or unknown hook | BLOCK |
| Missing/stale critical feature | BLOCK |
| Negative net EV or size uneconomic | WAIT |
| TP or SL reached | single full exit intent; confirmed/reconciled closure |
| Reserve drain after entry | emergency attempt within policy |
| No reverse route | stranded, conservative NAV, alert |
| Timeout after send | UNKNOWN, status check before replacement |
| Duplicate event / two workers | one intent and one ledger posting |
| Restart during open position | restore monitor before new entry |
| RPC/provider outage | failover or pause new entries |
| Fee buffer exhausted | block buys, alert |
| Drawdown / kill switch | policy action, no automatic refill |
| Malicious transaction instruction | signer rejects |
| Paper/shadow execution | zero mainnet broadcasts |
| Model drift or new model | freeze/pause or approved rollback, no self-promotion |
| Ledger mismatch | pause, reconcile and audit |

Unit tests for formulas, decimals, gates, state transitions; golden replay fixtures; provider schema contracts; local validator and mocked Jupiter integration; chaos and property tests for idempotency; security tests for authentication, signer decoding, privilege escalation and supply-chain. Track coverage of critical branches rather than arbitrary aggregate only.

## Final engineering qualification
[Performance, soak and fault injection](20-performance-testing.md) and [recovery invariants](19-reliability-recovery.md) are mandatory before live. Include LLM budget concurrency tests and portfolio stream gap/reconnect tests.

## Phase 4 walk-forward

Start the cohort at the beginning of exact-quantity quote coverage and finish it 195 seconds before the latest observation. Split elapsed time at 40%, 60%, 80% and 100%. The middle two windows evaluate expanding folds. The last 20% is the holdout for that frozen run. Split each preceding prefix 70/30 for fitting and calibration. Admit a target only when its outcome plus a 15-second embargo ends before the next partition. Censor validation outcomes that cross into the next window. Later scheduled experiments have separate manifests and holdouts.

If the standard risk fit or calibration partition lacks a class, the trainer checks the immediately preceding page of up to 4,096 screens at the same quote watermark. It refits the risk classifier on that older page and calibrates it on the entire subsequent pre-test prefix. Both partitions must contain at least four matured labels and both classes. The same 15-second embargo applies at each boundary. If the earlier evidence is insufficient, the standard single-class or uncalibrated status remains in effect. The manifest records the older page bounds and hash. Each fold reports the chosen risk split and the positive counts for both the original and selected calibration sets.

Compare AR-S1, the AR-S2 candidate, positive five-minute momentum and WAIT on identical opportunities with 30 USDC of virtual capital per strategy. Record closed and unresolved trades, realized P&L, NAV, win rate, expectancy, profit factor, closed-trade drawdown and lower-tail mean. A stranded or censored open position makes final executable NAV unknown. Brier score, five-bin ECE and exit-return MAE include their evaluation counts. One-class priors carry a separate status. An empty holdout or a zero-trade cohort cannot establish relative profitability.

Run the backend replay suite and the isolated Python unit tests using the [local commands](../../moonarch-backend/README.md#local-ar-s2-research). Consult the [validation record](../VALIDATION.md#phase-4-implementation--2026-12-06) for the frozen market run and browser checks.
