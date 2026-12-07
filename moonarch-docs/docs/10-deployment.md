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

The root workflow **Release Moonarch** tests the selected main commit, builds the API, research and web images for Linux amd64, and publishes them to GHCR. The VPS pulls the exact image digests from the release. PostgreSQL 17 is pinned to the digest selected for that release. The production Compose project has its own persistent database and control volumes. The API and terminal listen on loopback. Use an SSH tunnel to access this single-operator terminal, or put an authenticated TLS gateway in front of it.

### One-time VPS setup

On the Ubuntu VPS, provide `curl` and `flock`. The activation script uses the installed Docker CLI and Compose plugin. If either is missing, it installs the required Ubuntu packages through non-interactive sudo. An existing Docker CE installation uses its own Compose plugin package. The deploy user needs access to the Docker daemon directly or through `sudo -n`. On hosts with restricted sudo, provision Docker and daemon access before the first release. For the existing ubuntu account, provision the directories with:

```sh
sudo install -d -m 0700 -o ubuntu -g ubuntu /opt/moonarch
sudo install -d -m 0750 -o root -g ubuntu /etc/moonarch
sudo -u ubuntu test -f /etc/moonarch/production.env || sudo install -m 0600 -o ubuntu -g ubuntu /dev/null /etc/moonarch/production.env
```

Run the file creation command only on first setup. Populate the file on the VPS with a strong `POSTGRES_PASSWORD`. Use dotenv single quotes for values containing dollar signs. Optional settings are `HELIUS_API_KEY`, `JUPITER_API_KEY`, `MOONARCH_SOLANA_RPC_URL` and `MOONARCH_SCREEN_INTERVAL`. Changing the PostgreSQL password on an existing volume requires updating the database role as well. The production profile starts Paper and read-only market observation with transaction signing locked.

### GitHub settings and release

Create the GitHub Environment `production` with a main branch restriction. Set the environment secret `VPS_PASSWORD` to the deploy user's SSH password. The workflow defaults to `ubuntu@43.173.38.125:22`. Its OpenSSH client verifies the VPS Ed25519 public key recorded in `deploy/ssh_known_hosts` before sending credentials. The key was matched against the operator's VPS console. To rotate the host key, verify the new public key in the provider console and update the tracked entry. If the VPS address, port or user changes, set the corresponding environment variables `VPS_HOST`, `VPS_PORT` or `VPS_USER`. For a nonstandard port use `[host]:port` in the host entry. Configure the repository to allow the publish job to write its GHCR packages and the deploy job to read them. Application credentials live on the VPS. The registry login uses the short-lived job token.

Each push to `main` runs backend and frontend CI. When both pass, the workflow publishes images and deploys the commit to the production VPS. A queued push that has been superseded skips activation. GitHub applies any configured production environment approvals before deployment. To trigger a manual release, select **Actions → Release Moonarch → Run workflow** on `main`.

### Health and recovery

Each deployment takes a PostgreSQL custom-format backup under `/opt/moonarch/backups`, checks its table of contents, and waits for Compose health, API readiness and the terminal scanner proxy before switching `/opt/moonarch/current`. On a failed upgrade the activation script starts the previous release against the existing database. Keep migrations compatible with the previous application release. Database restoration is a separate operator decision. On a failed first release the script stops the applications and preserves PostgreSQL and the backup. Include the backups in the VPS retention and off-host backup policy.

For operator access run `ssh -L 3100:127.0.0.1:3100 ubuntu@43.173.38.125`, then open the local terminal. The production database has no published port.
