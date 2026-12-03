# Implementation roadmap

This roadmap is the controlled delivery baseline. Milestones are completed only when their exit criteria and tests pass; creating folders or placeholder interfaces alone does not count.

## Product delivery direction

CIP is a **hybrid, web-first product**:
- The web application is the primary user experience and is delivered first.
- A Windows desktop application (`.exe`) is a later distribution client, not a separate product backend.
- Web and desktop must use the same Go API, domain services, job lifecycle, and Python computation contracts.
- The initial operating model is local-first. Remote access and cloud extensions are optional deployment capabilities, not assumptions in core domain logic.
- Desktop framework and packaging mechanics remain intentionally undecided until the web experience and core workflows are stable.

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
Deliver in small increments, without duplicating M2/M6 foundations:

**Progress:** M7.1 adds a Prometheus text-format API metrics endpoint with fixed method/route/status labels and request-duration histogram. M7.2 adds bounded worker queue-poll, claim, heartbeat, active-job, completion, and execution-duration metrics on a separate local worker metrics listener. Raw paths, job IDs, worker IDs, correlation IDs, payloads, and error messages are excluded. See `docs/architecture/http-telemetry.md` and `docs/architecture/worker-telemetry.md`. M7.1–M7.4 are complete: HTTP and worker metrics, queue resource bounds/backpressure, and automated database/worker recovery verification are implemented and CI-validated. M7.5 adds the local operational runbook at `docs/operations/local-runbook.md`; existing PostgreSQL and local-development guides remain complementary references. M7.3 now adds serialized queue admission with a default 10,000-job pending cap, explicit queue-full signaling, and 1 MiB JSON payload/result limits; see `docs/architecture/durable-compute-job-queue.md`. M7.4 now adds supervisor fault-injection coverage proving that claim-time database outages stop polling cleanly and heartbeat-time database interruptions cancel active execution without persisting an unsafe success or failure; worker termination, lease expiry, and restart recovery are covered by existing supervisor/PostgreSQL tests. The M7 implementation and recovery test changes are merged with successful CI.
1. **Operational contracts:** define liveness/readiness semantics, dependency status, worker state visibility, and safe diagnostic output.
2. **Telemetry baseline:** bounded-cardinality HTTP and worker metrics, request/job correlation, and documented metric names.
3. **Reliability controls:** explicit resource/concurrency bounds, queue backpressure behavior, and bounded shutdown behavior.
4. **Recovery verification:** failure-injection tests for database interruption, worker termination, lease expiry, and restart recovery.
5. **Operations documentation (complete):** local startup/verification steps, health and metrics checks, worker configuration, queue saturation, interruption recovery, safe recovery boundaries, and current limitations are documented in `docs/operations/local-runbook.md`.

**Exit:** operators can distinguish process health from dependency readiness, inspect bounded-cardinality service/worker telemetry, verify recovery behavior with automated tests, and follow documented local runbooks for common failures.

### M8 — Web frontend foundation
- Next.js/TypeScript bootstrap as the primary client.
- API client and typed contracts.
- Application shell, navigation, error/loading states.
- Authentication boundary and local session policy.
- Charting integration baseline.
- Responsive browser experience; no desktop packaging in this milestone.

**Phase A exit:** local stack starts repeatably; API, database, ingestion contracts, and Python worker communicate; jobs recover after restart; web frontend can call the API; integration/contract tests and operational docs pass.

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

### M18 — Hybrid distribution and deployment
- Deliver the optional Windows desktop client after web workflows are stable.
- Reuse the same Go API and domain contracts; do not fork business logic.
- Define local service lifecycle, configuration, data directory, upgrades, and backup behavior.
- Support optional remote API/cloud workers without making them mandatory for local-first operation.
- Validate desktop/web version compatibility and operational diagnostics.

### M19 — System hardening
Security review, load/performance tests, recovery drills, retention policies, and release documentation.

## Scope control
- M1 is documentation and repository policy, not implementation of all future modules.
- Do not introduce microservices, Kafka, Kubernetes, or Redis without measured need.
- Do not implement live trading before paper-trading and risk controls are validated.
- Do not select a desktop framework or build a second backend before the desktop milestone.
- Excel export is a required M13 capability and its contract is defined during M1.
