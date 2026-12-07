# moonarch.trade project instructions

Read the [blueprint and chapter index](README.md), chapters 01–20, the [research profile](config/research.yaml) and the [decision schema](contracts/decision.schema.json) before implementation. Update the chapter that owns a contract and link to it from other chapters.

Start each implementation phase with the existing [workspace layout](docs/14-backend-spec.md#workspace-layout) and [delivery backlog](docs/11-roadmap.md). Begin with inventory, architecture decision records and a P0 plan. Record deviations from repo conventions, blockers, test commands and results, assumptions and remaining work.

- Deliver the deterministic AR-S1 paper lifecycle through a reconciled full exit before adding AR-S2. Test duplicate events, restart, stale data, missing sell routes and failed execution. Use real provider interfaces behind adapters and label simulations.
- Keep credentials out of git and the protected reserve outside signer authority. Never request the main Phantom seed or sign arbitrary messages. Live stays disabled until all release gates pass and the owner explicitly approves mainnet broadcast. Human approval is required for model promotion. AI cannot change immutable limits.
- Use the [UI guide](docs/12-ui-design.md) for visual design and the [Auto Trade contract](docs/15-auto-trade.md) for controls and paginated lifecycle views. Prototype values are synthetic. Production screens must consume actual read models.
- Qualify recovery, stream resync, AI budgets and exit capacity on the existing server. Keep training and optional cloud AI off the exit path. Report measured performance and out-of-sample results. Treat the research profile as provisional.
