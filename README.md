# moonarch.trade

Moonarch screens Solana pools and runs simulated trading with a virtual wallet. The monorepo contains the [Go API and research workers](moonarch-backend/README.md), [Next.js terminal](moonarch-frontend/README.md) and [product and engineering docs](moonarch-docs/README.md).

Configure [Google operator login](moonarch-backend/README.md#google-operator-login) before signing in. Start the development stack from the root with `docker compose -f moonarch-backend/compose.yaml up -d --build`. The terminal runs at [localhost:3100](http://127.0.0.1:3100/auto-trade).

Open [Paper Agents](http://localhost:3100/paper-agents) to compare five independent strategies on the same market observations. See the [experiment settings](moonarch-backend/README.md#paper-agents).

GitHub runs backend and frontend CI on pull requests. Pushes to `main` automatically publish and deploy to the production VPS after both checks pass. The [production deployment guide](moonarch-docs/docs/10-deployment.md#github-actions-deployment) covers the VPS, required secrets, release verification and rollback.
