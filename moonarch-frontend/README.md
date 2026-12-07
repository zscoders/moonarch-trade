# moonarch.trade terminal

The [local Compose stack](../moonarch-backend/README.md) runs the terminal, API and PostgreSQL together. Open [Autonomous Trade](http://localhost:3100/auto-trade) to switch between Paper and Live Market. The terminal follows the [Auto Trade prototype](../moonarch-docs/ui/index.html#agent). In Token lifecycle, use Candidates or Rejected and select Inspect to review gate reasons and replay a decision. In Paper, the **Paper strategy** selector chooses AR-S1 or AR-S2 for entry decisions. The engine header shows the applied strategy. The Paper workspace streams positions, reconciled exits, ledger postings and executable equity. Live Market shows the public screening archive. Market feeds shows the recorded provider activity. Event replay supports source filtering, payload inspection and paging within a fixed snapshot.

Overview and Autonomous Trade share an interactive SOL / USDC chart. Select a range or use the arrow keys on the plot to inspect observations in WIB. Paper also shows executable portfolio growth. Chart pages request `market=1` on the existing portfolio stream. Market frames carry the latest provider observation, while workspace reads supply history and recovery data. The market worker waits five seconds between successful DEX Screener reads. The chart uses the provider observation time, including cache age. The most recent hour retains individual recorded observations, with five-minute buckets for older history.

For frontend development, start the backend services from `moonarch-backend/` with `docker compose up -d --build api`. From this directory, run:

```sh
pnpm install --frozen-lockfile
pnpm dev
```

Open [the development terminal](http://localhost:3000/auto-trade). The server-side workspace route uses `MOONARCH_API_URL`, defaulting to `http://127.0.0.1:8180`. Browser requests stay on the frontend origin. The terminal uses the bundled Onest font.

Run `pnpm lint` and `pnpm build` for the frontend CI checks.

Open **Research Lab** in the sidebar to compare AR-S2 with AR-S1, choose a walk-forward fold or frozen training run, and inspect local decisions. The header switches between Paper and Live Market on the same experiment. [Compact Hyperzen layout](../moonarch-docs/docs/12-ui-design.md)

Open [Wallet](http://localhost:3100/wallet) in a browser with the Phantom Solana extension to verify your address. The Live Market workspace adds an unsigned Jupiter preview. Local execution receipts report actual fixture or local-cluster amounts stored by the backend signer. [Phase 5 wallet contract](../moonarch-docs/docs/07-wallet.md#phase-5-local-boundaries)
