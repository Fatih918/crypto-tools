# Web frontend foundation

## Purpose

The web application is CIP's primary user-facing client. It consumes the existing Go API and durable job lifecycle; it must not reimplement domain logic, provider integrations, market-data persistence, or computation orchestration in the browser.

## Architectural decisions

- **Framework:** Next.js 16.4.6 App Router with TypeScript strict mode. React and React DOM are pinned to 19.3.1.
- **Rendering:** default to React Server Components for static/layout and server-renderable content. Use Client Components only for browser interaction, charts, and state that genuinely requires them.
- **Runtime:** Node.js 26 LTS is pinned by `apps/web/.nvmrc`, package engine constraints, and CI. Do not use Node.js Alpha/Current for production baseline.
- **Package management:** npm is the frontend package manager. Direct dependencies are exact-version pinned; `package-lock.json` must be committed before M8.1 is considered complete, and CI must then switch to `npm ci`.
- **API ownership:** Go remains the only application backend. Browser code calls documented API routes; do not add Next.js route handlers as a second business API or proxy arbitrary requests.
- **Contracts:** define wire types from the API contract source or validate them against Go contract fixtures. Do not manually invent endpoint paths or response envelopes.
- **Configuration:** only public, non-secret browser configuration may use NEXT_PUBLIC_ variables. Server secrets must never be serialized into client bundles.
- **Session/authentication:** the current adapter reports `not-configured`; no login, identity inference, or credential persistence exists. Follow `docs/architecture/session-security-boundary.md` before selecting and integrating a real provider.
- **Local-first connectivity:** API origin is configurable for local development. Do not hard-code localhost into reusable API modules.
- **Observability:** send a request ID when one is not already supplied by the backend contract; surface the returned request ID in diagnostic error details without exposing secrets.
- **Accessibility:** semantic HTML, keyboard navigation, visible focus, reduced-motion support, and useful status announcements are baseline requirements.
- **Responsive behavior:** support narrow mobile, tablet, and desktop browser widths. Desktop packaging remains deferred to M18.

## Frontend module boundaries

Suggested ownership under apps/web:

- app/: route segments, layouts, loading/error/not-found boundaries.
- components/: reusable presentation components; avoid domain-specific data access here.
- features/: user-facing vertical slices, each owning its UI and feature-level orchestration.
- lib/api/: typed transport client, configuration, request IDs, timeout/abort, and normalized transport errors.
- lib/contracts/: API wire types and runtime validators where required.
- lib/session/: asynchronous authentication/session adapter contract; no ad hoc token persistence.
- lib/config/: validated public runtime configuration.
- lib/visualization/: pure chart data validation and coordinate mapping.
- tests/: unit, component, contract, and browser-level tests as they are introduced.

Keep imports one-directional: routes compose features; features consume API/client and shared UI; shared UI does not import feature modules.

## API client requirements

The API client must:

1. Resolve the API origin from validated configuration.
2. Use explicit request/response types tied to backend contracts.
3. Propagate a correlation/request identifier according to the Go API contract.
4. Support AbortSignal and a bounded request timeout.
5. Distinguish network failure, timeout/abort, non-success HTTP status, and invalid response payload.
6. Preserve safe server error codes and request IDs; never expose raw internal errors or credentials.
7. Avoid automatic retries for non-idempotent requests. Any retry policy must be endpoint-aware and bounded.
8. Remain independent from React so it can be tested without rendering components.

## UX state contract

Every data-backed screen must distinguish:
- initial loading;
- successful data;
- successful but empty result;
- recoverable request failure with retry where safe;
- backend unavailable/not ready;
- invalid or unsupported response.

Do not replace errors with empty arrays or fake market values. Any fixture/demo data must be clearly marked and excluded from production API state. Chart adapters map validated input to presentation coordinates only; indicator calculations and market-data semantics remain in their owning backend/computation modules.

## Security baseline

- No secrets in NEXT_PUBLIC_ variables, source files, browser storage, logs, or error UI.
- Do not trust client-side validation as a security boundary.
- Do not render API content as raw HTML.
- Apply same-origin/CORS policy deliberately at the Go API; do not weaken it to make local development convenient.
- Treat all market/provider text as untrusted display data.
- Authentication and authorization are enforced by the backend once selected and integrated; hiding a button is not authorization.

## Current bootstrap baseline

The M8.1 implementation starts in `apps/web` using Next.js 16.4.6, React 19.3.1, TypeScript 5.9.3, ESLint 9, and Node.js 26 LTS. The initial screen is a static scaffold and explicitly states that backend data is not connected. It contains no fabricated market prices, chart values, or trading signals. The existing Go CI workflow now also runs frontend lint, TypeScript checking, and a production build on pull requests and pushes to main. Until a committed npm lockfile is present, CI uses exact direct dependency pins with npm install; this is an interim bootstrap state, not the final reproducible-install acceptance condition.

## M8 delivery sequence and acceptance

- **M8.1 Bootstrap:** reproducible install/build/lint/type-check, strict TypeScript, App Router shell, pinned Node LTS and lockfile.
- **M8.2 API client:** contract-aligned transport tests for success, backend error, timeout, abort, network failure, and malformed response.
- **M8.3 Shell and states (complete):** responsive shell, route boundaries, accessible backend status and error states.
- **M8.4 Session boundary (implementation in review):** explicit `not-configured` local state, testable adapter contract, and documented requirements for future authentication. No fake authentication or browser token storage.
- **M8.5 Charts (implementation in review):** a lightweight SVG line-chart adapter, pure finite-value/dimension validation, deterministic presentation fixture, responsive rendering, and explicit empty/invalid-data states. The fixture is visibly labeled as non-market data.

M8 is complete only when the frontend builds reproducibly, type/lint/test checks pass, can call the Go API through documented contracts, and exposes backend availability and request failures honestly. Desktop packaging is explicitly out of scope.
