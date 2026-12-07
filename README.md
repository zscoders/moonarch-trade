# moonarch.trade

Moonarch screens Solana pools and runs simulated trading with a virtual wallet. The monorepo contains the [Go API and research workers](moonarch-backend/README.md), [Next.js terminal](moonarch-frontend/README.md) and [product and engineering docs](moonarch-docs/README.md).

Start the development stack from the root with `docker compose -f moonarch-backend/compose.yaml up -d --build`. The terminal runs at [localhost:3100](http://127.0.0.1:3100/auto-trade).

GitHub runs backend and frontend CI on pull requests and on pushes to main. The [production deployment guide](moonarch-docs/docs/10-deployment.md#github-actions-deployment) covers the VPS, required secrets, release verification and rollback.
