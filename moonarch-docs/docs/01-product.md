# Product requirements
## Vision
moonarch.trade is an independent autonomous on-chain trading terminal with a shared engine managed by an operator. Users can register with Google and connect a personal Phantom wallet. Initial scope covers Solana spot with SOL or USDC settlement. The [research profile](../config/research.yaml) uses USD reporting with timestamped asset conversions. No futures, leverage, martingale, guaranteed returns, or automatic top-ups. Future chain support is optional. Default strategy fully exits a position and finds another opportunity; partial exit is an experimental variant only.

## Requirements
| ID | Requirement | Acceptance |
|---|---|---|
| P01 | Continuous discovery | Token mint, pool, provenance and event time available |
| P02 | Fail-closed security | Missing or stale required checks block entries |
| P03 | Adaptive strategy | Choose approved policy or WAIT; never override limits |
| P04 | Autonomous execution | Confirmed buy → monitor → sell → reconcile, recover on restart |
| P05 | Profit & capital | Report net realized P&L, reserve inaccessible to bot, no forced trading |
| P06 | Research | Replay, paper, shadow, live isolated by mode and ledger |
| P07 | Controls | Explicit live approval, pause entries, exit-only, kill signing |
| P08 | Observability | Explain each decision, quote age, fees, state, provider health |

## Users and flows
Operator opens paper terminal, configures experiment, observes candidates/decisions, reviews validation, connects Phantom for identity/deposit, approves limited dedicated wallet, enables live manually after gates. Can pause entries without abandoning exit monitoring. Emergency exit is best effort; illiquid tokens may be unsellable.

## Non-goals
No public custody or multi-tenant SaaS until legal/security review. No browser scraping of private APIs, trading through personal seed phrase, unapproved live policy promotion, or direct LLM access to keys. Market manipulation and insider activity are risk features, not strategies.

## Success metrics
Net return after all fees, drawdown, probability of ruin, tail loss, quote-to-fill deviation, failed exits, time-to-reconcile, unauthorized signatures = 0. No fixed profit target or forced daily trade count. $30 to $1,000 balance in three days requires ~221.83% daily growth; this is an extreme scenario, not a forecast.
