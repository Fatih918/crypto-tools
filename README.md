# Crypto Intelligence Platform (CIP)

A hybrid, local-first quantitative research platform for cryptocurrency market intelligence, asset risk assessment, technical analysis, pattern recognition, historical backtesting, strategy research, and paper trading.

## Product direction

- **Asset coverage:** all assets discoverable through configured data providers and supported networks.
- **Deployment:** hybrid, with local-first operation and optional cloud extensions.
- **Research scope:** market/asset intelligence and quantitative technical research.
- **Backend:** Go modular monolith.
- **Computation:** isolated Python workers.
- **Frontend:** Next.js and TypeScript.
- **Persistence:** PostgreSQL.
- **Backtest reports:** downloadable Excel workbooks (`.xlsx`), in addition to machine-readable exports where useful.
- **Execution:** paper trading before any live-trading integration.

## Architecture status

The repository is being initialized through the M1 architecture foundation. See `docs/architecture/`, `docs/adr/`, and `docs/roadmap/` as they are added.

## Important scope note

“All assets” means assets discoverable from integrated providers and supported networks. Provider coverage, historical depth, rate limits, and data quality vary. The platform must expose those limitations rather than imply universal coverage.

## Safety and research integrity

Backtests are research simulations, not guarantees of future performance. Results must account for fees, slippage, execution assumptions, data provenance, and look-ahead bias.
