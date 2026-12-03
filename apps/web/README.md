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
npm run dev
```

Open http://localhost:3000.

## Quality checks

```bash
npm run lint
npm run typecheck
npm test
npm run build
```

The current page is a frontend scaffold only. It does not connect to the Go API and does not display live market data. API integration is a separate M8.2 increment.

## Dependency policy

Direct dependencies are pinned to exact versions and the committed `package-lock.json` is the dependency source of truth. Use `npm ci` for clean, reproducible installs in local development and CI.
