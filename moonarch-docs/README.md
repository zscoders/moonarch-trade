# moonarch.trade / Autonomous trading blueprint

Development blueprint · 2026-12-06

Phases 0–3 run locally. Paper can execute the AR-S1 micro lifecycle and reconcile its ledger. Live Market opens a separate simulation account with its own compounded virtual balance. See the [local runbook](../moonarch-backend/README.md) and [validation record](VALIDATION.md).

moonarch.trade is a single-operator terminal for autonomous Solana spot trading. Auto Trade follows each opportunity from discovery and security screening through entry, monitoring, full exit and reconciliation. The research plan compares the AR-S1 baseline with the AR-S2 adaptive policy. Both identifiers refer to strategies within moonarch.trade.

Start implementation from the existing frontend and backend. The [workspace map](docs/14-backend-spec.md#workspace-layout) assigns code ownership and the [roadmap](docs/11-roadmap.md) defines delivery order. For Auto Trade, use the [execution policy](docs/06-trading-engine.md) for order transitions, the [workspace contract](docs/15-auto-trade.md) for operator controls and lifecycle views, and the [portfolio contract](docs/16-realtime-portfolio.md) for valuations shared with Overview.

## Start here

1. [Product requirements](docs/01-product.md)
2. [Architecture and data](docs/02-architecture.md)
3. [Provider integration](docs/03-integrations.md)
4. [Anti-scam intelligence](docs/04-security-intelligence.md)
5. [AR-S1 / AR-S2 quantitative model](docs/05-quant-engine.md)
6. [Adaptive execution and portfolio](docs/06-trading-engine.md)
7. [Phantom, signer and wallet security](docs/07-wallet.md)
8. [Persistence, contracts and APIs](docs/08-data-api.md)
9. [Research, simulation and acceptance](docs/09-testing.md)
10. [Deployment and operations](docs/10-deployment.md)
11. [Delivery backlog](docs/11-roadmap.md)
12. [UI specification](docs/12-ui-design.md)
13. [Research references](docs/13-references.md)
14. [Backend implementation specification](docs/14-backend-spec.md)
15. [Auto Trade UX and API contract](docs/15-auto-trade.md)
16. [Real-time portfolio valuation](docs/16-realtime-portfolio.md)
17. [Hybrid AI usage and cost management](docs/17-ai-cost-management.md)
18. [Low-latency performance architecture](docs/18-performance-architecture.md)
19. [Reliability and recovery](docs/19-reliability-recovery.md)
20. [Performance qualification](docs/20-performance-testing.md)
21. [Codex implementation instructions](AGENTS.md)

## Reference artifacts

- [Research profile](config/research.yaml) contains the provisional experiment parameters. It selects PAPER and disables live execution.
- [Decision schema](contracts/decision.schema.json) defines the decision payload shared by the engine and its consumers.
- [Interactive prototype](ui/index.html) demonstrates the terminal with synthetic data. The [UI guide](docs/12-ui-design.md) indexes the desktop and mobile previews.
- [Validation record](VALIDATION.md) distinguishes documentation and prototype checks from the evidence required before live trading.
