# moonarch.trade local foundation

From this directory, with the sibling `moonarch-frontend/` checkout present, run:

```sh
docker compose up -d --build --wait
```

Open [Auto Trade](http://localhost:3100/auto-trade). **Paper** selects the persistent virtual account. **Live Market** selects a separate virtual account on the same live feeds. The selection is in the URL and survives reload. The market workers feed a shared PostgreSQL archive for both views. Market snapshots refresh every 15 seconds. Paper portfolio snapshots stream every second. A missing feed, stale observation or disconnected API is shown explicitly.

Compose binds web and API ports to loopback and places PostgreSQL on a private network with local trust authentication. Set `MOONARCH_WEB_PORT` and `MOONARCH_API_PORT` to override the host defaults (3100 and 8180). The trading controls require an operator session. Paper commands also require the server-held control capability.

## Google account registration and login

Create a **Web application** OAuth client in Google Cloud. Register the frontend origin followed by `/api/auth/google/callback` as an authorized redirect URI. The default Compose URI is `http://localhost:3100/api/auth/google/callback`. For `pnpm dev`, use port 3000. Select the External audience to allow accounts outside your Google Workspace. Moonarch requests only OpenID and email. [Google audience settings](https://support.google.com/cloud/answer/15549945?hl=en) [Google OpenID Connect setup](https://developers.google.com/identity/openid-connect/openid-connect#appsetup)

Set these variables in the ignored `moonarch-backend/.env` for local Compose or in `~/moonarch-foundation/.env` on the VPS. Use the exact frontend origin with no trailing slash. Public deployments require HTTPS.

```dotenv
GOOGLE_CLIENT_ID=
GOOGLE_CLIENT_SECRET=
MOONARCH_PUBLIC_ORIGIN=http://localhost:3100
```

After saving local settings, run `docker compose up -d --build api web` from the backend directory and open `/login`. The first verified Google sign-in registers the account by its Google subject and creates an eight-hour session. Returning users keep their account even when their email changes. Each user can connect Phantom with a signed challenge on the Wallet page. Signing out revokes the Google session.

The operator controls the shared trading engine and integrations. Existing installations retain their enrolled operator. On a new installation, an administrator can reserve that role once for a verified Gmail or Google Workspace address in PostgreSQL with `INSERT INTO local_google_operator (pending_email) VALUES ('operator@example.com') ON CONFLICT (singleton) DO NOTHING;`. At the next sign-in the API binds the role to that Google subject. User registration is independent of this role.

## Market feeds and replay

Open **Market feeds** to inspect the four lanes. Under **Event replay**, choose a source, select **Start replay** and open a row for its payload. **Next events** pages through the frozen selection while new observations continue to arrive. These public reads leave session balances untouched.

Solana ingestion and finalized mint/pool reads default to PublicNode mainnet. Set `MOONARCH_SOLANA_RPC_URL` to select another HTTPS mainnet RPC. For the Helius holder index, put `HELIUS_API_KEY` from a Free project in the ignored `moonarch-backend/.env` file and run `docker compose up -d --no-deps --wait api` from the backend directory. The API sends this key only to the Helius mainnet RPC. For authenticated Jupiter quotes, set `JUPITER_API_KEY` in the same environment. [Helius plans](https://www.helius.dev/pricing) · [Ingestion contract](../moonarch-docs/docs/03-integrations.md#phase-1-market-ingestion)

## Token screening

Discovery polls Jupiter’s 5-minute trending list every minute and its 24-hour list every two minutes. A daily candidate needs rising 24-hour and 5-minute prices on a supported DEX Screener pool with sufficient liquidity and more buys than sells in the last five minutes. Two of every eight screening turns can revisit a supported trending pool after 60 seconds when a newer observation arrives. Each entry requires a new security screen and executable quotes.

Discovery also polls GeckoTerminal's new Solana pools every minute. It matches PumpSwap pool addresses on DEX Screener and retries pending matches for up to 30 minutes. One of every eight screening turns prioritizes a recent launch and can refresh its evidence after two minutes.

For a PumpSwap pool aged 5 to 30 minutes at the DEX observation, AR-Sample requires two-sided activity with more buys than sells, price impact up to 50 bps per leg, and a five-minute gain above the quoted round-trip cost plus both simulated fees. AR-S2 can issue `EARLY_MOMENTUM` once at least 20 earlier eligible outcomes across three mints have matured for training. Its subsequent calibration window must include at least eight fully resolved eligible outcomes across three mints with positive net returns in aggregate and when equally weighting mints. A BUY also requires calibrated risk and a qualifying model prediction with positive expected net proceeds.

In **Token lifecycle**, open **Candidates** or **Rejected** and select **Inspect** to inspect each gate, its reason and the recorded features. **Replay decision** checks the recorded snapshot against the same archived inputs. **Refresh decisions** opens a new snapshot watermark. The discovery and evidence links identify the exact data used. Both workspaces share this read-only archive. The [screening rules](../moonarch-docs/docs/04-security-intelligence.md#implemented-phase-2-screen) describe supported pools and coverage.

## Paper trading

Paper and Live Market each start with 30 virtual USDC (8 active, 20 protected, 2 for fees). Select a simulation strategy and start the selected account in Auto Trade. Inspect open positions under **Active Trades** and reconciled exits in the session ledger.

**AR-Sample/1** collects executable outcomes independently of model predictions. It starts at one USDC and uses fresh buy and reverse quotes, a maximum impact of 100 bps per leg, and a 150 bps round-trip budget including simulated fees. A replay-verified screen must show a checked mint, sufficient reported depth, verified pool vaults, in-band market cap, pool age and recent buying activity. Selected incomplete activity, holder, lock, funded-depth and organic-flow findings are recorded with the strict Shield verdict. Known mint, withdrawal, concentration and missing-route risks block sampling. The sampler exits at +3%, −2%, or 180 seconds when an executable exit is available. Three consecutive losses pause new sampling for 15 minutes after the last exit. Daily loss, drawdown, and capital limits continue to apply.

AR-S1 uses strict Shield PASS. AR-S2 requires the model available at screen time to issue a BUY. Its virtual trial fits median net proceeds after costs on historical one-USDC probes with comparable impact and round-trip costs. It requires at least 20 resolved probes across three mints and eight earlier calibration probes. The trial also tests the DEX 24-hour price change and the share of hourly transactions in the last five minutes. It uses those features when they reduce mean absolute error on at least eight resolved earlier calibration probes across three mints and produce distinct scores. On an eligible screen the trial compares its prediction with the median score of other eligible mints in the preceding 64 screens. Each mint contributes its latest score. With fewer than three peers the model uses its frozen calibration median. Both classifiers must be calibrated and predicted distress must be at most 1%. A trial can select a negative predicted net return. Filled trials record `PAPER_MODEL_TRIAL`, the AR-S2 policy ID and the source model run. AR-Sample has its own policy ID.

Research Lab counts each model BUY and reports how many have an observable micro exit. The portfolio replay stops when an open trade has an unknown outcome. Auto Trade shows AR-S2 forward positions, wins and realized net from the selected virtual account at its actual order size. Three consecutive realized losses by AR-S2 or AR-Sample trigger a 15-minute cooldown for that strategy. Daily loss, drawdown and available capital are account-wide. When quote capacity is limited, the observer serves eligible screens first.

The optional `--entry-reference-trial` setting for `train`, `watch`, and `verify` uses a frozen comparison group when fewer than three recent peer mints qualify. Each previously eligible mature mint contributes its latest calibration score. At least three distinct mints, positive hourly net buy volume and price change, and a five-minute gain covering the round trip and both fees are required. Additional buys carry `PAPER_MOMENTUM_TRIAL`. The simulator checks the minimum proceeds again at the account’s order size. The setting is stored in the artifact and defaults to off. New prediction rows carry the database write time in `prediction.recordedAt`, alongside the screen time in `prediction.at`.

Auto-compounding uses the shared settlement policy in `internal/capital`. A reconciled gain above the account's prior realized high allocates 70% to active cash, 20% to protected reserves, and 10% to the fee buffer, with sub-unit rounding retained in active cash. Future real-balance Live execution must use this policy by default on its own finalized net settlements and size orders from its own available capital. The current Live Market uses simulated receipts. A session can remain idle while no candidate qualifies. Compose provisions a server-side control capability for the loopback terminal. For a host API and frontend, configure the same private `MOONARCH_CONTROL_TOKEN_FILE` for both processes. [Policy and acceptance evidence](../moonarch-docs/docs/adr/0004-paper-baseline.md)

## Paper agents

The token chart loads one-minute USD candles from GeckoTerminal. For PumpSwap and Orca Whirlpool pools, the API subscribes to confirmed Solana swap logs for the selected pool and pushes each observed execution price to the browser. Switching pools closes the previous subscription. Other venues show historical prices. The API uses `MOONARCH_SOLANA_RPC_URL` or the existing `HELIUS_API_KEY` for the live feed, with a public mainnet endpoint as the default. The configured RPC must support WebSocket `logsSubscribe`.

[Paper Agents V2](http://localhost:3100/paper-agents) runs five rule-based experiments. Migration 044 creates separate paper sessions, preserves operator pauses and retires V1 entries. V1 positions continue through their existing exits. The archive reports V1 results separately. Each V2 account starts with 8 USDC active, 20 protected and 2 for fees, and can hold one 1 USDC position. These workers only request prices and record simulated fills. No wallet, signer or model key is required.

Each worker has its own persisted cursor and scores the latest fresh full screen per pool, including screens outside the old sampling set. Cheap preflight skips remain on the scanner tape. Resuming a paused worker starts at the next screen. A signal needs the minimum points and every required condition below. Scores measure signal strength on a 100-point scale and do not predict win probability.

| Policy | Minimum | Required | Points for each observed condition |
| --- | ---: | --- | --- |
| AR-Blitz/2 | 65 | Five-minute gain above costs | Momentum after costs 40, volume spike 25, accelerating trades 20, buyer pressure 15 |
| AR-Sage/2 | 70 | Negative hourly return and positive five-minute rebound | Pullback 35, rebound 25, buyer pressure 20, rebound above costs 10, organic buying 10 |
| AR-Hype/2 | 65 | Jupiter trending observation within five minutes | Trending 40, buyer pressure 25, momentum after costs 20, accelerating trades 15 |
| AR-Hex/2 | 80 | Strict Shield PASS with trace and distributed holders | On-chain check 30, distribution 30, positive net flow 20, organic buying 15, buyer pressure 5 |
| AR-Ghost/2 | 65 | Buyer pressure, five-minute return between −1% and +2%, and either rising buyer share or positive net flow | Rising buyer share 30, buyer pressure 25, quiet price 20, positive net flow 15, organic buying 10 |

Buyer pressure requires at least two buys and more buys than sells over five minutes. Volume and trade rate spikes exceed 1.5 times the hourly average rate. Ghost compares the share of buys with the preceding 55 minutes and awards points for an increase of at least ten percentage points. Organic buying requires at least 60% organic buy volume over one hour. Distribution requires at least 99% holder coverage with at most 25% in the top ten.

All signals still require replay-verified evidence, the paper security screen, market freshness, capital checks and fresh two-sided quotes with at most 50 bps impact per leg and 150 bps round-trip cost including fees. Blitz and pools younger than 30 minutes also require momentum above fresh costs. The other strategies can test smaller moves in mature pools. Identical quote requests for a screen can be shared. Each account independently rechecks its order before committing. BUY decisions are intents. Only reconciled ledger entries generate BUY and SELL fills. Standard exits use +3%, −2% or 180 seconds. Earlier security exits can apply. Unavailable sell routes leave positions stranded until a fresh quote returns.

Compare signals before risk checks, closed trades, realized net after fees, return on the initial 30 USDC, win rate and maximum settled drawdown. Equity includes open exposure only while priced. Expand a recent score for its components. A high score can still be rejected by a required condition or an execution check. Pausing entries leaves exits active.

### Blitz 24h compounding experiment

Migration 045 starts one independent 24-hour paper window alongside Blitz V2. The experiment inherits the baseline's initial pause or fault as a pause. Restarts, pauses and resumes never reset the clock. This account begins with 30 simulated USDC split into 18 active, 10 protected and 2 for fees. Each new position uses one third of settled capital rounded down to the USDC micro-unit. Both wins and losses change the next order. The five V2 comparison accounts retain their allocations and history.

Blitz 24h scores positive five-minute price change and buyer pressure at 40 points each, with 10 each for rising trade rate and volume spike. Either 40-point signal can qualify. Security checks, early-pool checks, loss limits and two fresh quotes at the actual order size still apply. The account holds one position at a time and accepts at most five entry intents in any rolling 10 minutes, including pending buys. There is no minimum trade count.

While Blitz 24h has room to enter, the momentum scanner can pick up either signal even if the five V2 agents are paused. On pools at least 30 minutes old, a rate-limited one-USDC probe or a probe blocked only by price impact or round-trip cost can trigger a fresh quote pair at the actual position size. Security and market checks still apply. Both legs must be at most two seconds old, with impact up to 50 bps per leg and total cost up to 150 bps including fees. A throttled entry gets one retry of the whole pair, subject to the worker deadline. The archived report stays unchanged. Later screens can still trigger security exits.

Exits trigger on +50% net of simulated fees, −2% net, 100 seconds, a safety condition or the end of the window. A trigger requires an executable price to settle and cannot guarantee a fill at that threshold. After expiry entries stop and pending positions keep seeking a sell route. The panel reports the final settled balance once all exits reconcile, including any delayed exit after the cutoff. The curve shows settled capital by closed trade. The experiment is separate from the V2 rankings and has no wallet or signing path.

## Operations

- `docker compose ps` and `docker compose logs api` show service health and polling failures.
- `GET /healthz` checks the API process. `GET /readyz` checks the database. `GET /v1/engine/health` reports the market worker heartbeat and feed freshness.
- `docker compose down` stops the local stack and preserves the named data volume. Startup applies embedded Goose migrations under a PostgreSQL advisory lock. Restarting restores the same sessions and last market observation.

## Development and verification

Use Go 1.26.11 as pinned in go.mod. For a host API, set `DATABASE_URL` to a local PostgreSQL database and run `go run ./cmd/api`. The default listen address is `127.0.0.1:8180`. Any `MOONARCH_LIVE_ENABLED` value other than empty or `false` is refused at startup.

```sh
go vet ./...
go test -race ./...
```

Set `MOONARCH_TEST_DATABASE_URL` to a PostgreSQL test database for the persistence suite. It creates and removes its own schema. The backend CI job supplies this database and builds the API image.

To reproduce the deterministic cycle alone, run `go test -race -count=1 -run TestPaperCycleRecovery ./internal/workspace` with the test database configured. To inspect the same candidate through a browser, use a separate, empty PostgreSQL database named `paper_ui_fixture`. Set `MOONARCH_PAPER_UI_FIXTURE_DSN` to that database and `MOONARCH_CONTROL_TOKEN_FILE` to a private file containing a random 64-character hex key. Run `go test -count=1 -timeout=25m -run '^TestPaperUIWorkers$' ./internal/workspace`. Point a separate frontend process at `http://127.0.0.1:8184` with `MOONARCH_API_URL` and the same key file. Start Paper in that UI. The test harness supplies synthetic observations and quotes through the normal engine. For a crash drill, start it with `MOONARCH_PAPER_UI_HOLD=true`, pause after the BUY, then restart it against the same database with the variable unset. The normal 180-second maximum hold applies throughout.

The [foundation ADR](../moonarch-docs/docs/adr/0001-local-foundation.md) records scope and delivery order. The [Auto Trade contract](../moonarch-docs/docs/15-auto-trade.md) owns the session interface.

## Local AR-S2 research

From this directory, run the local stack and open [Research Lab](http://localhost:3100/research-lab).

```sh
docker compose up -d --build
docker compose run --rm --no-deps research train
docker compose run --rm --no-deps --entrypoint python research -m unittest -v test_research
```

Compare discoveries over a frozen range of local AR-Shield screen IDs. Supply the last screen before the desired interval and the final included screen, as in the example below.

```sh
docker compose exec -T db psql -X -v ON_ERROR_STOP=1 -U moonarch -v after_screen=657 -v through_screen=663 < sql/compare_discovery.sql
```

Pass `-v rule_version=ar-shield/2` to compare current screens. The default reproduces the original v1 comparison. The report takes the latest screen per pool in that interval, assigns overlapping pools to `both`, and reports raw quote coverage, median peak impact, the 50 bps check and full PASS separately. `unverified_impact` counts evaluated impacts lacking a matching raw pair or differing by more than 0.0000001 bps. The token detail endpoint `GET /v1/tokens/<mint>?snapshot=<id>` returns the archived quote attempts and replay verdict.

The research observer collects quote-only exit observations. The research worker checks for a new screen or model every two seconds. Fitting runs on a separate connection so inference can continue throughout the 15-minute retraining cycle. To reproduce a run, pass its manifest watermarks as `train --screens N --quotes M` using the same code and package versions. An existing identical run returns its cached ID. Use `verify --screens N --quotes M` in place of `train` to refit from scratch and compare the stored model and report. Reports are available at `GET /v1/research?mode=PAPER` or `mode=SHADOW`, with optional `run=<sha256>`. Stop the two research services with `docker compose stop research research-observer`. PostgreSQL retains the archived evidence and reports. [Phase 4 policy](../moonarch-docs/docs/05-quant-engine.md#phase-4-replay-experiment)

Migration 046 adds a shared PostgreSQL quota for Jupiter reads by paper accounts, market discovery, screening and the research observer. Requests start at least 1.05 seconds apart. Exits and reverse quotes get first access to the next slot, followed by paper buys, other market reads and research. The shared cooldown honors Retry-After and the provider reset time on exhaustion. A 429 without a usable reset adds a two-second cooldown. Signing and wallet clients are separate. The scanner skips round-trip probes for pools already blocked by definitive mint, pool or holder checks. Those snapshots remain on the security tape and do not start new research exit paths.

The scanner dedicates one worker to the ordinary rotation and one to eligible momentum. `MOONARCH_SCREEN_QUEUE_WORKERS` adds up to two concurrent first-pass captures (default `2`). The first favors supported pools discovered in the past five minutes and falls back to the oldest queued pool. The second drains the oldest queue entries. Both pause for one minute after RPC or DEX throttling and honor the shared Jupiter cooldown. Set the value to `0` to disable the two extra workers. Ordinary security captures wait `MOONARCH_SCREEN_INTERVAL` (default `5s`) after each completed capture. End-to-end decision time also includes upstream reads. The observer can miss exit ticks under load. A complete research path requires every scheduled quote. A single database-elected observer reads the indexed schedule, spaces research requests at least 2.5 seconds apart and honors Jupiter rate-limit resets. Each exit tick opens at decision time plus 15 × tick seconds and expires 15 seconds later. A restart resumes only the still-open windows. The observer logs stored, missing and errored ticks for newly closed paths each minute.

To request a repeat of a frozen discovery cohort, run this from the backend checkout. Record the returned watermark; pass it explicitly as `-v after_screen=N` when retrying the same request. The first new screen per discovery is the sample, including blocks and incomplete observations.

```sh
docker compose exec -T db psql -U moonarch -v baseline_from=658 -v baseline_through=699 < sql/request_rescreen.sql
```

After the last 195-second window closes, freeze both watermarks. Run `sql/audit_exit_coverage.sql` with `baseline_from`, `baseline_through`, `after_screen`, `screen_through` and `quote_through`. The read-only exporter accepts the same cohort boundaries as `-cohort-from`, `-cohort-through`, `-after-screen`, `-screens` and `-quotes`, plus `-evaluate-rule ar-shield/1` or `ar-shield/2`. It verifies the recorded decision before evaluating the requested rule and reports both versions.

## Phase 5 execution

Open [Wallet](http://localhost:3100/wallet) to connect Phantom and approve its login message. Switch to Live Market and choose **Build unsigned order** to inspect one USDC against wrapped SOL. The generated watch-only address is disposable. The signer runs as a separate host command with a dedicated development key. [Wallet and signer contract](../moonarch-docs/docs/07-wallet.md#phase-5-local-boundaries)

For a repeatable end-to-end rehearsal, set `MOONARCH_TEST_DATABASE_URL` to an isolated PostgreSQL database, then run the following command. It starts local Jupiter-compatible and Solana RPC HTTP fixtures, signs Solana v0 messages, exercises BUY and SELL and verifies the PostgreSQL receipts. Each test uses a private schema.

```sh
go test -race -count=1 -v -run 'TestPhantomProof|TestJupiterLocalLifecycle' ./internal/workspace
```

With a provisioned private local validator, Jupiter-compatible fixture and migrated PostgreSQL database, set `DATABASE_URL` and run the signer directly.

```sh
go run ./cmd/local-execution -approval approval.json -key dedicated-local-keypair.json \
  -jupiter http://127.0.0.1:8788 -rpc http://127.0.0.1:8899
go run ./cmd/local-execution -resume <intent-uuid> \
  -jupiter http://127.0.0.1:8788 -rpc http://127.0.0.1:8899
```

Supply the reviewed local route in the approval file. `ID` is a fresh UUID, `PolicyVersion` is `local-jupiter-v6-token-swap/1`, `Genesis` is the local genesis hash, and `Expires` is an RFC 3339 time within five minutes. `Payer`, `InputMint`, `OutputMint`, `Pool`, `Authority`, `SourceVault`, `DestinationVault`, `PoolMint` and `PoolFee` are public keys verified against the local pool deployment. `Input`, `Minimum` and `DailyInputCap` use raw token units. `FeeCap` and `DailyFeeCap` use lamports. The local payer owns pre-existing SPL token accounts for both assets. Use mode 0600 for its Solana keypair file. The command checks a pending signature every two seconds within a 20-second deadline. Resume the same intent after a timeout. Terminal outcomes and reconciled amounts appear in Wallet when the CLI uses the same database as the terminal.

### Private validator settlement drill

Set `MOONARCH_TEST_DATABASE_URL` to a disposable PostgreSQL database. The following drill creates a private Agave ledger, an ephemeral OpenBao instance, an Ed25519 Transit key with export and plaintext backup disabled, and a five-minute sign-only credential. It checks a finalized deposit, submits two reviewed orders to the private validator and resolves a deliberately lost acknowledgement for each. Each run uses a fresh database schema. The validator needs free loopback TCP ports 18899, 18900 and 18999 and a local dynamic port range 19100–19200.

```sh
python3 services/qualification/validator.py --validator /path/to/solana-test-validator \
  --bao /path/to/bao --router-program /path/to/router.so --swap-program /path/to/swap.so
```

The acceptance used Agave 4.4.2 and OpenBao 2.7.3. `TestAgaveFullExit` pins the SHA-256 digests of the public Jupiter v6 and SPL Token Swap program binaries it loads. To obtain a read-only copy, use `solana program dump --url <read-only-mainnet-rpc> <program-id> <output.so>` for each program ID in that test. Retain the verified files for future runs because public deployments can change. The local HTTP order builder fixes the pool and route, while Agave executes the actual programs. [Agave release](https://github.com/anza-xyz/agave/releases/tag/v4.4.2) · [Transit signing API](https://openbao.org/docs/api/secret/transit/)

To sign a reviewed approval with an existing local Transit service, replace `-key` with `-transit http://127.0.0.1:8200 -transit-key <name> -transit-version <version> -transit-token-file <private-file>`. The token file must grant its owner exclusive read access. Give the credential only `update` on `transit/sign/<name>`. The CLI verifies the signature against the approved Solana payer. Resume a pending intent by UUID using the documented recovery command.

For a persistent private ledger, pass the API process `MOONARCH_PRIVATE_RPC`, `MOONARCH_PRIVATE_GENESIS` and `MOONARCH_PRIVATE_PAYER`. Use the RPC on the literal loopback address of the API's network namespace. These values are public. Wallet displays the dedicated address, finalized slot, SOL lamports and USDC atomic units after a successful Phantom login. The mainnet watch-only address is displayed separately.

## Phase 6 qualification

Start Paper from Auto Trade and verify that Live Market opens the Shadow workspace. For the optional sampler, set a random private `MOONARCH_PROBE_TOKEN` of at least 32 characters for both the API and probe. The sampler reads readiness, process counters and both session portfolios once per minute for a fixed 168-hour window. It records every failed sample in its own SQLite volume. It has no control token, database credentials or signing key.

```sh
docker compose --profile qualification up -d --build qualification
docker compose exec -T qualification python -B /app/probe.py report
python3 services/qualification/probe.py load --api http://127.0.0.1:8180 --seconds 30
```

After the sampler exits, use `docker compose run --rm --no-deps qualification report`. Reuse the same volume after interruption. A failed sample, changed session/API identity or sample interval over 90 seconds disqualifies continuity. For a new release, set `MOONARCH_QUALIFICATION_RUN` to a fresh filename stem and pass the corresponding `--db /evidence/<stem>.sqlite3` to the report. Preserve the earlier file.

Run the following from the backend checkout. Set `MOONARCH_TEST_DATABASE_URL` to a **dedicated test PostgreSQL database**. The replay test creates a temporary schema and offers 10,000 events/s for `MOONARCH_QUALIFY_SECONDS` (1–60, default 1), followed by a one-second 30,000/s burst. It verifies the frozen archive and a reconciled Paper exit. Its achieved throughput includes drain time. The fault drill creates a disposable Compose project with private networking, fresh storage and its own generated capability. It pauses its database, kills its API and removes its own volume on completion.

```sh
go vet ./...
go test -race -count=1 ./...
MOONARCH_QUALIFY_REPLAY=1 MOONARCH_QUALIFY_SECONDS=30 go test -count=1 -v -run '^TestQualificationReplay$' ./internal/workspace
go test -run '^$' -bench BenchmarkShieldReplay -benchtime=1000x -benchmem ./internal/shield
GOTOOLCHAIN=go1.26.11 go run golang.org/x/vuln/cmd/govulncheck@v1.10.0 ./cmd/local-execution ./cmd/api
docker compose build api qualification
python3 services/qualification/drill.py
```

The [qualification decision](../moonarch-docs/docs/adr/0007-qualification.md) records the machine used, measured limits and open release gates.

### Direct Phantom mainnet trading

Wallet → Trade with Phantom uses the address verified by the signed login. Enable this mode with `MOONARCH_PHANTOM_MAINNET_ENABLED=true` in the deployment environment. Keep the wallet page open to approve strategy entries and exits. Reopening the page requires starting the browser session again. [Supported routes, funding and execution limits](../moonarch-docs/docs/07-wallet.md#mainnet-swaps-signed-by-the-connected-phantom)

### Autonomous trading with an isolated signer

The optional `swap-signer` service uses the existing Phantom wallet address. The API worker requests validated swaps through a Unix socket and runs independently of browser and login sessions. The signer holds the wallet key in its own container. Its private files and persistent journal are mounted exclusively into that container. It builds Jupiter Whirlpool/PumpSwap transactions itself, verifies on-chain accounts and simulated wallet changes, and fixes both source and destination token accounts to the configured wallet. The existing receipt worker broadcasts persisted signatures and reconciles finalized receipts.

The signer policy specifies the maximum USDC per BUY, signed BUY allowance over a rolling 24 hours, slippage and number of signed transactions over 24 hours. The example uses 1 USDC per BUY, 20 USDC per 24 hours, 50 bps slippage, and 100 transactions including exits. The worker currently sizes BUY orders at 1 USDC. Slippage may be configured from 1 to 50 bps. SELL is restricted to the complete remaining position from a finalized BUY recorded by this signer. Failed or expired signatures conservatively consume the rolling allowance. A new order waits until the previous signature has a terminal chain outcome. Receipt mismatches halt signing. One transaction slot is reserved for an exit when admitting a BUY.

Provision the existing wallet's exported private key directly on the host into `wallet.json`, with owner-only permissions. This file accepts the Phantom base58 private key or a Solana JSON keypair array. Set its owner to the signer container UID 65532. Keep the key out of chat, source control, worker environment, and logs. Place `policy.json`, based on `services/swap-signer/policy.example.json`, beside it and set `wallet` to the same public address. The signer rejects a key/address mismatch. On local Compose the default private directory is `moonarch-backend/signer-private`. On the production release layout it is `~/moonarch-foundation/swap-signer`. An absolute `MOONARCH_SIGNER_DIRECTORY` overrides either path.

For the production release, run `sudo python3 ~/moonarch-foundation/current/install-signer.py` from your own interactive SSH terminal. The helper prompts for the existing public address and then accepts the account private key with terminal echo disabled. It derives the public key independently, checks the address, installs owner-only files and starts the signer and API. Existing key files are preserved. It restores the previous API configuration if activation fails. The final check prints only public limits and the wallet address. After success, start the saved strategy from Wallet.

For manual provisioning, set the following deployment options together with the existing Jupiter and RPC configuration. The socket path and wallet are public configuration values.

```dotenv
COMPOSE_PROFILES=autonomous
MOONARCH_SWAP_SIGNER_SOCKET=/run/moonarch-signer/signer.sock
MOONARCH_SWAP_WALLET=<existing-Phantom-public-address>
MOONARCH_VAULT_ENABLED=false
```

Build the API image containing `/usr/local/bin/swap-signer`, then start the `swap-signer` and `api` services with the autonomous profile. Local Compose supports `docker compose --profile autonomous up -d --build swap-signer api web`. Production uses the existing release image and environment files. Keeping `COMPOSE_PROFILES=autonomous` in the deployment environment includes the signer in subsequent release updates. The mainnet browser-signing flag is independent of this worker.

In Wallet, verify the configured Phantom address, select the strategy and rolling BUY budget, then choose **Start autonomous trading**. The displayed signer limits come from the isolated service. Reconnect after the login expires to change controls. The worker continues with the persisted trading plan and displays its last check time. **Stop autonomous trading** prevents new orders. Previously signed orders can still settle, and existing positions remain in the wallet until trading resumes or the owner handles them. Switching between browser and autonomous execution requires stopping the current mode and resolving its pending orders and open positions first.

Retain both PostgreSQL and the private `signer-state` volume across restarts and releases. The signer persists signatures before releasing them and retries the same signature after a lost response. Preserve the journal when restoring backups. Deleting it resets the signer's allowance history and loses its position tracking. A corrupt or inaccessible journal stops signing. The signer socket volume is shared read-only with the API and has no published TCP port. The key and policy mounts are read-only, and the signer container drops all Linux capabilities and prevents privilege escalation.

This isolation limits the API worker's signing interface. A host administrator or an attacker controlling the signer can still control the wallet key. Allowed swaps can also lose money through malicious tokens or manipulated pools. The configured amount and slippage limits bound permitted requests but do not guarantee execution quality or profit. The signer supports one configured wallet per deployment.

Verification uses synthetic keys and private database schemas. `go test -race ./internal/execution` checks recipient restrictions, signer policy and durable signature recovery. With `MOONARCH_TEST_DATABASE_URL` pointing to a disposable PostgreSQL instance, `go test -race -count=1 -run 'TestAutonomousSwapRecoveryAndStop|TestPhantomDirectTrading' ./internal/workspace` exercises BUY, lost signing response, restart, SELL, session independence and stop behavior.

### Multi-user Phantom signers

The `autonomous` Compose profile supports self-service registration of up to 10
wallets per Google account and 1,000 wallets per signer instance. Enable it from
the current CI/CD release on the host, without supplying any private key:

```sh
sudo python3 ~/moonarch-foundation/current/install-signer.py --multi-wallet
```

This sets `MOONARCH_SIGNER_MULTI=true`, enables the socket client and starts the
signer. The helper refuses to overwrite an existing single-wallet key. Existing
single-wallet deployments stay in their original mode until an explicit migration
preserves their journal. Never remove a journal to migrate or reset limits.

Users sign in with Google, connect a Phantom account, and use **Set up this wallet
for 24/7 trading** on Wallet. They enter only that account's exported Solana private
key, choose limits and sign a separate policy approval in Phantom. Switching
Phantom accounts allows registration of another wallet. Registration alone does
not start trading; **Start autonomous trading** persists the user's consent. The
wallet list shows all wallets owned by that account and permits stopping each bot
without an active Phantom session. Disconnecting Phantom does not stop bots.

The browser uses Web Crypto RSA-OAEP/SHA-256 with a one-time challenge label. Only
ciphertext traverses the application API. The signer checks the wallet's Ed25519
approval, account binding, expiry, nonce and key/address match. The approval binds
origin, owner, wallet, limits and encryption-key fingerprint. Policies cannot be
changed by a worker request without a fresh Phantom signature. Keys are stored as
ciphertext in the signer-only state volume; the wrapping private key also lives
in that volume with mode 0600. The API container mounts only the Unix socket.
Each wallet has a separate locked journal. Limit changes preserve spent allowance
and invalidate unsigned prepared transactions. Registry publication is atomic.

This is custodial signing with application-enforced swap restrictions. A compromised
signer container or host administrator can access wallet keys, including multiple
users' keys. Browser encryption does not protect against malicious frontend code.
It is not an on-chain guarantee against withdrawals. There is no custom vault,
key-export API, arbitrary signing API or withdrawal endpoint. The current strategies
buy 1 USDC per entry. User daily limits range from 1 to 50 USDC; slippage is capped
at 50 bps; transaction limits range from 2 to 1,000 per rolling 24 hours. Failed
signed attempts still consume allowance. Lowering transaction limits can delay
exits until allowance renews. Stopping leaves existing positions in the wallet and
already signed transactions may settle.

Back up the entire signer-state volume together, including `wallets/enrollment-key.der`,
all wallet configurations and their journals. Database-only backups do not include
these keys. Protect that backup like the wallets themselves. Never regenerate a
missing wrapping key or restore stale journals to resume trading. The signer fails
closed if a registered wallet journal is missing or invalid. Host/root isolation,
secure backups and a production custody review remain operational responsibilities.

The worker schedules up to four wallets concurrently, prioritizes least recently
checked plans and retains PostgreSQL advisory locks per wallet across API replicas.
One wallet's signer limit or failed swap does not consume another wallet's allowance.
Tests cover owner-bound enrollment, wrong key/address, replay/expiry, cross-wallet
signing, policy changes, restart recovery and independent buy/sell/stop cycles.
