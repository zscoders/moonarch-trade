# AR-S1 baseline and AR-S2 adaptive quantitative engine
## Core feature registry (26 components)
| Feature | Definition / implementation |
|---|---|
| Rug probability | calibrated fraud classifier by horizon |
| Authority risk | deterministic mint/extension checks |
| Exit liquidity | reverse quote feasibility and impact at intended size |
| Round-trip cost | 1 - estimated reverse proceeds / buy notional; plus uncovered costs |
| Holder concentration | HHI and top-N supply fraction |
| Insider cluster risk | graph-based related holdings and behavior |
| Organic volume | organic/total volume |
| Liquidity stability | reserve changes, withdrawals and depth |
| Net money flow | (buy volume - sell volume)/(buy volume + sell volume) |
| Smart money flow | sum(w_i*(B_i-S_i))/sum(w_i*(B_i+S_i)) |
| Buy/sell imbalance | count or volume imbalance, explicitly labeled |
| Unique buyer growth | (unique buyers now - prior)/max(prior,1) |
| Volume acceleration | window volume / median comparable history |
| Momentum | log returns across horizons, realized volatility, price efficiency |
| Expected net return | sum(p_i*r_i) with mutually exclusive outcomes |
| Execution probability | empirical success conditional on route, age, fees, load |
| Fractional Kelly | binary approximation f*=p-(1-p)/b; shrink, cap, disable on uncertainty |
| Risk of ruin | simulated probability NAV falls below configured floor |
| Monte Carlo | block-bootstrap paths with correlated losses and tail shocks |
| CVaR | mean loss in worst alpha tail (specify quantile convention) |
| Adaptive sizing | min(cash, position cap, risk budget/stressed loss, liquidity cap) |
| Market regime | HMM or rules on returns, flow, volatility, liquidity, scam rate |
| Opportunity ranking | conservative net utility per unit capital/time |
| Capital allocation | reserve, active cash, fees, locked funds; no automatic refill |
| Profit lock | fraction of realized net gain after loss recovery |
| Cost efficiency | net edge versus fixed/variable execution cost |

Zero denominator or insufficient history => missing + quality flag, not optimistic score. Use aligned windows and consistent quote currency. Wallet weights based on pre-decision realized P&L, sample size, drawdown, copy latency, concentration and suspected insider activity. NMF measures signed trade flow, not literal external net capital.

## Models and features
AR-Shield: XGBoost fraud; AR-Alpha: LightGBM probability of executable TP before SL or timeout; AR-Exit: quantile regression for return/downside, execution cost and time. Start with interpretable logistic/trees and deterministic baseline. Triple-barrier labels use net executable exit prices, actual latency and fees. Tie intrabar outcomes conservatively; competing outcomes include timeout, stranded/rug, failed exits. Calibrate with separate validation (isotonic/Platt as appropriate); report Brier/ECE, uncertainty and OOD. Never treat weighted score as probability.

AR-S1 initial scoring weights: smart money 20, security 20, liquidity 15, flow 15, momentum 10, holders 10, structure 5, narrative 5. Security remains hard gate independent of score. Baseline score >=85 candidate only, 70–85 watch. Compare against no-trade and simple momentum.

## Implemented Paper score

The Phase 3 Paper policy `AR-S1/micro-1` requires a replay-verified, current AR-Shield PASS, a pool at least 30 minutes old, a $100k–$50m market cap under AR-Shield v5 ($200k–$50m on earlier replay versions), organic score of at least 60 and at least 300 observed control clusters. Full component weights are awarded for a qualified buyer, passing security, at least $100k liquidity, positive hourly net flow with at least 60% organic buy volume, positive five-minute and hourly momentum, covered holders with top-ten concentration at most 25%, and positive five-minute count imbalance. Missing narrative contributes zero. A qualified buyer has at least three matched inventory cycles in the sampled pool with at least 75% gross wins in quote units. Only prior finalized slots count. Repeated signatures contribute once. A score of 85 enables execution checks. Calibrated rug/win probabilities and expected-return estimates are Phase 4 research outputs.
## AR-S2 meta-controller
Choose policy, size, exit plan or WAIT from approved action space using context. HMM/rules identify bullish, rotation, sideways, high volatility, bearish, liquidity crisis, elevated scam activity. Strategies: momentum, smart money accumulation, organic flow, breakout, reversal, narrative rotation, post-migration. Do not launch-snipe by default. Contextual bandit with logged propensity and constrained exploration in paper only; live uses frozen approved policy with bounded inference. Bayesian updates / change-point detection can tighten or pause, never relax hard security. Evaluate GNN wallet graph, TCN/TFT and RL only after simpler baselines show value; RL in simulator, no unapproved online learning.

Objective: maximize E[log(W_T/W_0)] subject to reserve separation, drawdown/exposure, P(ruin)<=epsilon and CVaR budget; floor positive wealth in mathematical evaluation, report ruin separately. Ranking use lower-confidence expected net utility per time/capital; compare WAIT=0 after cost. No profit quota or minimum trades. Include tails and overlapping positions.

Example two-outcome EV with p=.75, gross gain=.08, loss=.04, cost=.015 gives .035 before fraud/timeout. With independent illustrative 1% total-loss outcome, EV=.99*(.75*.08-.25*.04)-.01-.015=.0245. This is arithmetic, not a forecast. If outcomes already net of fees do not subtract fees again.

## Lifecycle
Collect approved point-in-time data including rejected candidates; train offline; walk-forward validation, stress and shadow; human approval and signed model manifest; canary; rollback on drift. Track model/config/data versions, latency and prediction distribution. Retraining does not change live policy automatically.


## Phase 4 replay experiment

The local exporter freezes two PostgreSQL watermarks and retains up to 4,096 security snapshots, including rejected discoveries. Each row joins its original market evidence, decision-time features, score, qualified-buyer history and AR-Shield replay verdict. New screening pairs quote the reverse leg at the minimum token fill of the one-USDC buy. Older pairs retain their recorded size basis. A size mismatch excludes an executable entry.

Cohort analysis uses the export’s `pool` discovery sequence, joined to `discovery_cohorts` at or before the screen time. The comparison uses one screen per pool, with dual membership reported separately. Raw entry and reverse quote bodies are available on the immutable screen detail. They serve as an audit of the reported impact. Strategy training continues to use its versioned replay projection. [Cohort comparison query](../../moonarch-backend/sql/compare_discovery.sql)

A dedicated observer records exact-quantity Jupiter sell quotes on a 15-second grid for 180 seconds. For the micro policy, the first observed net +3% or −2% crossing or the final tick resolves the trade. A later security block can trigger an earlier exit. The virtual ledger models 0.001 USDC per side. A missing tick before the first barrier censors the outcome. An observed missing route can leave capital stranded. This grid limits time resolution and the estimates apply to the sampled one-USDC size.

For a repeat of a fixed cohort, select the first new screen for each original discovery after a recorded watermark. Keep the original discovery cohorts and count every pool. The exporter verifies the archived report against its version, then can evaluate the same fresh evidence with the original cohort's rule. Freeze the quote watermark after the final tick window closes at 195 seconds. The cohort export measures eligibility and exit coverage. Portfolio walk-forward also uses the intervening security decisions from the chronological archive to resolve security exits. Report missing observations, provider issues, valid twelve-tick paths and PASS with full paths separately. [Observer operation](../../moonarch-backend/README.md) · [Frozen coverage query](../../moonarch-backend/sql/audit_exit_coverage.sql)

| Head | Training target | Output |
|---|---|---|
| AR-Shield | Observed missing sell route or net loss of at least 50% during the window | XGBoost distress probability. A negative requires full route coverage. Confirmed fraud labels are outside this dataset. |
| AR-Alpha | Executable take-profit before stop, timeout or observed stranding | LightGBM probability with separate isotonic calibration when both classes occur |
| AR-Exit | Observed net return at the first micro-policy exit | LightGBM mean and 10th and 50th percentiles |

AR-S2 produces a model BUY when the shared entry gates pass, both classifiers are calibrated, the sample lies within observed eligible training support, and the configured risk and return thresholds pass. Incomplete calibration or novel features yield WAIT. A deterministic security block yields BLOCK. Trade-by-trade and portfolio metrics use the same simulator for all four strategies. The [evaluation protocol](09-testing.md#phase-4-walk-forward) defines the time splits.

The inference worker scores the recent screens for the latest Research Lab artifact and for the specific AR-S2 artifact available at each screen. The worker and Paper entry engine share the `paper_screen_model` mapping. Its model watermark must precede the screen and its creation time must be at or before the observation. Predictions are idempotent per run and screen. An expired screen cannot trigger a later Paper order. The [Paper strategy control](15-auto-trade.md) consumes these screen-specific predictions for simulated entries. Model qualification for live execution is a separate release decision.

Research Lab reports strategy-entry eligibility separately from model calibration. Each fold counts replay-verified PASS screens with the shared entry gate and a complete exact-quantity exit path. All twelve observations must have positive executable proceeds, a unique tick and a receipt time inside the tick window and evaluation cutoff. An early resolved outcome can train a head even when the full path is incomplete. A holdout with zero eligible entries supplies no trade-performance comparison.

### Growth observation and model interpretation

The growth Paper portfolio consumes the versioned AR-S2 micro entry vote alongside a fresh quote at the requested position size. Its larger profit targets and longer holding period define a new forward experiment. Historical $1 sell proceeds and the micro model's probability estimates cannot be scaled into returns for $5–$7.50 growth positions. The entry/readiness diagnostic and the growth observer distinguish market WATCH observations, replayed security PASS, full-quantity executable paths and reconciled Paper trades. The small-cap research compares an initial $100k–$200k market cap with later observed market caps over predeclared windows. Those observations measure market movement. Net return requires the position's actual token quantity, executable exit price and fees. [Paper sizing and exits](06-trading-engine.md#ar-s2-forward-paper-portfolio) · [Market evidence](../VALIDATION.md)
