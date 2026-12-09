# Deployment and production operations
## Proposed deployment
Single operator, Docker Compose for terminal, API, ingestion/trading workers, PostgreSQL, optional Redis/NATS, Python inference; separate secure signer boundary (managed recommended). Reverse proxy TLS, private network, no public database or signer. Benchmark the existing server, region (Singapore candidate), quote/stream latency, memory/storage and provider quotas. Separate development/staging/live accounts and DB. Pin image digests, dependencies and model artifacts, scan SBOM and secrets, non-root containers, encrypted backups with restore drills.

## Runbook (implementation tasks, commands illustrative)
1. Provision VPS, firewall, DNS/TLS, non-root deploy identity, secret manager. Configure env from template without storing secrets in git.
2. Build/test images, apply migrations with backup, start paper services via `docker compose up -d` once implementation exists. Health/readiness require DB, streams and mode config; no signer in paper.
3. Validate data ingestion, dashboard, replay and paper; collect metrics and run shadow. Run restart/failover/reconciliation drills.
4. Configure dedicated signer policy, verify independent transaction decoding, exercise local/devnet transaction flows and verify fees and balance reconciliation.
5. Sign go-live checklist, manually arm limited canary, monitor every order; confirm fees and actual balances on the first reconciled round trip, then review before scaling. Roll back model/config to approved version, pause entries during migrations and reconcile before restart.

## Monitoring and SLO candidates
Quote age, stream lag, last slot, request rate/429, decision p95 latency, signing refusals, confirmation p95, unknown tx age, open/stranded positions, exposure, daily P&L, fee reserve, ledger drift, model drift. Measure latency against the [stage-specific targets](18-performance-architecture.md#starting-slos-p95-conditional-on-healthy-dependencies). Alerts for stale feed, inability to exit, signer/RPC downtime, reserve threshold, drawdown, policy denial and reconciliation. Use Prometheus/Grafana/OpenTelemetry and operator notifications. Maintain on-call runbook and incident log. No false assurance of 24/7 uptime.

## Costs and compliance
Track RPC, data API, signer, VPS, storage, model compute, monitoring, network/tips, swap fees and taxes. Cost estimates from older chat are not verified current pricing; get plan quotes and entitlement before launch. With $30 trading capital, subscriptions can dominate total economics. Verify applicable local rules, venue terms, data licensing, tax/reporting and custody requirements before live/public offering. No legal conclusion supplied.

## Sizing tiers (hypotheses, not measured)
MVP: 4 vCPU / 8 GB / 100 GB NVMe. Recommended initial growth: 8 vCPU / 16 GB / 200 GB NVMe. Scale: 16–32 vCPU / 32–64 GB / 500 GB–1 TB, based on profiling. CPU inference first; training isolated from trading. Network bandwidth is not a latency guarantee.

Use the existing server allocation for this release. Profile and tune on that hardware before considering a sizing change. Isolate training under existing resource limits or suspend it while trading.

## GitHub Actions deployment

The root workflow **Release Moonarch** tests the selected main commit, builds the API, research and web images for Linux amd64, and publishes them to GHCR. The VPS pulls the exact image digests from the release, including PostgreSQL 17 and Caddy 2. Caddy accepts public traffic on TCP ports 80 and 443 and proxies HTTPS requests to the terminal. The API and terminal retain their loopback bindings for diagnostics. Compose persists the database, control token and Caddy certificate state across releases.

### One-time VPS setup

The deploy user's home contains the production configuration in `~/moonarch-foundation`. Use Docker Compose v2.20.3 or newer for the root Compose entry point. The activation script can install Docker and the Compose plugin on Ubuntu with non-interactive sudo.

For an existing installation, the first deployment with the home-directory layout imports the readable settings from `/etc/moonarch/production.env`, the releases and backups from `/opt/moonarch`, and the active release pointer. Existing home settings take precedence. The old paths remain as recovery copies. Run subsequent commands from `~/moonarch-foundation`. The Compose project stays `moonarch-production` and reuses the existing PostgreSQL and control volumes.

For a new installation, create the directory with `install -d -m 0700 ~/moonarch-foundation` and create `~/moonarch-foundation/.env` with mode 0600. Use the [production env example](../../deploy/.env.example) for the complete settings. Set the PostgreSQL password on first initialization and keep the same password across releases. Store Helius, Jupiter and Google credentials in that file. Quote values containing dollar signs with dotenv single quotes.

From the project root on the VPS, apply an OAuth configuration change with:

```sh
cd ~/moonarch-foundation
sudo docker compose run --rm --no-deps -T api check-google-config &&
  sudo docker compose up -d --no-deps --wait api
sudo docker compose ps
```

The Google configuration check is available in API images built with the home-directory deployment. It checks the OAuth credential pair and public origin using the API startup rules. Any verified Google account can register and connect its own wallet. An upgrade imports the previous operator permission into PostgreSQL. See the [account setup](../../moonarch-backend/README.md) for new installations. For an unhealthy API, inspect `sudo docker compose logs --tail=40 api` on the VPS. The API reports the missing setting or a database initialization error. The readiness endpoint is `http://127.0.0.1:8180/readyz`.

### GitHub settings and release

Set `PUBLIC_URL` in the GitHub `production` environment to `https://moonarchtrade.aquera.xyz`. The workflow also accepts the hostname alone or a trailing slash. Each release supplies the resulting HTTPS origin to Caddy, the API and the terminal. Register `https://moonarchtrade.aquera.xyz/api/auth/google/callback` as an authorized redirect URI on the Google Web application client.

Point the Cloudflare DNS record to the Moonarch VPS, allow inbound TCP 80 and 443 and use **Full (strict)** TLS with proxying enabled. Caddy needs the HTTP ACME challenge path to reach port 80 when obtaining its first certificate. If a Cloudflare redirect or rule prevents issuance, temporarily switch the record to DNS only until Caddy obtains the certificate.

Create the GitHub Environment `production` with a main branch restriction. Set the environment secret `VPS_PASSWORD` to the deploy user's SSH password. The workflow defaults to `ubuntu@43.173.38.125:22`. Its OpenSSH client verifies the VPS Ed25519 public key recorded in `deploy/ssh_known_hosts` before sending credentials. The key was matched against the operator's VPS console. To rotate the host key, verify the new public key in the provider console and update the tracked entry. If the VPS address, port or user changes, set the corresponding environment variables `VPS_HOST`, `VPS_PORT` or `VPS_USER`. For a nonstandard port use `[host]:port` in the host entry. Configure the repository to allow the publish job to write its GHCR packages and the deploy job to read them. Application credentials live on the VPS. The registry login uses the short-lived job token.

Each push to `main` runs backend and frontend CI. When both pass, the workflow publishes images and deploys the commit to the production VPS. A queued push that has been superseded skips activation. GitHub applies any configured production environment approvals before deployment. To trigger a manual release, select **Actions → Release Moonarch → Run workflow** on `main`.

### Health and recovery

Each deployment takes a PostgreSQL custom-format backup under `~/moonarch-foundation/backups`, checks its table of contents, and waits for Compose health and API readiness. Before switching `~/moonarch-foundation/current`, it requests `/api/auth/session` over the public HTTPS origin and verifies the anonymous session response and the Google login URL when configured. On a failed upgrade the activation script starts the previous release against the existing database. Keep migrations compatible with the previous application release. Database restoration is a separate operator decision. On a failed first release the script stops the applications and preserves PostgreSQL and the backup. Include the backups in the VPS retention and off-host backup policy.

Open the [production terminal](https://moonarchtrade.aquera.xyz/login) to sign in. For local diagnostics on the VPS, check `http://127.0.0.1:3100/api/auth/session` and `http://127.0.0.1:8180/readyz`. The production database has no published port.
