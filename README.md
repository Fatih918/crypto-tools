# Crypto Intelligence Platform (CIP)

A hybrid, web-first, local-first quantitative research platform for cryptocurrency market intelligence, asset risk assessment, technical analysis, pattern recognition, historical backtesting, strategy research, and paper trading.

## Product direction

- **Product distribution:** hybrid; web is the primary experience, with an optional Windows desktop client planned later.
- **Deployment:** local-first by default, with optional remote/cloud extensions.
- **Asset coverage:** all assets discoverable through configured data providers and supported networks.
- **Research scope:** market/asset intelligence and quantitative technical research.
- **Backend:** one Go modular monolith shared by web and desktop clients.
- **Computation:** isolated Python workers managed by the Go backend.
- **Frontend:** Next.js and TypeScript web application.
- **Persistence:** PostgreSQL.
- **Backtest reports:** downloadable Excel workbooks (`.xlsx`), in addition to machine-readable exports where useful.
- **Execution:** paper trading before any live-trading integration.

## Delivery strategy

1. Complete backend reliability and observability foundations.
2. Build the primary web application and core research workflows.
3. Add the Windows desktop distribution client after the web experience is stable.
4. Keep domain logic, API contracts, job processing, and computation shared across clients.

The desktop framework and packaging approach are deliberately deferred. Desktop must not introduce a second backend or fork business logic.

## Current foundation

M1–M13 foundations are implemented for their defined scopes. M14 strategy research and out-of-sample validation are in progress; M15–M19 are planned and decomposed in the implementation roadmap. The production worker registers dedicated final-test and walk-forward window handlers. Final-test evidence is persisted immutably and exposed through a read-only, integrity-verified report API. Deterministic rolling/anchored schedules, durable PostgreSQL schedule/window persistence, and per-window selection isolation are implemented. M14.5.5.4 implements independent per-window test execution identities, atomic reference-only queue dispatch, lease-guarded M13 runs, immutable result evidence, retry handling, and shutdown/reclaim. Its PostgreSQL acceptance suite is complete; GitHub Actions run #1096 passed all validation stages before the final documentation-only status update. PR #239 remains open for review and has not been merged. See `docs/architecture/`, `docs/adr/`, and `docs/roadmap/implementation-roadmap.md`.

## Important scope note

“All assets” means assets discoverable from integrated providers and supported networks. Provider coverage, historical depth, rate limits, and data quality vary. The platform must expose those limitations rather than imply universal coverage.

## Safety and research integrity

Backtests are research simulations, not guarantees of future performance. Results must account for fees, slippage, execution assumptions, data provenance, and look-ahead bias.
