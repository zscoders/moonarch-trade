# Autonomous execution and capital policy
## State machine
DISCOVERED → ENRICHED → BLOCKED or CANDIDATE → RISK_APPROVED → BUY_INTENT → SIGNED → SUBMITTED → CONFIRMED → RECONCILED → OPEN → EXIT_INTENT → SIGNED → SUBMITTED → CONFIRMED → RECONCILED → CLOSED. Any ambiguous submission becomes UNKNOWN; resolve via signature/blockhash status and actual balance changes before creating replacement. EXPIRED/FAILED only with reliable evidence; STRANDED if no sell route. Persist signed transaction and intent before submission, encrypt payload where needed, never log secrets. Retry same signature only within valid conditions. One outstanding exit per position, fenced lock and idempotent ledger posting. Finalized reconciliation may correct confirmed-state provisional balances.

## Phase 3 Paper execution
The micro policy enters one USDC per qualified finalized buy signal. It buys the minimum output of a fresh ExactIn quote and probes a sale of that same quantity. Each quote has a two-second lifetime, a 100 bps slippage ceiling and a 50 bps entry impact ceiling. The maximum round-trip cost including both modeled fees is 150 bps. TP (+3%) and SL (−2%) use net proceeds versus the entry cost including its fee. A new security BLOCK, an operator exit, exit-only mode or a 180-second holding limit can also trigger a full exit. The worker retries a missing route with bounded backoff. Closing requires two settlement postings and zero residual raw token units. [Paper baseline ADR](adr/0004-paper-baseline.md)

## Entry
1. Scan supported pools, apply security gates, compute features and calibrated predictions.
2. Obtain fresh buy/reverse quotes and stress estimate; evaluate net EV lower bound and minimum viable size; compare WAIT.
3. Risk engine checks mode, capital, fee reserve, drawdown, pending orders, liquidity and exposure. Transaction validation must be repeated at signing.
4. Execute, reconcile actual token amount and cost; monitor immediately. No new position until unresolved buy is accounted for.

## Exit
Full liquidation by default, no dust claim until residual reconciled. Net executable return = (realized net proceeds + current conservative sell proceeds - total entry cost - uncovered costs)/entry cost. Track actual fees and conversion rates; rent deposits distinguished from sunk fees. Evaluate emergency security/liquidity, stop loss, take profit, smart money reversal, time limit. Fresh quote and min output required; bounded retry; never chase indefinitely. Adaptive exit chooses approved target/horizon from return quantiles, reversal hazard and depth, without widening risk beyond original cap. A stop-loss trigger is not a guaranteed fill. Trigger orders optional only with vault coordination and cancellation.

The [research profile](../config/research.yaml) defines the micro, quick, momentum and extended paper variants with net TP, SL and maximum holding time. Compare fixed and dynamic exits on the same cost basis. Choose WAIT when the edge is insufficient.

## Capital protection
Example $30 research scenario: $20 outside bot authority, $8 active, $2 fee buffer; benchmark alternative allocations in paper, never automatic reserve draw. Small orders may not be economic; skip rather than increase exposure. Default 1 open position and capped size for micro portfolio. Stress loss can equal entire notional plus fees. Size=min(free cash less fees, user position limit, risk budget/stress loss fraction, depth-limited size). Fractional Kelly optional only after sufficient calibrated evidence and hard cap. Exposure includes pending buys, locked tokens and stranded positions. Reserve and reporting currency still have asset price/depeg/custody risks.

Profit allocation example 70% compound / 20% external reserve / 10% fee buffer after realized gains and recovery of losses; batch sweeps only to verified treasury address, never auto-top-up. Maintain high-water mark and drawdown. Pause entries on daily loss, drawdown, consecutive losses, stale feed, signer/RPC failure or reconciliation mismatch; retain exit monitoring. Separate EXIT_ONLY from STOP_SIGNING (blocks all signing including exits). Manual re-enable after investigation. No increase in risk to meet $1,000 projection.

## Phase 5 settlement

Persist the operator approval first. Persist the validated signed bytes, signature, Jupiter request ID and block height in a transaction before attempting submission. Claim the send by changing SIGNED to UNKNOWN before the HTTP call. A confirmed provider response is a hint. Finalized Solana transaction bytes must match the signed payload. Reconcile the payer's fee in lamports and the input and output token-account deltas in raw units, checking the owner, mint, exact input and signed output floor. Commit the receipt and terminal state together. A finalized failed swap with unchanged token balances posts its actual fee.

Recovery uses the original signature and approval ID. Concurrent retries settle once. A missing transaction stays UNKNOWN. Contradictory final evidence produces MISMATCH and fences the wallet. An expired SIGNED intent that never claimed submission can close as FAILED. [Execution ADR](adr/0006-local-execution.md)
## AR-S2 forward Paper portfolio

Each AR-S2 Paper entry is 5–7.50 USDC. With 30 USDC settled, 8 active, 20 protected and 2 reserved for fees, the first order is 5 USDC. The target increases by 0.10 USDC per USDC of positive cumulative realized net profit, up to 7.50 USDC. The worker obtains a new Jupiter buy quote for the exact allocation and quotes the sale of its minimum token quantity. It repeats the capacity, freshness, impact and round-trip cost checks before committing the simulated fill.

The portfolio has one slot below 100 USDC of settled equity and six distinct-mint slots from 100 USDC. The six share a combined cost budget of 30% of settled equity. Each entry divides the remaining budget across the unfilled slots, rounds down to atomic units and respects free cash and fee reservations. At 100 USDC the six slots can each receive 5 USDC. If available cash or the remaining per-slot allocation falls below 5 USDC, the engine waits. Pending fills and stranded holdings occupy slots. Withdrawals from the protected reserve and leverage are disabled. A 10,000 USDC aspiration does not change these limits.

Each position retains its own cost, exit profile and realized result. It exits on a security or operator signal, a net stop of 2% of cost including the buy fee, or a 90-minute deadline. At 5 USDC net gain it normally sells in full. A fresh, matching DEX observation with positive five-minute momentum and more buys than sells enables a trailing floor at the greater of 5 USDC and 80% of peak net gain. Losing the momentum signal triggers exit, and 10 USDC triggers a full take-profit. Execution uses the next valid quote on the entire remaining quantity. A missing route leaves an open liability. Ledger reconciliation closes a position and frees its slot. Earlier micro positions retain their original exits after restarts and strategy changes.

The entry model was trained on the one-USDC micro experiment. Its win-probability target describes that short horizon. Growth outcomes require their own prospective exact-size evidence and walk-forward calibration. [Research contract](05-quant-engine.md)
