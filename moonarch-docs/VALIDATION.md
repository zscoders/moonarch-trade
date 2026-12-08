# moonarch.trade blueprint validation

Documentation and static prototype review · 2026-12-06

## Specification

- The README indexes all 20 chapters. Local Markdown links and section anchors resolve. The workspace layout matches the existing frontend, backend and documentation directories.
- Each documented HTTP method and path has one definition. Auto Trade owns session and operator controls. Overview and Auto Trade consume the same portfolio summary and equity history.
- The decision schema parses as JSON. The brand update changes only its title. The research YAML parses with PAPER selected, live execution disabled, automatic reserve refill disabled and cloud LLM calls disabled.

## Prototype

- Playwright loaded the local HTML into an offline Chromium page. All 14 desktop views, five lifecycle tabs and the expanded position detail rendered with the moonarch.trade wordmark.
- All 24 full-page PNGs were captured from the prototype at 1440 × 1000 desktop or 390 × 844 mobile viewports. All five mobile views fit the viewport width. PNG checks covered dimensions, checksums and image data.
- Browser checks covered the wordmark at 390, 768, 1024 and 1440 px, equity ticks, stale-feed recovery, the budget calculator at 500 calls/day ($3.00 per 30 days at the example rates), degraded health and recovery, pausing paper entries and the disabled live selector.
- The Phase 4 captures use the same bundled Onest font as the application. The standalone prototype loads Onest when its external font is available. Values, health indicators, budgets and price history are simulated.

## Phase 0 implementation · 2026-12-06

| Check | Local result |
|---|---|
| Backend | `go vet ./...` passed. `go test -race -count=1 -v ./...` passed with `MOONARCH_TEST_DATABASE_URL` pointing to a temporary PostgreSQL 17 instance. Tests exercised mode boundaries, provider identity, optional data, throttling, cache age, migration replay and session/snapshot recovery. |
| Frontend | `pnpm lint` and `pnpm build` passed. The Docker production build completed a frozen dependency install and TypeScript checks. |
| Compose | Built both images and started PostgreSQL, API and web. After recreating the API container, the paper session retained its ID and opening allocation. Readiness and the market worker health endpoint responded successfully. |
| Live market | The worker retrieved the configured SOL/USDC pool from the public provider. Both sessions could read the observation. The live execution mode request returned HTTP 403. |
| Browser | Verified Paper → Live Market → Paper, distinct persistent session IDs, reload and browser history, 390 px mobile layout, and recovery from an injected API 503 using Retry connection. No JavaScript page errors during the flow. |

The CI workflows are in the two application repositories. These results were collected locally. Hosted CI requires a remote push. The [roadmap](docs/11-roadmap.md) schedules AR-S1 paper fills, full exits and reconciliation in Phase 3. Live orders, model performance and server capacity still require the [research acceptance](docs/09-testing.md) and [performance qualification](docs/20-performance-testing.md) evidence.

## Phase 1 implementation · 2026-12-06

| Check | Local result |
|---|---|
| Real providers | The Compose stack recorded finalized Solana address activity, DEX Screener pool changes and discoveries, and Jupiter forward/reverse quotes. The public mainnet RPC and keyless Jupiter requests worked during this check. A provisioned Helius endpoint was not tested live. |
| Duplicate delivery and restart | A PostgreSQL count returned 4,288 records and 4,288 distinct source/key pairs. A frozen replay through sequence 1,145 returned 1,134 unique events both before and after restarting the API. Both full traversals produced SHA-256 `9ecc40d0b316927d9ba9d867786c1deeb35d9bd73aec899d55b392ba69f2b5c2` and retained both session IDs. |
| Backend | `go vet ./...` and `go test -race -count=1 -v ./...` passed with a separate PostgreSQL 17 test database. Covered concurrent duplicate delivery, atomic rollback, saved backfill boundaries, pruned history, actual local WebSocket resubscription, wrong mints, missing reverse routes, denied provider access and replay limits. |
| Browser | Playwright exercised the running Paper and Live Market screens. Each showed all four lanes. Source filtering, inspecting event JSON, fixed-boundary paging, session switching, reload, retry after a replay HTTP 503, and 390 px mobile width passed. Corresponding archived events matched across the two sessions. |
| Build | `pnpm lint` passed. Both Compose images built successfully, including the production Next.js and TypeScript build. Local readiness and live feed reads passed. |

The archive starts with the available Phase 0 reference observation, the initial bounded Solana page and forward market samples. The [ingestion ADR](docs/adr/0002-replayable-ingestion.md) describes recovery and coverage limits.

## Phase 2 implementation · 2026-12-06

| Check | Local result |
|---|---|
| Market archive | At screening watermark 63 there were 17 pool decisions for 16 distinct mints. All 17 were BLOCK. Snapshot 63 linked discovery 14601 to finalized RPC slot 478217365. The creator and top-ten concentration checks passed for that pool and liquidity, organic buys, quote impact and round-trip cost blocked it. |
| Paper | Playwright expanded a market decision, inspected the gate reasons, checked its discovery and snapshot links, recomputed the decision and paged the list. The Paper session displayed its $30 virtual account and locked signing. A separate live-data check of discovery 132, snapshot 66, showed 28 control clusters and a top-ten share of 96.65%. |
| Live Market | Switched from Paper in the terminal. Shadow showed the same archived decision and cluster figures, read-only session details and locked signing. Reload preserved the workspace. Decision filters, an empty PASS selection, recovery from a simulated HTTP 503 and the 390 px layout passed. |
| Passing path | A separate PostgreSQL database and API served a synthetic pool with 50 measured clusters. The production frontend in both modes displayed all passing gates, opened the exact evidence and verified replay. The market archive contained zero fixture reports. |
| Restart and duplicate delivery | The fixed page through snapshot 63 and the complete detail for snapshot 63 were byte-identical before and after API replacement. The detail SHA-256 was `49c669d34b2074e35d603d774a1e410af2ba87cbfa2ccd37cde88d7455633faf`. The database contained 80 snapshots and 80 distinct discovery/rule/predecessor keys at the audit. |
| Backend | `go vet ./...` and `go test -race -count=1 ./...` passed with PostgreSQL 17. Coverage includes authority and extension rejection, mismatched mints/vaults, LP redemption, decoded creator sales and withdrawals, stale and incomplete inputs, delegated cluster concentration, actual RPC filter shape, quote identity, duplicate writes, restart and malformed discovery recovery. |
| Frontend and stack | `pnpm lint`, the production Next.js/TypeScript build and local Compose startup passed. Browser checks used the production frontend and backend. |

The public mainnet RPC returned complete account scans for several PumpSwap mints. Partial holder responses and unsupported DEX programs are covered by fail-closed gates. The [security contract](docs/04-security-intelligence.md#implemented-phase-2-screen) records the supported pool model, bounded transaction sample and declared limits.

### Auto Trade prototype alignment

The local production build was compared with the desktop and mobile Auto Trade previews in `ui/previews`. Browser checks at 1440, 1024 and 390 px verified the Onest font, the 216 px desktop sidebar, horizontal mobile navigation, the engine and metrics layout, and all five lifecycle tabs. The page and expanded rejection details fit each tested viewport. The reference chart used archived Orca prices and the Paper portfolio view used the session’s opening allocation.

Paper and Live Market both exposed the recorded gate reasons, source links and replay verification. In an isolated database, one pending discovery appeared under Scanning and one verified PASS with 50 control clusters appeared under Candidates in both modes. PostgreSQL tests froze the discovery and screening watermarks, then inserted a new discovery and screened a pending pool during pagination. The original page retained its counts and membership.

## Phase 3 implementation · 2026-12-06

| Check | Observed result |
|---|---|
| Market archive | At snapshot 203 the current rule had 173 BLOCK decisions and zero PASS. The shared Paper account remained in Standby with 30 nominal USDC and zero positions. The positive scenario used a separate PostgreSQL database. |
| Screening and entry | In the isolated database, AR-Shield replay verified snapshot 7 with 500 observed control clusters. Six prior finalized synthetic swaps supplied three matched wallet cycles. AR-S1 scored 90/100, opened position 1 at 1 USDC and credited 9,990 raw units. Both quotes and wallet activity in this scenario were simulated. |
| Process crash | Paused new entries and killed the fixture API process while position 1 was OPEN. The same browser tab showed Reconnecting. Restarting the API against the same schema completed the audit at 22:20:28 WIB. The tab recovered Streaming without reload, and the exit worker closed position 1 at 22:20:46 WIB with TAKE_PROFIT. The event journal places the recovery audit between the buy settlement and full exit intent. |
| Ledger | PostgreSQL and the UI both showed one BUY and one SELL. Gross exit was 1.050 USDC, both modeled fees totaled 0.002, net realized P&L was +0.048, and token residual was zero. Ending active cash was 8.0356 USDC, protected reserve 20.0096, fee buffer 2.0028 and equity 30.048. These figures exercise settlement on controlled quotes. |
| UI isolation | Playwright switched Paper → Live Market → Paper on the market and fixture stacks. In both workspaces it replayed the same selected screen. Shadow had a distinct session, empty holdings, no Paper ledger and a 403 response to a trade command. Returning to Paper restored its original session and balance. The 390 px layout fit the viewport. |
| Backend | `go vet ./...` and `go test -race -count=1 ./...` passed with PostgreSQL 17. Covered concurrent workers, idempotent commands, replay of a traded signature, stale data, missing routes, pending receipts on restart, a net-neutral ledger alteration, and full exits on a stop, time limit, operator request, exit-only mode or security block. |
| Frontend | `pnpm lint`, `pnpm build` and the production Compose API/web build passed. The stream retries after an HTTP error and reads current session snapshots while reconnecting. |

[AR-S1 Paper policy](docs/05-quant-engine.md#implemented-paper-score) · [Recovery contract](docs/19-reliability-recovery.md#paper-startup-and-recovery) · [Local verification instructions](../moonarch-backend/README.md#development-and-verification)

## Phase 4 implementation · 2026-12-06

Run `1026bad3229893ff833b4d95bae84d1fbd07a2858c00c9e4afc4e6a7dc67642e` froze security snapshot **285** and exit observation **928**. Its 285 market snapshots cover 21 mints. Of these, 78 have observed barrier outcomes (70 stop-loss, 3 timeout, 5 take-profit) and 207 are censored. No token passed deterministic AR-Shield in this archive. The outcomes describe observed quotes for hypothetical one-USDC positions. The Phase 3 synthetic ledger fixture is excluded from these results.

| Walk-forward window | Snapshots | Known Alpha outcomes by cutoff | Eligible for entry | AR-S1 closed | AR-S2 closed |
|---|---:|---:|---:|---:|---:|
| Fold 1 | 10 | 7 | 0 | 0 | 0 |
| Fold 2 | 18 | 17 | 0 | 0 | 0 |
| Final holdout | 10 | 10 | 0 | 0 | 0 |

The final holdout covered 22:34:28–22:37:41 WIB. Both strategies ended with 30 USDC NAV and zero realized P&L. Win rate and expectancy are undefined. AR-Alpha fitted 33 outcomes with one positive and used 20 calibration samples. Its holdout Brier score was 0.125 and ECE was 0.150 (10 outcomes). AR-Exit fitted 33 outcomes and its mean prediction had an absolute error of 2.84 percentage points on average (10 outcomes). The risk head had only negative classes in fitting and reported a one-class prior. The run status was `LIMITED_CALIBRATION`. These observations provide no evidence of relative trading profitability.

| Check | Local result |
|---|---|
| Frozen replay | `docker compose run --rm --no-deps research verify --screens 285 --quotes 928` recomputed an identical report and fitted artifact. Dataset SHA-256 was `107cae2b21bcfdd3366fe91c7041e418a66be5373afa972e57d0151fec92e147`. |
| Backend and models | Go vet and race tests used an isolated PostgreSQL 17 database. Four local Python tests covered disjoint calibration, changing holdout outcomes without changing the model, qualified and blocked decisions, unavailable exit routes, censoring, capital and deduplication. Positive synthetic trades were confined to regression tests. |
| Production UI | Playwright switched Paper → Live Market → Paper, retained the selected run and fold across mode changes, opened all three windows, matched table counts to each mode’s API, inspected the manifest and verified local inference. At 1440, 1024 and 390 px, page width stayed within the viewport. Frontend lint and production build passed. [Paper desktop](ui/previews/phase4-paper.png) · [Live Market mobile](ui/previews/phase4-shadow.png) |
| Design reference | The interactive prototype and all 24 synthetic previews use the compact Hyperzen spacing. [Desktop lab](ui/previews/08-lab.png) · [Mobile lab](ui/previews/24-mobile-lab.png) |

To inspect this run in the [local terminal](http://localhost:3100/auto-trade?view=research&mode=PAPER&run=1026bad3229893ff833b4d95bae84d1fbd07a2858c00c9e4afc4e6a7dc67642e), select a fold or switch workspace in the header. Later experiments keep their own watermarks and results.

## Phase 5 implementation · 2026-12-06

| Check | Observed result |
|---|---|
| Phantom identity | Chromium exercised the injected provider interface using an isolated Ed25519 browser key. The real BFF, Go verifier and PostgreSQL session handled login, a Paper → Live Market switch and logout. A browser without Phantom showed the install/open guidance. Unit checks rejected an expired challenge, altered signature, origin change and nonce reuse. An interactive approval in the real Phantom extension remains unverified. |
| Mainnet Shadow | The public Jupiter Order endpoint returned insufficient funds for the unfunded watch address in a direct probe. The browser also exercised the separate Build path. It produced an unsigned v0 message with minimum output 15,841,612 lamports for a one-USDC preview and SHA-256 `cd214a80c54d16bebaee8da263ae8a0bea4456b8a90885d6e6b8661ef139f223`. Paper rejected the preview action with HTTP 403. At 390 px, the page fit the viewport. [Wallet capture](ui/previews/phase5-wallet.png) |
| Local execution | An isolated HTTP fixture served the v2 Order/Execute and Solana RPC contracts. Separate buy and sell cases used actual Ed25519 signatures and Solana v0 serialization with a lookup table. Each spent 1,000,000 raw input units, received 9,999 raw output units and incurred 5,000 lamports in its synthetic finalized receipt. The provider deliberately lost its execute response. Two recovery calls using the original intent and no key produced one submission and one receipt. |
| Signer policy and settlement | Negative cases covered changing the destination or amount, extra instructions or signers, a public execution endpoint, the operator floor, cumulative caps, a receipt below the signed floor and a failed transaction. The mismatched receipt fenced the payer. A failed swap posted its 5,000-lamport fee and zero token deltas. |
| Tooling | Go vet, the PostgreSQL-backed Go race suite, frontend lint, production build and Compose startup were exercised locally. The local commands and approval fields are in the [backend runbook](../moonarch-backend/README.md#phase-5-execution). |

These are local HTTP fixtures and unsigned mainnet preview results. Independent review of the signer and its approved route, testing against a provisioned validator and managed key custody remain release gates before live use.

## Phase 6 qualification · 2026-12-07

**Canary decision: NO-GO.** The existing Docker Desktop stack passed Paper/Shadow isolation, unsigned preview, stream reconnection, private database outage and restart drills. The patched signer and API had zero reachable findings in the pinned Go scan. At 60 offered reads/s, local Paper/Shadow p95 was 15.10/10.29 ms with one scheduled request shed. The real holdout recorded zero eligible trades. The separate target VPS still requires authenticated testing, and the 168-hour soak and independent signer review are open. See the [decision and release gates](docs/adr/0007-qualification.md) and [measured evidence](qualification/phase6-local.json).

## Solana discovery cohorts and raw Jupiter evidence · 2026-12-07

Local mainnet observations from 00:10:27 to 00:14:49 WIB cover one screen for each of 42 distinct discovery pools. The comparison freezes security IDs 658–699 and the research export at `screenThrough=699`, `quoteThrough=5070`. The mature group required at least seven days of age and USD 1 million in liquidity on both source feeds at admission. The latest-profile group includes previously discovered profile pools rescreened in the same period.

| Discovery cohort | Unique pools | Linked raw buy/reverse pairs | Median peak impact | Within 50 bps | PRICE_IMPACT blocks | Full AR-Shield PASS |
|---|---:|---:|---:|---:|---:|---:|
| Mature, liquid | 4 | 4 | 15.82 bps | 4 | 0 | 0 |
| Latest profiles | 38 | 38 | 206.75 bps | 1 | 37 | 0 |

There were zero overlapping or unassigned pools. All 42 had two raw quote bodies. All 84 raw request IDs matched their corresponding archived screening legs. Recomputing peak absolute impact from Jupiter JSON agreed with the stored AR-Shield metric for every pool within 0.0000001 bps. The probe used 1 USDC and reversed the minimum quoted token fill. SOL, WETH, cbBTC and ZEC measured 0.96, 23.10, 17.50 and 14.13 bps respectively. Their DEX Screener admission ages ranged from 413 to 1,469 days and liquidity ranged from USD 2.73 million to USD 14.39 million. BUMAI was the one latest-profile pool within 50 bps at 39.63 bps. These are routed mint quotes for a small, volume-ranked sample. [Comparison query](../moonarch-backend/sql/compare_discovery.sql)

All 42 screens replayed as verified. The Solana RPC returned `ACCESS_DENIED` on all 42. All four mature pools also fell below the 60% organic-buy floor, ranging from 0.41% to 18.10%. Each mature screen had 12 stored exit quotes with an empty issue at the final quote watermark. The frozen export contained zero eligible entries across all 699 screens. The Phase 4 chat independently checked the initial six screens at 663/4890, linked all 12 raw orders and reproduced the historic 570/3828 dataset hash.

PostgreSQL-backed Go tests including the race detector and `go vet ./...` passed. Tests cover dual-source admission, independent feed failure, immutable pool identity and cohort timestamps, and original response preservation on success and failed legs. The qualification sampler recorded the local API process restart during rollout. Across the 17 samples spanning rollout, the Paper and Shadow session identities persisted. The sampler recorded one API start-time change, zero failed samples and zero sampling gaps.

## RPC recovery and repeat screening · 2026-12-07

The deployed Go client received HTTP 403 on genesis, account reads and finalized signature history from the original Solana mainnet endpoint. In the same API network, PublicNode returned the mainnet genesis and served both finalized read methods. Moonarch switched its default read RPC, preserved the durable history cursor and recorded the successful base-account source on new screens. The configured primary RPC still takes precedence. The WebSocket accepted a finalized logs subscription. A 50-second probe observed no matching notification. HTTP history advanced to 272,232 archived Solana events and was still backfilling at 00:28:51 WIB. The regression suite checked failover after a primary denial and rejection of an incorrect genesis. PostgreSQL-backed Go race tests and vet passed. [Integration contract](docs/03-integrations.md#phase-1-market-ingestion)

The comparison uses the **same 42 unique discovery IDs** as baseline 658–699. It selects the first `ar-shield/1` screen per baseline discovery after 718, then joins cohort membership as of that screen. These observations occupy IDs 719–761 excluding 737, from 00:17:39 to 00:24:54 WIB. Mint and pool account objects were present at finalized slots 478262865–478264898 for all 42. All 42 replayed to their recorded verdicts.

| Cohort | Pools | Finalized reads | Median peak impact | Within 50 bps | AR-Shield PASS | Complete exit paths | PASS with complete exits |
|---|---:|---:|---:|---:|---:|---:|---:|
| `mature_liquid` | 4 | 4 | 16.35 bps | 4 | 0 | 4 | 0 |
| `latest_profiles` | 38 | 38 | 215.37 bps | 0 | 0 | 36 | 0 |

The four mature pools were blocked by unsupported DEX programs and organic buys under the 60% floor (0.53–4.59%). All 38 latest-profile pools exceeded 50 bps. Nineteen also lacked a supported DEX decoder and the other nineteen used unsupported pool variants. On this endpoint the mint-filtered holder scan returned `ACCESS_DENIED` and the largest-account lookup returned `RATE_LIMITED` on all 42 screens. No indexed RPC was configured. The coverage gate remained active.

The frozen `ar-replay/1` export used `screenThrough=782`, `quoteThrough=6078`, dataset SHA-256 `a4d430746c828c66256c44cd55d6d71b3a698e6fc997030e3b04c72fabb46d4b`. The export has 0 verified PASS and 0 eligible entries across 782 archived screens. For the table, a complete path requires **all 12** observer ticks, one every 15 seconds through 180 seconds, after allowing the last tick window to close. Each tick must have valid minimum USDC proceeds at the exact conservative token quantity, inside its time window, with no provider issue. SIMBA (screen 721) was missing ticks 1, 2 and 4. QC (screen 722) was missing tick 1. A second export at the same watermarks reproduced the dataset hash. A complete path for a blocked token remains a counterfactual observation. The comparison has no eligible AR-S1 or AR-S2 trade.

## Paper strategy selector · 2026-12-07

Playwright switched the local Autonomous Trade page from AR-S1 to AR-S2, reloaded the page, opened Live Market and returned to Paper at a 390 px viewport. The engine header, selector and persisted policy agreed throughout. Live Market exposed screening only. The browser restored AR-S1. PostgreSQL recorded the two versioned commands, the final engine state was RUNNING and no position was open. The market archive had zero PASS screens through screen 816.

The PostgreSQL integration suite exercised a strategy switch while a quote was outstanding, command retries and conflicts, session isolation, reloading persisted state, waiting for a matching prediction and accepting a simulated AR-S2 BUY below the AR-S1 score threshold. It verified that the position retained its model run and entry strategy through a reconciled full exit after switching back to AR-S1. This lifecycle used an isolated fixture. The Go race suite, go vet, frontend lint on the changed components, TypeScript and the Compose production build passed. [Paper strategy controls](docs/15-auto-trade.md)


## Free holder index and fixed-cohort screening · 2026-12-07

The local API integrates the Helius Free holder index for SPL and Token-2022. The indexed reader checks mainnet genesis, filters by mint and requires a complete finalized inventory at one slot within the 4,096-account bound. The address-refresh fallback reads the mint and up to 99 historical token-account addresses in one bank. Both token programs passed regression tests for delegation, duplicate addresses, slot changes and incomplete supply. The PostgreSQL-backed Go race suite and vet passed. [Configuration and evidence fields](docs/03-integrations.md#phase-1-market-ingestion) · [Helius indexed RPC](https://www.helius.dev/docs/api-reference/rpc/http/getprogramaccountsv2)

**Public RPC run.** The first `ar-shield/1` screen per original discovery ID after 840 selected 42 pools from the 658–699 baseline. The selected IDs span 841–887, from 00:38:37 to 00:48:15 WIB. The Helius project credential was pending during this window. Each of the 42 PublicNode program scans returned `ACCESS_DENIED`. The worker found historical inventory for 36 pool observations. PublicNode denied those multi-account refreshes. Six had no indexed inventory for that mint. The LeoRPC Free probe returned an internal error for a batch and rejected a mint-filtered Token-2022 scan. RpcNode's public endpoint required a personal endpoint for account batches. These observations came from the local API network.

| Original cohort | Pools | Holder balances reconciled | Median peak impact | Within 50 bps | AR-Shield PASS | Complete exit paths | PASS with complete exit |
|---|---:|---:|---:|---:|---:|---:|---:|
| `mature_liquid` | 4 | 0 | 22.71 bps | 4 | 0 | 4 | 0 |
| `latest_profiles` | 38 | 0 | 219.04 bps | 0 | 0 | 38 | 0 |

All 42 decisions reproduced from archived evidence. The four mature pools failed the supported DEX and organic buy gates. All 38 latest-profile pools exceeded 50 bps. The frozen export used `screenThrough=887` and `quoteThrough=7545`, after the last 195-second collection window closed. Each complete path contains 12 valid, in-window quotes at the conservative token quantity through 180 seconds. Two exports reproduced SHA-256 `07a81230cce36c01addb92aec1b6e45da0664d10bb358dc281512ccb6ea6d16f`. Across this export there were 0 verified PASS and 0 eligible entries. The AR-S1 versus AR-S2 walk-forward has no eligible trade in this cohort.

## AR-Shield v2 Whirlpool and holder verification · 2026-12-07

A read-only PublicNode probe received HTTP 403 for a 21-account batch. The RPC response specified a ten-account maximum. A second probe read the WETH mint and nine candidate token accounts in one finalized bank. The resulting account balances covered 76.24% of the public mint supply. The fallback now observes this per-request limit, can use archived or RugCheck address hints and only uses balances and authorities read from finalized Solana accounts. The configured Helius index also supplies full inventories when available. [Holder integration](docs/03-integrations.md#phase-1-market-ingestion)

Screens 981–984 verified the Orca program, derived pool address, both mints and both vaults for SOL, WETH, cbBTC and ZEC. The three non-native screens used partial holder samples, reread from Helius at a finalized slot using RugCheck address hints. The ten largest observed control clusters accounted for at least 76.61%, 55.10% and 35.32% of adjusted supply respectively. Wrapped SOL has no token-mint supply denominator. The pool account alone leaves position withdrawal locks and creator activity unresolved. All four quotes measured within the 50 bps limit. All four pools remained blocked. [Screening rules](docs/04-security-intelligence.md#ar-shield-v2-pool-and-holder-evidence)

The exact NDJSON emitted by `research-export -screens 887 -quotes 7545` had SHA-256 `db26f2140134f0a9cb248b95bafa8d901fbffe293bbe6186f2fc2c95c2bc1cb6` both before and after upgrading the exporter. The public token detail endpoint replayed WETH screen 982 with v2 and SOL screen 658 with v1 as VERIFIED. PostgreSQL-backed Go race tests and the four research replay tests passed, including separate Go coverage for mint orientation, PDA/owner/vault mismatches, provider batch size, untrusted balance hints and supply disagreement.

## Helius mainnet holder verification · 2026-12-07

The local API screened the 42 original pool discovery IDs (38 distinct mints). The cohort uses the first `ar-shield/1` decision per baseline discovery after screen 911. All 42 attempted the Helius index. Decisions span screens 912–962 from 00:53:46 to 00:59:21 WIB. PublicNode supplied finalized mint and pool reads. Jupiter supplied the one-USDC probe with the existing 50 bps impact gate. [Holder evidence contract](docs/03-integrations.md#phase-1-market-ingestion)

| Original cohort | Pools | Holder sum matched at screening | Median peak impact (bps) | Within 50 bps | AR-Shield PASS | Complete exit paths | PASS with complete exit |
|---|---:|---:|---:|---:|---:|---:|---:|
| `mature_liquid` | 4 | 0 | 18.94 | 4 | 0 | 0 | 0 |
| `latest_profiles` | 38 | 35 | 177.19 | 0 | 0 | 5 | 0 |

For **3 of 7 SPL** and **32 of 35 Token-2022** pool observations, the independent archive check found a complete Helius inventory, unique token-account addresses within each screen, and an exact integer match between summed balances and the archived positive mint supply. These 35 screens represent 31 distinct mints. The totals cover 25,728 token-account observations including 5,649 with positive balances. Four matched screens had the same holder and mint slot. The other matched screens used a holder slot one to 5 slots later. A Helius read of all 38 mints at finalized slot 478274745 confirmed all program owners. MINT had a lower supply on the later read. Its original holder total matched the original supply.

Three additional Token-2022 mints reconciled on a later read-only audit. QROLL and Blip exceeded the screening limit of 4,096 accounts. Independent one-page inventories returned 7,758 and 8,257 accounts respectively. On Fridge screen 962, 282 account balances summed to 999,927,515,098,391 atoms against an earlier mint read of 999,937,925,284,420. At slot 478274769 the 282-account sum matched both surrounding mint reads exactly. All three screens retain their original partial evidence and verdicts.

For WETH, cbBTC and ZEC the paginated inventories crossed finalized slots. An independent standard RPC scan then streamed and validated the full response for each mint. Relative to equal supply reads bracketing the three scans, the reported account sums differed by +136,612,417 atoms for WETH (921,095 accounts), −2,009 for cbBTC (365,484 accounts), and −128,000 for ZEC (410,793 accounts). The supply reads and account enumerations used different finalized slots. None of the three reconciled in this audit. A separate bank read at slot 478275273 verified the 20 archived account addresses for each mint. Their balances accounted for 80.23%, 60.52% and 44.59% of supply respectively. Wrapped SOL reported zero mint supply and yielded no conventional holder-supply proof. [Follow-up counts, atomic balances and slots](qualification/phase4-helius-holders-962.json)

All 38 latest-profile pools exceeded 50 bps. All four mature pools failed the supported DEX and organic buy gates. All 42 decisions replayed to their archived verdicts. The frozen research export used `screenThrough=962` and `quoteThrough=8211` after all tick windows closed. The observer recorded 320/504 expected exit ticks, with 184 absent and 0 carrying an issue. 5 pools had all twelve valid exact-quantity exit quotes in their 15-second windows through 180 seconds. Two exports reproduced dataset SHA-256 `4f53250119ae52a51ac9915bd4e85ce95b227d7ac1534925e25f944e24022fa2`. The frozen cohort has zero entry-eligible samples for an AR-S1 versus AR-S2 walk-forward comparison.

The matched comparison used the 42 distinct pool IDs from screens 658–699. For each pool it selected the last v1 screen through 968 and the first v2 screen through 1019. The v2 observations span 01:00:14–01:05:50 WIB. The Helius index was already active in the immediate v1 baseline.

| Metric on the same pool set | Before | After |
|---|---:|---:|
| Latest-profile holder balances matched to public mint supply | 35/38 | 34/38 |
| Mature pools with a verified Whirlpool mint and vault pair | 0/4 | 4/4 |
| Mature pools with a proven top-ten concentration breach | 0/4 | 3/4 |
| Pools carrying the generic HOLDERS_UNKNOWN finding | 26/42 | 0/42 |
| Full AR-Shield PASS | 0/42 | 0/42 |

Dormice screen 1007 fell back to a partial PublicNode sample after the index returned an RPC error. Among all 42 v2 screens, 22 still lacked a verified pool vault for the holder exclusion. The exporter at 1019/8405 verified all 51 new v2 screens, including additional discoveries, and found zero eligible walk-forward entries. The impact limit remained 50 bps. Go vet passed.

## Observer exit coverage and Helius rescreen · 2026-12-07

The original 42-pool run at screen 962 and quote 8211 had 320 of 504 scheduled exit quotes. The 38 profile pools missed 162 ticks and the four mature pools missed 22. Among the recorded quotes, median delay from window opening was 14.30 seconds and p95 was 14.94 seconds within a 15-second window. Across all competing screens during the same interval, 823 ticks came due in 515.4 seconds and the observer stored 545. The single worker picked one current tick, waited for Jupiter and then slept 500 ms. It silently dropped late results, and its 194-second cutoff shortened the final window by one second. The old archive has no per-attempt record for the 184 gaps. Its frozen dataset checksum still reproduces.

The local Compose stack now spaces completed security captures by at least 40 seconds. One elected observer reads the indexed queue, requests the earliest closing window first, honors the provider's rate-limit response and reports missing and failed ticks for closed windows. An interrupted observer resumes open windows. Each new observation still uses the original one-USDC buy minimum, twelve 15-second ticks and the 50 bps impact gate. [Observer configuration and replay commands](../moonarch-backend/README.md) · [Coverage audit](../moonarch-backend/sql/audit_exit_coverage.sql)

The repeat selected the first successor after screen 5203 for each original discovery from screens 658–699. Fresh decisions span 5204–5245, from 08:57:15 through 09:25:29 WIB. The last tick window closed at 09:28:44 WIB. The quote watermark was frozen at 36496 at 09:29:06 WIB. All 42 archived `ar-shield/2` reports reproduced exactly. Replaying their fresh evidence with the original `ar-shield/1` gates gave the following results.

| Original cohort | Pools | Valid exit ticks | Full paths | Median peak impact (bps) | Within 50 bps | PASS with 12 ticks |
|---|---:|---:|---:|---:|---:|---:|
| mature_liquid | 4 | 48/48 | 4 | 13.15 | 4 | 0 |
| latest_profiles | 38 | 456/456 | 38 | 235.70 | 0 | 0 |

All 504 quotes produced valid minimum USDC proceeds for the exact entry quantity. No tick was missing, duplicated, errored or received outside its window. Median observation delay was 0.37 seconds, p95 was 2.03 seconds and the maximum was 4.21 seconds. The four mature pools had unsupported DEX, unresolved holders and low organic buy findings under v1. All 38 profiles exceeded the impact limit. Both rule versions returned 42 BLOCK decisions. The full archive also had zero recorded PASS through 5245. The cohort supplies zero eligible entries for an AR-S1 versus AR-S2 walk-forward.

Helius was the holder index for 41 screens. Wrapped SOL reported zero mint supply and the scanner recorded `NATIVE_SUPPLY_UNAVAILABLE`. An independent Helius finalized read of all 38 distinct mints at slot 478417650 matched the token programs of all 42 pool observations and confirmed zero wrapped-SOL supply. Unique, well-formed token-account balances exactly matched positive archived supply on 36 screens (3 SPL and 33 Token-2022). Blip, QROLL, WETH, cbBTC and ZEC had partial holder evidence.

Two executions of the following command produced the same 43-line NDJSON with SHA-256 `5c6b67c4d15c8650bcf19f69d0d3ab3fec0a09d961cc4a5e21cf7128c563e359`. Go vet and the PostgreSQL-backed `go test -race -count=1 ./...` passed, including request deduplication, original-rule replay, rate-limit backoff and resuming the open final tick.

```sh
docker compose exec -T research research-export -cohort-from 658 -cohort-through 699 -after-screen 5203 -screens 5245 -quotes 36496 -evaluate-rule ar-shield/1
```

## Local end-to-end acceptance

**7 December 2026, Docker Desktop and private Agave, Asia/Jakarta. Live canary decision remains NO-GO.** The VPS is reserved for a later deployment and qualification.

| Area | Observed result |
|---|---|
| Paper and Shadow terminal | An isolated synthetic AR-S1 candidate entered from the normal Paper start control. The browser observed OPEN, paused entries, switched to the isolated Live Market workspace, switched back, and inspected the reconciled TAKE_PROFIT. The ledger contained one BUY and one SELL, token residual zero and realized net gain 48,000 USDC atomic units. The journal fit a 390 px viewport. |
| Operator views | Smart Money and Strategies loaded from the sidebar in both Paper and Live Market. At screen 6122 the 256-screen sample contained three distinct wallets. The positive fixture separately verified three completed winning cycles before its seventh swap. Strategies displayed AR-S2 as the selected Paper policy and observation status in Live Market. The registry fit a 390 px viewport. |
| Managed signing and settlement | An independent local wallet transferred 1,000,000 test USDC atomic units. The deposit reader observed the balance at finalized slot 34 and rejected the wrong genesis. An OpenBao Transit sign-only credential authorized Ed25519 signatures for the pinned development key. Agave finalized a BUY of 999,999 token units and a full SELL returning 999,999 test USDC units. Each fee was 5,000 lamports and the final token balance was zero. The local adapter discarded both acknowledgements after the validator accepted each transaction. Recovery used the saved signatures and finalized receipts. A fresh run with the repository harness passed in 64.86 s. |
| Market coverage | The previously frozen 42-pool cohort still exported 43 NDJSON lines with SHA-256 `5c6b67c4d15c8650bcf19f69d0d3ab3fec0a09d961cc4a5e21cf7128c563e359`. Its 504 valid exit observations produced zero eligible entries. The new five-pool Orca cohort at screens 6110–6114 and quote watermark 46890 reproduced all five v3 reports, all 60 exact-quantity executable exit ticks and zero PASS. Each pool had a bounded sample of 48 funded positions and zero verified permanent locks in its sample. Two traces came from PublicNode and one came from Helius. WBTC had an RPC error and cbBTC had no recent successful transaction among the queried signatures. All five were within the 50 bps gate. |
| Model comparison | Run `b4a7f439ea0d5030b9c1e88d4ad4e8508286d10710d7f774e0b78d44478c0c1a` at watermarks 6101/46686 refit and reproduced its stored report and artifact. Of 4,096 screens, 2,612 had alpha labels. The holdout contained 282 snapshots, 281 labeled outcomes, zero eligible entries and zero trades for either strategy. Paper and Live Market displayed the same holdout and its coverage. |
| Local journal and recovery | The 30-second normal workload stored 300,000 events at 10,002/s. Batch commit p95/p99 was 13.19/23.20 ms. A one-second burst offered 30,000 and finished in 1.948 s at 15,400/s including drain. Burst schedule-to-commit p99 was 949.08 ms. The full Paper exit and ledger audit completed in 20.92 ms during that burst. Replay returned all 330,000 events for 10,000 mints. An independent database-pause drill returned HTTP 503 on readiness and writes, recovered both session identities after API termination in 1.535 s and created zero unintended commands or ledger entries. |
| Automated checks | PostgreSQL-backed Go race tests, Go vet, five isolated Python research tests, frontend lint and the production frontend build passed. The pinned Go vulnerability checker reported zero reachable vulnerabilities in the signer and API. These checks support the independent review required before a canary. |

The local sampler had 1,171 observations over 19.50 hours with one failed sample, twelve identity-change observations and no interval over 90 seconds. This run does not qualify as a continuous healthy 168-hour window. The current market data cannot establish strategy expectancy or profit factor. A real Phantom extension proof, independent signer review, provisioned production custody/route policy, VPS qualification and explicit canary approval require separate evidence. [Release decision](docs/adr/0007-qualification.md)

Reproduce the two new frozen market checks with the following commands from the backend checkout.

```sh
docker compose exec -T research research-export -cohort-from 6102 -cohort-through 6106 -after-screen 6109 -screens 6114 -quotes 46890 -evaluate-rule ar-shield/3
docker compose exec -T research python run.py verify --screens 6101 --quotes 46686
```

### Connected Phantom balances on localhost

On 7 December 2026 the operator reported completing the Phantom login in Chrome. The local database had an active verified session for that origin. A direct Helius read for its public address returned native SOL with a USD estimate and a fungible token without a price.

An isolated Chromium session signed a fresh login challenge with an ephemeral test identity and read its empty wallet through the production web, API and Helius. Anonymous and logged-out reads returned 401. In the same UI, controlled balance responses exercised the $0.04 display in Paper and Live Market, an unpriced token, pagination, a one-lamport balance, provider failure and retry. The local API and web images were rebuilt and started. Backend tests and frontend lint passed.

### Paper entry diagnosis and Solana replay recovery · 7 December 2026

At 22:19 WIB the local Paper engine was running AR-S2 with 8 USDC in active virtual cash. All 6,351 archived screens across 215 distinct pools had zero PASS. The latest v3 report for each pool showed 207 above the 50 bps impact limit, six within it and two without a measured impact. All 215 had at least one measured risk. Five of the six within the limit were Orca pools. The sixth was LAURA on PumpSwap with a peak impact of 48.59 bps, incomplete holder coverage, 0.022% organic one-hour buy volume and a nonzero virtual reserve. The official layout and archived account bytes confirmed a nonzero virtual reserve on all 101 pools flagged POOL_VARIANT. [PumpSwap pool layout](https://github.com/pump-fun/pump-public-docs/blob/main/idl/pump_amm.json)

The independent Solana signature feed was retrying a batch whose memo contained a NUL. PostgreSQL rejected the JSONB conversion before the batch and checkpoint could commit. After the storage fix, the same checkpoint advanced from revision 6,461 to 6,468, adding 774 unique observations by 22:24 WIB. The HTTP replay for event 334906 returned the original memo with its NUL and a signature matching the journal key. Paper still had zero PASS and zero positions through screen 6,359. PostgreSQL regression tests covered mixed memos, retry deduplication, checkpoint recovery, replay, source summaries and both strategies' simulated order paths.

### Paper entry readiness · 7 December 2026, 23:21 WIB

The operator retained the PASS requirement. The current AR-S2 artifact at screen watermark 6,436 had zero eligible training entries and no feature support bounds. The Paper terminal accepted a versioned switch to AR-S1. Engine version 12 was RUNNING with a fresh exit heartbeat and ledger audit. All 6,440 archived screens across 237 pools had zero PASS and the Paper ledger had zero positions. AR-S1 requires a fresh verified PASS, a score of at least 85, an eligible signal, executable two-sided quotes and available virtual capital.

PumpSwap discovery rotated through ten ranking pages with two requests per poll to that listing. Membership grew from six to thirteen. All seven additions had a fresh v3 screen, each of which reproduced as BLOCK through the detail endpoint (screens 6,434–6,440). For example, NOAF had 47.15 bps of impact, an unsupported pool variant and missing organic buy evidence. To repeat the selection, filter `discovery_cohorts` on `paper_pumpswap` with first membership between the observation time of screen 6,430 and 16:19:48.373209 UTC, then select each discovery’s first v3 screen after 6,430.

Four screens (6,341, 6,363, 6,385 and 6,407) had previously been scored only by newer artifacts. The updated worker reproduced a BLOCK for each with the artifact available at observation time. Repeating the inference created zero duplicates. A check of 100 recent screens older than three minutes found 100 matching predictions. The Go race tests covered Paper entry, strategy switching, reconciliation, discovery pagination and replay. All six Python research tests passed, including model rollover.

### AR-S2 forward Paper test · 7 December 2026, 23:24 WIB

The operator clarified that the experiment measures AR-S2 on actual market observations with virtual funds. The terminal restored `AR-S2/micro-candidate-1` at 23:23 WIB, engine version 13. The ledger contained no trades during the temporary AR-S1 selection. The Paper allocation was 8 USDC active, 20 in reserve and 2 for fees. Both the exit heartbeat and the ledger audit were current.

After the switch, the worker scored ARCANUM, screen 6,445, with the model trained through screen 6,436. The archived action was BLOCK with reason `AR_SHIELD_BLOCK`. The Paper ledger still had zero postings. The model’s frozen holdout had 339 screens, 335 labeled outcomes, zero eligible entries and zero AR-S2 trades. The holdout exit prediction had a mean absolute error of 0.01507 USDC on 335 labeled one-USDC probes. Trading win rate and expectancy remain unmeasured. AR-S2 is the selected policy for the ongoing Paper experiment.

### AR-S2 market search and Paper entry audit · 7 December 2026

Through screen 6,448 the journal held 6,448 observations of 239 pools. Jupiter's one-hour organic buy fraction met 60% on 24 screens across ten pools. The measured peak buy/sell impact was within 50 bps on 288 screens. Their intersection was empty. The lowest impact on a screen meeting the organic floor was 76.26 bps, and the highest organic fraction among screens within the impact limit was 27.94%. At screen/quote watermarks 6,448/50,969 the normal research exporter replay-verified all 4,096 rows in its rolling window. Exactly 1,270 had all twelve positive, exact-quantity exit proceeds in their 15-second windows. All 4,096 had a BLOCK verdict and zero passed the entry profile. The model at screen 6,458 had calibrated risk and alpha heads and zero eligible training entries.

Pool selection had a coverage problem. For 317 returning observations after screen 6,100 through screen 6,470 the median time between visits was 150.0 minutes and p95 was 166.6 minutes. Jupiter flow has a five-minute freshness window. The new organic-flow listing records a fresh Jupiter observation and its matching DEX pair. The screening queue reserves alternate opportunities for qualifying fresh observations while continuing its ordinary pool rotation.

The first four organic-flow discoveries produced fone (6,465), OTC (6,466), WINGS (6,467) and BURNIE (6,472). With the quote watermark frozen at 51,237, all four replayed as verified BLOCK with twelve executable, timely exit quotes each. Initial peak impacts were 116.45, 198.21, 50.84 and 252.92 bps respectively. WINGS had 96.36% measured organic buy volume. OTC lacked the provider's organic sell amount during screening. Listing and screening have independently archived observation times.

The original WINGS holder read stopped at the paginated account limit. At screen 6,481 a single finalized Helius response contained 4,974 Token-2022 accounts at slot 478,659,822. Their atomic balances summed to 9,990,384,812,888,932, matching the archived mint supply exactly. The evaluator resolved 3,175 control clusters. Its top ten held 75.06% of adjusted supply, its organic buy fraction was 98.83% and its measured peak impact was 51.15 bps. The lock inventory, activity attribution and creator checks also remained unverified. AR-Shield used the original v3 thresholds. The virtual wallet had zero Paper postings at this point.

Run the following from the backend checkout to reproduce the gate intersection and the initial four screens.

```sh
docker compose exec -T db psql -X -v ON_ERROR_STOP=1 -v through_screen=6448 -U moonarch < sql/audit_entry_overlap.sql
docker compose exec -T research research-export -latest -screens 6472 -quotes 51237
```

The PostgreSQL-backed Go race suite and Go vet passed. Regression coverage includes discovery deduplication, immutable admission evidence, priority and ordinary screening turns, empty Helius cursor pages, replacement by a single finalized inventory, and Paper settlement.

### Early momentum observations · 8 December 2026

At screen watermark 6,494 the retrospective audit selects the first fresh $100,000–<$200,000 market-cap observation for each Solana pool. Its second arm starts from the first in-band observation with positive five-minute price change and more buys than sells in the same five-minute window. Each later mark must come from the same mint and pool, have a new DEX observation timestamp after the anchor decision, and be available by the horizon. The audit keeps pools with missing follow-up. These are pool market-cap marks. Trade P&L requires executable quotes for the actual quantity.

| First observation selected | Horizon | Pools | Horizon still open | Elapsed with a later mark | Elapsed without a later mark | Observed ≥3× initial cap | Observed ≥$300k |
|---|---:|---:|---:|---:|---:|---:|---:|
| In band | 3 min | 19 | 0 | 0 | 19 | 0 | 0 |
| In band | 90 min | 19 | 3 | 12 | 4 | 2 | 3 |
| In band with momentum | 3 min | 15 | 0 | 0 | 15 | 0 | 0 |
| In band with momentum | 90 min | 15 | 2 | 10 | 3 | 2 | 3 |

Blip's first in-band screen (170) reported a $151,814 market cap, $32,499.80 pool liquidity and 203.58 bps two-sided peak impact. PQC's screen 927 reported $195,580, $29,136.26 and 784.36 bps. Their first observed threefold cap increases followed about 65 and 62 minutes later. Each had negative five-minute price change at the in-band anchor. Both entered the momentum arm at later observations. Neither passed AR-Shield. At quote watermark 51,402 the replay exporter returned zero exit ticks for Blip's entry screen and eight for PQC's. The archive cannot establish a realized gain or a success rate for a 90-minute holding strategy.

From the backend checkout, run `docker compose exec -T db psql -X -v ON_ERROR_STOP=1 -v through_screen=6494 -U moonarch < sql/audit_small_cap_paths.sql`. Add `-v show_pools=true` to the psql options for individual anchor screens, peak observed marks and first crossing timestamps.

### Size and exit coverage for Paper growth · 8 December 2026

The separate `paper-growth/1` readiness check applies the proposed opening-book sizing to the frozen replay archive. At 6,494/51,402 the $30 book had $8 free cash and no open exposure. A 10% aggregate budget and one free slot gave a $3 entry. All 4,096 exported screens replayed as verified. The exporter validated 4,081 one-USDC buy probes. Zero matched the required $3, and zero had an AR-Shield PASS. The archive's twelve 15-second exit ticks span three minutes. A complete 90-minute observation at this cadence takes 360 timely quotes for the actual entry quantity. Per-position target hit rate and net expectancy are unmeasured.

The sizing tests cover the transition to six slots at $100 settled equity, non-divisible remaining budgets, pending cash, the exposure ceiling and exhausted slots. A separate test exercises a book with exactly $1 of remaining exposure and one open slot, and checks that a matching probe with an incomplete exit path only contributes to size coverage. Three tests passed. Historical micro run `1855c707a3e946b0e204310a2a354bfd62811d2b7c47c49f5abe14dcf1775136` reproduced at 6,483/51,266 with its original code hash. Run the following from the backend checkout.

```sh
docker compose exec -T research python - --screens 6494 --quotes 51402 < services/research/growth_readiness.py
docker compose exec -T research python run.py verify --screens 6483 --quotes 51266
```

### PumpSwap fee-offset audit · 8 December 2026

Through screen 6,506, the latest v3 reports covered 129 PumpSwap pools with decoded 301-byte accounts. The signed virtual reserve was positive on 122, negative on four and zero on three. Adding both pending fee counters exposed positive boost in 123 pools, including one pool with a negative signed reserve. Three negative reserves exactly offset pending fees. One had an unsupported operating flag. The other two had plain operating flags, zero reserved bytes and funded quote vaults. Of 127 pools with both raw impact figures and the reported peak, all reproduced the absolute peak in basis points. There was one stale DEX observation and no stale base-chain observation in the 129.

| Screen | Protocol + creator fees, lamports | Signed virtual reserve, lamports | Other observed blockers |
|---|---:|---:|---|
| 6,504 Buttcoin | 7,016,223 + 56,129,751 | −63,145,974 | Redeemable LP, activity, holder coverage, price impact |
| 6,505 HODL | 6,295,388 + 149,685,036 | −155,980,424 | Activity, holder coverage, organic flow, top-ten concentration, price impact |

At screen/quote watermarks 6,506/51,664, all 16 recent historical reports reproduced. Evaluating the same evidence with v4 identified the two fee offsets. Both screens retained BLOCK and reported unverified effective depth because their v3 records predated the embedded SOL/USDC reference. A separate point-in-time check of the Phase 1 archive valued the adjusted quote sides at 199,013.38 and 82,692.05 USDC respectively. The linked sell references were journal events 891,178 and 896,816, observed 27.40 and 12.20 seconds before their respective decisions. These additional observations do not modify either historical record. [PumpSwap fee accounting](https://github.com/pump-fun/pump-public-docs/blob/8cda1fa30ea658b20909d8aedf002047119388d2/docs/VIRTUAL_QUOTE_RESERVES_FEE_ADJUSTMENT.md)

```sh
docker compose exec -T research research-export -latest -screens 6506 -quotes 51664 -evaluate-rule ar-shield/4
```

### Revised AR-S2 Paper entry size · 8 December 2026

The local terminal displayed **5.00 USDC** for the next entry on the 30 USDC virtual account. The worker was RUNNING with 8 USDC active, 20 protected and 2 reserved for fees. The new 5–7.50 USDC sizing supersedes the earlier 3 USDC experiment. PostgreSQL regression tests exercised a 5 USDC simulated buy through settlement and six distinct 5 USDC positions at 100 USDC settled. The sizing diagnostic passed its opening-book, archive-coverage and exit-window tests.

Through screen 6,532, AR-Shield v4 screened 12 distinct discoveries and recorded 0 PASS. The market-backed Paper ledger had 0 buys. WINGS (screen 6,531) had complete holder coverage. Its top ten clusters held 75.06% against a 25% limit and its maximum quoted price impact reached 61.22 bps against a 50 bps limit. These thresholds apply before the Paper worker requests the position-sized Jupiter quote.

### Local monorepo release check · 8 December 2026

The database-backed Go race suite, nine Python research tests, frontend lint, production build and GitHub Actions workflow lint passed locally. The production Compose smoke used an isolated PostgreSQL database, synthetic credentials and local ARM64 images. The API was made ready before starting the web service that shares its control volume. All five services started. The web terminal and its scanner proxy both returned HTTP 200, and PostgreSQL could list the freshly generated backup. The GitHub-hosted amd64 release and the VPS remain untested until publication and deployment.

At 00:42 WIB the Codex browser showed a streaming Paper scanner with 569 discovered pools, including 60 small-cap and 125 mid-cap at discovery. The latest results covered 274 blocked pools, with 295 awaiting their first completed screen and no open Paper position. Discovery, completed screening and portfolio updates are counted separately.

### Small-cap and mid-cap Paper screening · 8 December 2026

At screen 6,540, the latest captured pair per discovery included 21 pools with a reported cap of $100k to below $1M. Five met the former $100k reported liquidity floor. Nineteen met the new cap-dependent floor. Among the 22 pools with $1M–$50M cap, 20 met either floor. These figures cover the liquidity check alone.

At screen/quote watermarks 6,540/51,955, the research exporter reproduced all 16 recent archived verdicts. Re-evaluating those observations under v5 verified a bounded pricing boost on three pools. One exceeded funded reserves. Four retained an unsupported variant. All 16 still had a full BLOCK. Repeat with `docker compose exec -T research research-export -latest -screens 6540 -quotes 51955 -evaluate-rule ar-shield/5`.

The rebuilt terminal displayed discovered pools, both cap bands and the first-screen queue in the Codex browser. At 00:43 WIB, screen 6,559, the terminal API reported 749 unique discovered pools, 60 small-cap and 179 mid-cap at discovery, 474 awaiting their first full screen and 275 screened with BLOCK. The live feed screened BP at $2.42M cap and Suzy at $421k. BP had redeemable LP supply. Suzy failed the pool-variant, organic-buy, price-impact and round-trip checks. The virtual ledger recorded zero buys.

At 00:45:19 WIB the scanner reported 1,401 distinct discoveries, 126 small-cap and 358 mid-cap at discovery. Of those 1,401, 282 had a completed security screen and 1,119 awaited their first. Raydium catalogue membership reached 1,012 pools and Orca membership reached 119. These source counts can overlap earlier listings. Eighteen v5 screens had completed with zero PASS and the Paper buy ledger remained empty. The Orca catalogue client identified itself as Moonarch and successfully checkpointed the next page. Market and Shield regressions, the PostgreSQL workspace suite, Go vet and the production frontend build passed.

### Scanner delivery in Paper and Live Market · 8 December 2026

With the old scanner polling every four seconds, the median interval between the last 25 v4 screen timestamps was 43.2 seconds. The new terminal receives discoveries and completed screens on its portfolio stream. In the final two-client capture, discovery 1,095,200 arrived 295 ms after its archive timestamp in Paper and 297 ms in Live Market. Screen 6,558 arrived 339 ms and 347 ms after its decision timestamp. An earlier capture of screen 6,555 took 1,522 ms and 1,561 ms. These observations measure local delivery after recording, not exchange-to-browser latency.

At 00:45:04 WIB the terminal reported 1,288 distinct locally discovered pools, including 105 small-cap and 328 mid-cap at discovery. Of those 1,288 pools, 1,007 awaited their first screen and 281 had a latest BLOCK. The Paper ledger contained no BUY. The final build and Go suite passed. The scanner showed Streaming on both workspaces in the Codex browser.

### AR-S2 Paper entry diagnosis · 8 December 2026

At screen 6,713 the archive contained 6,713 screens across 385 distinct pools, zero PASS, zero Paper BUY and zero open positions. Discovery contained 8,809 pools. The active strategy was AR-S2, and the latest artifact contained zero eligible training observations. The Codex browser showed the running engine, the training count and an empty Active Trades tab. The isolated PostgreSQL strategy regression exercised a five-USDC Paper entry through exit and ledger audit with fixture quotes. All Go packages passed and the frontend production build completed.

Replaying the frozen market screens through 6,564 with quote watermark 52,532 reproduced the archived reports. Under v6, pool three (#6,563) measured 95.70% organic buys and still failed holder coverage and price impact. ABR (#6,564) measured $160,789.39 of funded pool depth and still lacked directional volume evidence. Fresh screens #6,707 and #6,708 measured 94.3 bps for three and 66.4 bps for ABR. Both exceeded the 50 bps limit. This run produced zero PASS candidates with 12 exit ticks for AR-S1 versus AR-S2. Live canary remains NO-GO.

A second targeted batch prioritized nine previously unscreened PumpSwap and Orca pools with rising five-minute price, more buys than sells, age above one hour, and market cap and liquidity inside the research bands at discovery. The normal worker evaluated all nine at screens 6,722–6,730. Seven exceeded 50 bps. The two inside the limit were JLP (30.3 bps, active mint and freeze authorities) and DOOD (48.1 bps, unverified Whirlpool lock and concentrated ownership). All nine were BLOCK.

### AR-S2 risk calibration and Paper entry impact · 8 December 2026

At screen/quote watermarks 9,966/62,683 the original holdout calibration window contained 1,593 screens. It had 225 mature negatives. Another 1,327 screens had incomplete tick coverage, 38 lacked the entry quantity, and three labels were excluded at the time boundary. Four positive labels occurred in the preceding training period. Each came from a different mint and an observed exact-quantity exit quote implying a net loss of at least 50%.

On the same holdout, the preceding replay page provided 718 mature labels for risk fitting, including 20 positives. The subsequent calibration period provided 933 labels, including the four positives. The risk head scored 169 holdout labels with a Brier score of 0.005992. One model-directed Paper trial met the 50 bps entry gate. CLAUDIA at screen 8,927 had a peak quoted impact of 22.49 bps and a realized one-USDC replay result of −0.006899 USDC. One observed trade provides limited evidence about future performance.

The PostgreSQL-backed Go race suite, Go vet and all eleven research tests passed. The Paper worker regressions cover a stored model BUY with screening impact above 50 bps and a screen exactly at the limit followed by a position-sized reverse quote above it. Both produced WAIT. [Time splits and embargo](docs/09-testing.md#phase-4-walk-forward)

The local forward run at 10,090/63,139 fitted risk on 836 observations and calibrated it on 840, including three positives. Screen 10,103 (Blip) reached the running Paper worker and received WAIT at 89.07 bps. At 09:48 WIB, CLAUDIA (10,111) met the impact limit at 45.12 bps. Its predicted trial median of −0.010089 USDC fell below the −0.006442 USDC cutoff, and Paper recorded WAIT. The stored run reproduced with `docker compose run --rm --no-deps research verify --screens 10090 --quotes 63139` from the backend checkout.

### AR-S2 Paper per-position return target · 8 December 2026

The market export at screen 11,172 and quote 67,156 contained 4,096 screens. Of those, 95 had a verified Paper entry-gate observation, impact within 50 bps and twelve valid 15-second sell quotes for the quantity bought with one USDC. Across those paths, zero reached 51% net. The largest observed net return before the micro stop was 12.26% for mihao at screen 7,639. It was an executable observation during the three-minute probe. The Paper ledger did not realize that gain.

Sixteen complete paths across mihao, CLAUDIA and SATINU showed a range larger than the one-USDC round-trip cost and both fees while staying above the stop. The last fifth of the export by elapsed time contained 13 complete eligible entry paths. None followed a qualifying range on the same pool within the proposed 5–30 minute rescreen window. The effect on entry frequency and realized returns still needs forward observations.

At 13:07 WIB, targeted fresh screens returned SATINU at 160.93 bps (#11,226), CLAUDIA at 38.69 bps (#11,227) and mihao at 61.07 bps (#11,228). All three had a strict BLOCK. CLAUDIA qualified for Paper sampling and the model recorded WAIT with RISK_OR_EDGE. At 13:07:57 the running Paper account had zero positions opened under the new profile, realized P&L of +0.033476 USDC across its history and zero dedicated position-sized research entries.

The isolated PostgreSQL race suite exercised actual entry, threshold rounding, full exit and ledger reconciliation using simulated quotes. A 5 USDC entry with sell proceeds of 7.552509 USDC stayed open and the next quote at 7.552510 USDC realized 2.550510 USDC. Queue regression cases covered a missing matching-quantity tick, a prior stop crossing and impact above 50 bps. Go vet, frontend lint and the production build passed. The local browser showed the running AR-S2 Paper strategy, its 51% net exit target and zero closed under this profile. [Exit policy](docs/06-trading-engine.md#ar-s2-forward-paper-portfolio)

### Adaptive exits in Paper and Live Market · 8 December 2026

At the frozen screen watermark 11,326, the small-cap audit found 127 distinct pools with positive five-minute momentum and more buys than sells at their first matching observation between 100,000 and 200,000 USD. Of these, 35 had at least one later market-cap observation within a completed 90-minute window, 83 had no later mark and nine windows were still open. Three of the 35 reached 2×, one reached 5× and zero reached 10×. The observed peaks were Blip at 3.37×, PQC at 4.22× and MIM at 5.93×. Their initial quoted impacts were 218.73, 115.03 and 126.44 bps respectively. All three initial screens were BLOCK. MIM had one later cap observation. The archive had zero valid position-sized growth research entries at the watermark. Realized returns and the frequency of executable 2×–10× opportunities remain unmeasured.

Reproduce with `docker compose -f moonarch-backend/compose.yaml exec -T db psql -X -U moonarch -d moonarch -v through_screen=11326 < moonarch-backend/sql/audit_small_cap_paths.sql` from the workspace root. The isolated PostgreSQL tests exercise model-directed entries in both simulation accounts, a full-quantity 2× mark, durable peak recovery, a reversal, the cap and net-value 10× triggers and ledger reconciliation. Tests use fixture quotes. The market audit uses observed DEX caps. [Exit rules](docs/06-trading-engine.md#ar-s2-forward-paper-portfolio)

At 13:32 WIB the local UI and database both reported AR-S2 RUNNING in Paper and Live Market after the authorized Live Market strategy switch. Both accounts showed the adaptive exit terms and signing locked. Each had zero open positions and zero positions opened under the new profile. The PostgreSQL-backed race suite, Go vet, frontend lint and production build passed.
