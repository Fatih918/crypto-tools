# System overview

## Product

Crypto Intelligence Platform (CIP) is a hybrid, local-first quantitative research platform. Its primary workflows are market discovery, asset risk research, technical analysis, pattern statistics, reproducible backtesting, strategy validation, and paper trading.

## Logical components

### Presentation
- Next.js + TypeScript web application.
- Dashboard, asset explorer, market scanner, chart workspace, research workbench, backtest lab, report downloads, and paper-trading views.
- Communicates with the Go API over versioned HTTP APIs; WebSocket/SSE may be introduced for live updates when needed.

### Application and domain backend (Go)
- API and request validation.
- Asset and instrument registry.
- Provider orchestration and ingestion scheduling.
- Durable computation job lifecycle.
- Domain services and persistence coordination.
- Authorization, configuration, audit events, and operational health.

### Quantitative workers (Python)
- Indicator calculations.
- Pattern detection.
- Backtest simulation and metric calculation.
- Strategy parameter experiments.
- Excel report rendering using openpyxl.

Workers do not independently own business state. They consume versioned job inputs and emit versioned results; Go validates and persists lifecycle transitions.

### Persistence (PostgreSQL)
- Asset identities and provider mappings.
- Exchange and market instrument metadata.
- OHLCV and market snapshots.
- Risk assessments and findings.
- Indicator and pattern results.
- Strategies, versions, backtest runs, trades, and metrics.
- Durable jobs, provider sync cursors, and audit metadata.

### External providers
- Exchange market-data APIs.
- Market aggregators.
- Blockchain RPC/indexer and token-security providers.
- Optional cloud storage/compute integrations.

Each integration is behind a provider adapter. Provider-specific identifiers and limitations must be retained as provenance, not leaked into domain contracts.

## Domain boundaries

1. **Asset Catalog:** canonical assets, chains, contracts, aliases, and provider identifiers.
2. **Market Data:** instruments, OHLCV, snapshots, ingestion, normalization, and quality.
3. **Coin Intelligence:** explainable risk findings with evidence, source, timestamp, and confidence/coverage.
4. **Technical Analysis:** deterministic indicator definitions and values.
5. **Pattern Recognition:** pattern candidates, confirmation rules, invalidation, and detection metadata.
6. **Backtesting:** simulation, execution model, trade ledger, and performance metrics.
7. **Strategy Research:** versioned strategy definitions, parameter sets, and validation experiments.
8. **Paper Trading:** virtual accounts, orders, fills, positions, and portfolio accounting.
9. **Reporting:** immutable export artifacts, including XLSX workbooks.

A domain may call another domain through application interfaces, but must not reach into another domain's persistence implementation.

## Runtime topology

Initial local topology:
- web application
- Go API
- PostgreSQL
- one or more bounded Python workers

Cloud topology is optional and may add remote access, backup/synchronization, or additional workers. Local workflows must not require cloud availability.

## Reliability principles

- Idempotent ingestion and job handlers.
- Bounded retries with backoff and provider-aware rate limiting.
- Explicit job states and recoverable leases.
- UTC timestamps and documented candle boundary semantics.
- Raw/source data retained separately from derived outputs.
- Structured logs, health/readiness checks, metrics, and correlation IDs.
- Resource limits and backpressure for low-memory environments.
