# CIP Web

Primary browser client for the Crypto Intelligence Platform.

## Requirements

- Node.js 26 LTS
- npm 11 or newer

Use the version in `.nvmrc` when managing Node with a version manager.

## Development

From this directory:

```bash
npm ci
cp .env.example .env.local
npm run dev
```

Open http://localhost:3000.

The Go API defaults to http://127.0.0.1:8080. Next.js proxies browser requests through the same-origin `/api/backend/*` path using the server-only `CIP_API_INTERNAL_BASE_URL` setting. This avoids requiring cross-origin browser access or enabling permissive CORS on the Go API. Set `CIP_API_INTERNAL_BASE_URL` in `.env.local` only when the API uses a different internal origin, then restart Next.js.

## Quality checks

```bash
npm run lint
npm run typecheck
npm test
npm run build
```

The current page remains a frontend scaffold. The API client currently covers only the Go API's implemented `GET /healthz` and `GET /readyz` routes; market data, scanner, and backtest endpoints will be integrated when their backend contracts exist. No live market data is fabricated.

## Dependency policy

Direct dependencies are pinned to exact versions and the committed `package-lock.json` is the dependency source of truth. Use `npm ci` for clean, reproducible installs in local development and CI.
