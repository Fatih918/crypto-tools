# Implementation roadmap

This roadmap is the controlled delivery baseline. Milestones are completed only when their exit criteria and tests pass; creating folders or placeholder interfaces alone does not count.

## Phase A — System foundation

### M1 — Architecture and repository foundation
- Architecture decisions and repository policy.
- Repository layout and dependency rules.
- Hashing/data-integrity policy.
- API, provider, and computation contract conventions.
- Backtest reproducibility and XLSX export specification.
- Contribution and quality gates.

**Exit:** architecture and contracts are reviewed, repository conventions are documented, and scope/non-goals are explicit.

### M2 — Core backend foundation
- Go module and application bootstrap.
- Configuration loading and validation.
- HTTP server, routing, middleware, error envelope.
- Structured logging, request IDs, health/readiness.
- Dependency wiring and graceful shutdown.

### M3 — Database foundation
- PostgreSQL connection lifecycle and pool settings.
- Migration framework and schema versioning.
- Transaction boundaries and repository conventions.
- Integration test database strategy.
- UTC, decimal, and identifier conventions.

### M4 — Provider integration foundation
- Provider capability interfaces.
- Adapter lifecycle and configuration.
- Rate limiting, retry/backoff, pagination.
- Typed provider errors and observability.
- Contract tests and provider fixtures.

### M5 — Market data foundation
- Asset/instrument identity and provider mappings.
- OHLCV schema and constraints.
- Incremental ingestion and sync cursors.
- Idempotency, candle finality, and quality validation.
- Historical data coverage metadata.

### M6 — Python computation foundation
- Python package and pinned runtime/build baseline.
- Versioned job/result contracts shared across Go and Python.
- Durable PostgreSQL queue with leases, heartbeat, retry classification, cancellation, and idempotent result persistence.
- Bounded JSONL subprocess protocol with Go-side result validation.
- Bounded Go-managed Python subprocess execution with process diagnostics and context cancellation.
- Go-managed queue polling, lease heartbeat, cooperative cancellation, retry/result persistence, and graceful-shutdown lease recovery are implemented as a reusable supervisor service. The standalone `apps/worker` executable wires PostgreSQL, the bounded Python executor, and supervisor with environment configuration and signal-driven shutdown. PostgreSQL integration tests verify abandoned-lease recovery after worker restart and reject stale-worker heartbeat, failure, and completion attempts; supervisor tests verify shutdown cancels execution without prematurely persisting job failure.

### M7 — Reliability and observability
- Structured logs and correlation IDs.
- Metrics and operational health.
- Recovery/reconciliation jobs.
- Backpressure and concurrency limits.
- Failure injection and restart tests.

### M8 — Frontend foundation
- Next.js/TypeScript bootstrap.
- API client and typed contracts.
- Application shell, navigation, error/loading states.
- Authentication boundary and local session policy.
- Charting integration baseline.

**Phase A exit:** local stack starts repeatably; API, database, ingestion contracts, and Python worker communicate; jobs recover after restart; frontend can call the API; integration/contract tests and operational docs pass.

## Phase B — Intelligence foundation

### M9 — Asset discovery and market scanner
Provider-driven asset discovery, identity resolution, coverage and freshness.

### M10 — Coin risk intelligence
Explainable findings, contract checks, liquidity/tokenomics indicators, risk scoring with evidence and coverage limitations.

### M11 — Technical indicator engine
Deterministic EMA/SMA, RSI, MACD, ATR, Bollinger Bands, and volume calculations with fixture-based tests.

### M12 — Pattern recognition
Swing-point extraction, configurable geometric definitions, candidate/confirmed/invalidated lifecycle, and detection statistics.

### M13 — Quantitative backtesting
Event-driven simulation, execution assumptions, cost model, trade ledger, metrics, reproducibility, and XLSX report export.

### M14 — Strategy research
Versioned strategy definitions, parameter experiments, out-of-sample and walk-forward workflows.

## Phase C — Product completion

### M15 — Advanced validation
Robustness tests, sensitivity analysis, regime segmentation, and bias checks.

### M16 — Paper trading
Virtual accounts, order/fill lifecycle, positions, portfolio accounting, and reconciliation.

### M17 — Analytics and visualization
Market/pattern research dashboards, strategy comparisons, and report library.

### M18 — Hybrid deployment
Optional remote access, backup/sync, cloud workers, and local-first failure behavior.

### M19 — System hardening
Security review, load/performance tests, recovery drills, retention policies, and release documentation.

## Scope control
- M1 is documentation and repository policy, not implementation of all future modules.
- Do not introduce microservices, Kafka, Kubernetes, or Redis without measured need.
- Do not implement live trading before paper-trading and risk controls are validated.
- Excel export is a required M13 capability and its contract is defined during M1.
