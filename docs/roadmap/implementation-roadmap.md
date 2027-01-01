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

**Progress:** M7.1–M7.5 are complete. The API and worker expose bounded-cardinality Prometheus metrics (`docs/architecture/http-telemetry.md`, `docs/architecture/worker-telemetry.md`); queue admission and payload/result sizes are bounded (`docs/architecture/durable-compute-job-queue.md`); automated tests cover database interruption, worker termination, lease expiry, and restart recovery; and local operational procedures are documented in `docs/operations/local-runbook.md`. M7 implementation and recovery changes are merged with successful CI.
1. **Operational contracts:** define liveness/readiness semantics, dependency status, worker state visibility, and safe diagnostic output.
2. **Telemetry baseline:** bounded-cardinality HTTP and worker metrics, request/job correlation, and documented metric names.
3. **Reliability controls:** explicit resource/concurrency bounds, queue backpressure behavior, and bounded shutdown behavior.
4. **Recovery verification:** failure-injection tests for database interruption, worker termination, lease expiry, and restart recovery.
5. **Operations documentation (complete):** local startup/verification steps, health and metrics checks, worker configuration, queue saturation, interruption recovery, safe recovery boundaries, and current limitations are documented in `docs/operations/local-runbook.md`.

**Exit:** operators can distinguish process health from dependency readiness, inspect bounded-cardinality service/worker telemetry, verify recovery behavior with automated tests, and follow documented local runbooks for common failures.

### M8 — Web frontend foundation

Deliver in small, independently verifiable increments:

1. **M8.1 — Frontend architecture and bootstrap (complete):** Next.js App Router, TypeScript strict mode, pinned runtime/package manager, reproducible build and lint/type-check commands.
2. **M8.2 — API integration foundation (complete):** typed API client for existing health/readiness routes, centralized same-origin API path, request ID propagation, timeout/abort behavior, normalized errors, and contract-aligned tests. No invented endpoints.
3. **M8.3 — Application shell (complete):** responsive navigation/layout, route boundaries, accessible loading/empty/error states, and live backend readiness visibility based on Go health/readiness contracts.
4. **M8.4 — Session/security boundary (complete):** document explicit local-session behavior, add a testable UI-independent session adapter, and define security requirements before any network or multi-user deployment.
5. **M8.5 — Visualization baseline (complete):** lightweight SVG chart adapter, deterministic presentation fixture, and explicit empty/invalid-data states. Fixture values are labeled and are not market data.

No desktop packaging in this milestone. See docs/architecture/web-frontend-foundation.md.

**Phase A exit:** local stack starts repeatably; API, database, ingestion contracts, and Python worker communicate; jobs recover after restart; web frontend can call the API; integration/contract tests and operational docs pass.

## Phase B — Intelligence foundation

### M9 — Asset discovery and market scanner
Provider-driven asset discovery, identity resolution, coverage and freshness.

1. **M9.1 — Asset Catalog domain (complete):** canonical asset model and validation, contract-based identity primitive, provider-scoped identity for assets without contract addresses, and explicit separation from venue instruments.
2. **M9.2 — Provider asset discovery (complete):** provider-neutral discovery request/result contract, capability enforcement, bounded pagination, normalized candidate validation, and deterministic contract tests.
3. **M9.3 — Identity resolution (complete):** deterministic contract/provider matching, duplicate candidate classification, explicit conflict/ambiguity/unresolved outcomes, and audit-ready read-only decision objects. No automatic asset merge or mapping mutation.
4. **M9.4 — Instrument discovery (complete):** provider-neutral venue listing contract, bounded pagination, market/status enums, provider-scoped base/quote references, and exact-decimal trading increments. Persistence remains a separate transactional application workflow.
5. **M9.5 — Market scanner API (complete):** bounded search, filters, keyset pagination, canonical asset metadata, and provider-scoped coverage/freshness.
6. **M9.6 — First real provider adapter (complete):** Binance Spot public historical-candle adapter using the shared HTTP client and existing ingestion contract. This does not add account/trading access.
7. **M9.7 — Bounded ingestion runner (complete):** explicit one-instrument/one-timeframe one-shot runner using the provider registry, shared HTTP client/rate limiter, existing ingestion service, and durable PostgreSQL cursor. No automatic scheduling or exchange catalog discovery.

**M9 local acceptance:** the Binance Spot `BTCUSDT` 1h ingestion runner was executed against local PostgreSQL. Two pages were fetched and 101 candles were stored; the coverage record reports the same count and time range. A repeated run preserved `total_rows = unique_candles = 101`, verifying local ingestion idempotency for this instrument/timeframe. The live Market Scanner API was also queried locally and returned HTTP 200 with the expected BTCUSDT canonical metadata, provider count, candle count, and latest market-data timestamp. These are bounded smoke tests, not evidence of complete historical coverage or production-scale behavior.

**M9 exit:** provider discovery and identity contracts, scanner API, Binance historical-candle adapter, bounded runner, durable persistence, local ingestion idempotency, and the local scanner read path are implemented or verified. M9 is accepted for the current foundation scope; wider asset/provider coverage and production-scale validation remain future work.

### M10 — Coin risk intelligence

Explainable findings, contract checks, liquidity/tokenomics indicators, and evidence-backed risk assessment with explicit coverage limitations.

1. **M10.1 — Risk evidence contracts (complete):** typed evidence, finding, severity, and assessment contracts; structural validation; evidence-reference integrity; explicit insufficient-data semantics. No aggregate risk score in this increment.
2. **M10.2 — Source capability and provenance (complete):** stable source descriptors, explicit supported/unsupported capability declarations, and distinct source-observation/retrieval timestamps are implemented in `internal/intelligence`; provider-specific normalization and source integrations remain future increments.
3. **M10.3 — Contract/security evidence (complete):** chain-aware contract references, EIP-155 address shape validation without rewriting addresses, normalized security-signal contracts, explicit unavailable states, and conversion into shared evidence are implemented. No explorer/on-chain provider integration or risk verdict is included.
4. **M10.4 — Liquidity intelligence:** derive bounded, time-windowed indicators from supported market data; distinguish exchange volume from on-chain liquidity and disclose unavailable spread/depth.
   - **M10.4.1 — Liquidity observation contracts (complete):** provider/instrument/timeframe-scoped UTC windows, provenance, finality, quality-state handling, nullable quote-volume/trade-count inputs, and a strict 10,000-interval bound.
   - **M10.4.2 — Liquidity activity metrics (complete):** deterministic venue-reported quote-turnover and trade-activity totals, explicit interval/field coverage counts, suspect-candle exclusion, and incomplete-total semantics.
   - **M10.4.3 — Liquidity freshness evaluation (complete):** deterministic source, retrieval, and latest completed-candle age checks against explicit thresholds and an injected `as_of` timestamp. No universal freshness threshold is assumed.
   - **M10.4.4 — Market-data correction tracking (complete):** database-level append-only before/after snapshots for material candle updates, source payload hash retention, and no-op replay suppression.
   - **M10.4.5 — Candle revision reconstruction (complete):** validate ordered revision chains and reconstruct each observed candle snapshot without silently repairing broken history.
5. **M10.5 — Tokenomics intelligence:** normalize circulating/total/max supply only when source definitions and timestamps are comparable; preserve explicit unavailable states and decimal precision.
   - **M10.5.1 — Supply observation contracts (complete):** validate non-negative decimal supply observations, units, metric definitions, source provenance, and explicit missing/stale/unsupported/conflicted states.
   - **M10.5.2 — Supply comparability policy (complete):** same-asset/same-metric comparison, exact unit/definition matching, explicit freshness and timestamp-skew policy, and deterministic comparable/not-comparable/insufficient-data outcomes. No cross-metric ratios.
6. **M10.6 — Explainable assessment and scoring policy:** deterministic versioned scoring, dimension coverage, missing/stale/conflicted evidence treatment, and insufficient-data thresholds.
   - **M10.6.1 — Assessment policy contracts (complete):** versioned dimension weights and required metrics, minimum coverage thresholds, monotonic severity-point mappings, and explicit actions for missing/stale/unsupported/conflicted evidence.
   - **M10.6.2 — Deterministic risk assessment evaluator (complete):** evidence-linked metric assessments, per-dimension coverage and scores, weighted aggregate score, explicit partial/insufficient-data outcomes, and deterministic integer arithmetic. No missing-value imputation or probability claims. CI passed formatting, Go tests, race detector, vet, frontend checks/build, and Python contract tests after merge.
   - **M10.6.3 — Assessment explanation and audit trace (complete):** deep-copied policy snapshot, deterministic per-required-metric decision trace, severity-point mapping, unavailable-evidence action/reason, contribution flag, and source evidence provenance references. GitHub Actions passed formatting, Go tests, race detector, vet, frontend checks/build, and Python contract tests after merge.
7. **M10.7 — API and acceptance:** bounded read API, persistence/application wiring, fixtures, integration tests, and local end-to-end verification.
   - **M10.7.1 — Append-only assessment snapshot schema (complete):** asset-scoped versioned JSONB snapshots retain the policy, evidence, normalized metrics, evaluation, and audit trace together; indexed history lookup, SHA-256 digest storage, append-only trigger, and PostgreSQL integration coverage. PR #67 merged with successful formatting, Go tests, race detector, vet, frontend checks/build, and Python contract tests.
   - **M10.7.2 — Snapshot repository and integrity (complete):** repository insert/read operations, deterministic normalization and serialization, SHA-256 digest calculation and verification after JSONB round-trip, strict snapshot-version decoding, indexed-metadata cross-checks, and PostgreSQL integration coverage. Post-merge CI passed formatting, Go tests, race detector, vet, frontend checks/build, and Python contract tests.
   - **M10.7.3 — Risk assessment application service (complete):** validates request identity/timestamp and policy, coordinates snapshot creation, maps duplicate primary-key violations to an explicit conflict, preserves persistence errors, honors context cancellation, and leaves transaction ownership with the caller. PR #69 merged; post-merge CI passed.
   - **M10.7.4 — Risk assessment HTTP API (complete):** explicit request/response DTOs, strict bounded JSON input, canonical UUID validation, POST snapshot creation, GET integrity-verified snapshot retrieval, stable HTTP error mapping, API wiring, route/handler tests, and contract documentation. PR #70 merged; post-merge CI passed.
   - **M10.7.5 — End-to-end acceptance (complete):** the local PostgreSQL-backed API acceptance script passed all four checks: POST created an `insufficient_data` snapshot, GET returned the persisted snapshot with the same SHA-256 digest, duplicate ID returned HTTP 409, and an unknown ID returned HTTP 404. The run recorded assessment ID `242b73e1-d09a-495c-a194-d3d63ff23176`, asset ID `10000000-0000-4000-8000-000000000001`, and digest `54810f8dfb8e66ab47c17af15dc72cc9b5f406813f68575490470fb95172fba1`. Integrity-failure and service-unavailable mappings remain covered by automated tests, not this four-step smoke script. This is bounded local validation, not tamper-resistance or production-scale proof.


8. **M10.8 — Provider-backed risk evidence integration:** connect validated provider observations to the intelligence domain without inventing unsupported evidence.
   - **M10.8.1 — Persisted market data to liquidity window (complete):** read a single provider/instrument/timeframe window from PostgreSQL, require final candles, preserve valid/suspect quality and nullable quote-volume/trade-count fields, retain missing intervals, and require explicit caller-supplied source provenance. Current read bound is 1,000 intervals; no provider fetch, risk score, or assessment persistence is added.
   - **M10.8.2 — Liquidity metric assessment mapping (complete):** map exact quote-turnover and trade-count totals into evidence and liquidity-dimension metric assessments; require caller-supplied severity classifications, preserve coverage/freshness metadata, and map incomplete/stale/unknown data to explicit unavailable statuses without inventing numeric values.
   - **M10.8.3 — Provider capability and unavailable-evidence integration (complete):** require a validated source descriptor and explicit market-liquidity capability declaration; enforce descriptor/declaration consistency and provenance identity; emit unsupported evidence for declared unsupported sources without inventing values, units, or severity; preserve the existing missing/stale/conflicted distinctions.
   - **M10.8.4 — Liquidity risk assessment orchestration (complete):** compose the persisted liquidity-window reader, capability-aware evidence mapper, and immutable snapshot creator in one application service; skip candle reads for unsupported sources; reject invalid capability declarations and source-provenance mismatches before repository access; preserve caller-owned policies and thresholds. PR #79 merged and post-merge CI passed. No public HTTP endpoint, provider fetch, or asset/instrument identity resolver is introduced.
   - **M10.8.5 — PostgreSQL-backed liquidity assessment integration acceptance (complete):** a PostgreSQL integration test exercises the complete application path using persisted market-data candles and the real risk snapshot repository; verifies exact quote-turnover/trade-count totals, freshness, complete evaluation, and SHA-256 snapshot read-back; and rolls back the append-only assessment snapshot transaction while cleaning up market-data fixtures. PR #80 merged; post-merge GitHub Actions run #294 passed. This is automated integration coverage against PostgreSQL 16 in CI, not production-scale or external-provider validation.

The domain contract and non-goals are specified in `docs/domain/coin-risk-intelligence.md`.

### M11 — Technical indicator engine
Deterministic EMA/SMA, RSI, MACD, ATR, Bollinger Bands, and volume calculations with fixture-based tests.

1. **M11.1 — Indicator contracts and calculation conventions (complete):** introduce a pure Go indicator contract with validated final/valid OHLCV inputs, UTC strictly increasing contiguous candle timestamps, explicit gap rejection, finite IEEE-754 binary64 values, versioned timestamp-aligned output points, and documented warmup semantics. Calculation conventions for SMA, EMA, RSI, MACD, ATR, Bollinger Bands, and volume indicators are documented. No calculation or signal logic was included in this increment. PR #82 merged with GitHub Actions run #298 successful.

2. **M11.2 — SMA and EMA (complete):** close-price SMA and EMA are pure functions using the M11.1 validated candle/output contracts. SMA uses a sliding arithmetic mean; EMA uses alpha = 2/(period+1) and an SMA seed. Both expose explicit warmup points, reject invalid periods/input candles, and reject non-finite calculation results. Fixture tests cover known sequences, period 1, insufficient data, and invalid input. PR #83 merged; post-merge CI run #302 passed.

3. **M11.3 — RSI (complete):** close-price RSI uses Wilder smoothing, initial arithmetic-mean gain/loss over `period` price changes, first ready output at candle index `period`, explicit 0/50/100 edge handling, timestamp alignment, and finite-value validation. Tests cover known mixed sequences, monotonic up/down, flat prices, period 1, insufficient data, and invalid inputs. PR #84 merged; post-merge GitHub Actions run #304 passed formatting, Go tests, race detector, vet, frontend lint/type-check/API tests/build, and Python contract tests.

4. **M11.4 — MACD (complete):** implement close-price MACD as fast EMA minus slow EMA, signal EMA seeded from the first complete MACD window, and histogram as MACD minus signal. Require positive periods with fast less than slow; expose `macd`, `signal`, and `histogram` only once all components are ready. With 12/26/9 parameters, first ready output is at candle index 33. Tests cover deterministic numeric fixtures, default warmup boundary, insufficient data, invalid periods/input candles, timestamp alignment, and finite outputs. PR #85 merged; post-merge CI run #308 passed.

5. **M11.5 — Average True Range (complete):** calculate true range from high-low and previous-close gaps, using high-low for the first candle. Seed ATR with the arithmetic mean of the first complete true-range window, then apply Wilder smoothing. Expose the `value` output with explicit warmup, timestamp alignment, and finite-value checks. PR #86 merged; post-merge CI run #311 passed formatting, Go tests, race detector, vet, frontend checks/build, and Python contract tests.

6. **M11.6 — Bollinger Bands (complete):** calculate the middle band using SMA and population standard deviation over the same close-price window; calculate upper/lower bands using an explicit positive integer standard-deviation multiplier. Expose `upper`, `middle`, and `lower` with explicit warmup and finite-value checks. Integer multiplier is used to fit the version-1 integer parameter metadata contract. Tests cover deterministic population-deviation fixtures, period 1, insufficient data, invalid parameters/input, timestamp alignment, and non-finite variance. PR #88 merged; post-merge GitHub Actions run #315 passed formatting, Go tests, race detector, vet, frontend lint/type-check/API tests/build, and Python contract tests.

7. **M11.7 — Volume indicators (complete):** implement volume SMA and On-Balance Volume (OBV) as pure calculations over validated candles. Require an explicit caller-declared base/quote volume unit; encode the selected unit in the indicator identifier because version-1 series parameters are integer-only. Volume SMA uses a rolling arithmetic mean with explicit warmup. OBV uses close direction to add/subtract the current candle volume, carries the previous value on unchanged closes, and marks the first point warmup because no prior close exists. Reject invalid units and non-finite intermediate/results. Tests cover numeric fixtures, unit metadata, warmup, period one/insufficient data, invalid inputs, timestamp alignment, and overflow. PR #89 merged; post-merge GitHub Actions run #317 passed formatting, Go tests, race detector, vet, frontend lint/type-check/API tests/build, and Python contract tests.

### M12 — Pattern recognition
Swing-point extraction, configurable geometric definitions, candidate/confirmed/invalidated lifecycle, and detection statistics.

1. **M12.1 — Deterministic swing-point extraction (complete):** introduce a pattern-owned finalized OHLC candle contract and strict local swing-high/swing-low extraction with configurable left/right confirmation windows. Reject invalid, provisional, non-finite, non-UTC, or gapped candle input. A pivot is emitted only when the full right-side window exists; equal neighboring highs/lows do not qualify. Outside candles may emit both types in deterministic high-then-low order. Tests cover numeric fixtures, confirmation timing, right-edge behavior, equal-price disqualification, outside candles, invalid configuration, and candle validation. PR #90 merged; post-merge GitHub Actions run #321 passed.

2. **M12.2 — Swing sequence normalization (complete):** collapse consecutive same-type pivots to the most extreme representative, retain the earlier point on equal-price ties, preserve outside-candle high-then-low ordering, and retain the selected pivot's own confirmation metadata. Reject invalid or unordered input rather than silently sorting or repairing it. PR #91 merged; the latest commit's GitHub Actions `go` check succeeded.

3. **M12.3 — Swing-leg measurements (complete):** derive deterministic adjacent-pivot movement measurements from normalized swing points: direction, signed absolute/percentage price change, pivot-index distance, and elapsed time. Reject non-normalized sequences and non-finite derived values. Preserve same-index outside-candle pairs as zero-duration geometric observations. PR #92 merged; GitHub Actions `go` check passed.

4. **M12.4 — Versioned geometric pattern definitions (complete):** add a declarative contract for ordered alternating swing types, per-leg bar and absolute percentage-movement bounds, and indexed signed relative-price constraints. Validate definition identity/version, sequence structure, bound consistency, finite numeric values, relation indexes, and duplicate directed relations. PR #93 merged.

5. **M12.5 — Deterministic geometric definition matcher (complete):** evaluate one exact-length normalized swing window against a validated definition; require exact swing-type order and enforce inclusive per-leg and indexed price-relation bounds. Invalid definitions or swing metadata return errors; valid non-matches return false. No sliding-window search, tolerance, scoring, confidence, lifecycle, statistics, persistence, API, or trade signals. PR #94 merged.

6. **M12.6 — Pattern candidate lifecycle (complete):** create an in-memory candidate only from a successful geometric match; preserve the definition ID/version and matched confirmed swing window; timestamp detection at final swing confirmation; allow explicit candidate-to-confirmed or candidate-to-invalidated transitions with UTC timestamps and reasons; reject invalid or terminal-state transitions. No automated confirmation/invalidation rules, transition history, persistence, API, scoring, statistics, or trade signals.

7. **M12.7 — Bounded sliding-window pattern search (complete):** scan a normalized swing sequence across every contiguous exact-length window; retain overlapping matches in deterministic ascending input order; report input offsets, candle pivot indexes, and definition ID/version; bound each request to 10,000 swing points. No candidate identity assignment, lifecycle automation, persistence, API, scoring, statistics, or trading signals.

8. **M12.8 — Search-result candidate generation integration (complete):** convert ordered sliding-window matches into pending in-memory candidates using caller-supplied unique IDs; validate match structure and definition identity/version; re-evaluate geometric constraints before candidate creation; preserve detection time at final swing confirmation. No automatic ID generation, confirmation/invalidation rules, transition history, persistence, API, scoring, statistics, or trading signals.

9. **M12.9 — Pattern detection lifecycle statistics (complete):** aggregate validated candidate counts by definition ID/version and lifecycle state (pending, confirmed, invalidated), with earliest/latest detection timestamps and deterministic ordering. Reject malformed candidates and duplicate IDs. These are descriptive lifecycle observations, not accuracy, confidence, win-rate, or profitability metrics. No persistence, API, historical time buckets, or automated lifecycle decisions. PR #98 merged; GitHub Actions validation passed.

### M13 — Quantitative backtesting
Event-driven simulation, execution assumptions, cost model, trade ledger, metrics, reproducibility, and XLSX report export.

1. **M13.1 — Backtest domain contracts (implementation complete):** add transport/storage-independent Go contracts for versioned strategy identity and JSON-object parameters, dataset identity and SHA-256 fingerprint, instrument/venue/market/timeframe scope, UTC evaluation range, execution cost assumptions, and universe policy. Add the immutable `pattern-outcome-v1` policy (structural stop, 2R target, 20-candle horizon, next-candle-open entry, conservative stop-first ambiguity), evaluation request/result contracts, and validation tests. No event evaluator, persistence, HTTP, or worker behavior is included in this increment.
2. **M13.2 — Deterministic event timeline and signal evaluation (implementation complete):** add a pure-Go pattern outcome evaluator with confirmation-time-to-next-open entry alignment, entry candle included in the 20-candle horizon, structural-stop geometry validation, 2R target calculation, chronological finalized-OHLC evaluation, gap/insufficient-data handling as inconclusive, and conservative stop-first resolution when both barriers are touched in one candle. Add unit tests and document information availability. Portfolio fills, costs, persistence, and APIs remain out of scope.
3. **M13.3 — Execution and fill simulation:**
   - **M13.3.1 — Execution contracts (implementation complete):** define exact-decimal order/fill, position-sizing, portfolio, position, and trade-ledger contracts. Baseline OHLCV policy uses next-candle-open all-or-none fills, explicit short permission, quantity-step rounding down, and stop-first intrabar collision handling. PR #103 merged; GitHub Actions run #366 passed.
   - **M13.3.2 — Deterministic portfolio simulator:**
     - **M13.3.2.1 — Fixed-risk position sizing (implementation complete):** calculate exact risk-budget and maximum-notional quantities using rational decimal arithmetic; floor to quantity step and reject below-minimum results. Long/short stop geometry is validated. PR #104 merged; GitHub Actions run #369 passed.
     - **M13.3.2.2 — Event-driven portfolio and ledger simulation:**
       - **M13.3.2.2.1 — Simulation request/result contracts (complete):** validate multi-instrument/timeframe scopes, finalized exact-decimal OHLC inputs, unique confirmed signals, exact next-open alignment, deterministic signal ordering, and trade/equity/rejection output contracts. PR #105 merged.
       - **M13.3.2.2.2 — Deterministic event engine (implementation complete):** add a pure-Go exact-decimal event engine for opening-gap exits, exact-time all-or-none entries, fixed-risk sizing, cash and full-notional short collateral, stop-first intrabar barriers, data-gap rejection, end-of-test liquidation, and trade/equity/rejection ledgers. Trading costs, persistence, API, and performance metrics remain separate increments. PR #106 merged; post-merge Go CI passed.
4. **M13.4 — Trading cost model:**
   - **M13.4.1 — Per-fill fee, spread, and slippage calculator (complete):** define a versioned exact-decimal cost policy and pure calculator for adverse buy/sell execution prices, fee, spread, slippage, and total per-fill cost. The default policy is explicitly zero-cost; non-zero assumptions require a custom policy identity/version. Funding/borrow carry and portfolio ledger integration remain separate work.
   - **M13.4.2 — Portfolio cost integration (complete):** require a versioned cost policy on each simulation request; apply adverse costs independently to entry and exit fills; size using the executed entry price; preserve reference gross P&L and net P&L separately; and update cash/equity from executed prices and fees. Reject omitted assumptions. PR #108 merged; GitHub Actions passed.
   - **M13.4.3 — Funding and borrow carry costs:**
     - **M13.4.3.1 — Versioned carry-cost contracts and calculators (implementation complete):** define explicit funding-rate sign/mark-price conventions, ACT/365 Fixed annualized borrow accrual, source/rate availability timestamps, look-ahead rejection, and exact-decimal pure calculators. No portfolio ledger integration yet.
     - **M13.4.3.2 — Portfolio carry integration:**
     - **M13.4.3.2.1 — Portfolio carry event and ledger contracts (complete):** add explicit, source-backed funding-event and borrow-interval inputs to portfolio requests, a versioned carry policy on requests/results, and normalized carry-ledger record contracts. Validate scope, evaluation range, event-timeline alignment, unique event identity, decimal cash-flow sign, and provenance. PR #110 merged; GitHub Actions run #398 passed.
     - **M13.4.3.2.2 — Deterministic carry event application (implementation complete):** apply explicit funding settlements and borrow intervals only to matching open positions in deterministic timestamp/event-ID order. Opening-gap exits precede settlement; settlement precedes new entries and intrabar exits. Reconcile signed carry into cash, per-trade net P&L, and immutable carry records; reject unmatched positions, side/quantity mismatches, and cash overdrafts. No schedule or rate is inferred from OHLC. PR #111 merged; final GitHub Actions check passed.
5. **M13.5 — Performance metrics:** calculate documented trade, return, expectancy, profit-factor, drawdown, exposure, and benchmark metrics with explicit formula, denominator, and edge-case conventions. Keep gross and net results distinct.
   - **M13.5.1 — Trade risk basis and metric conventions (complete):** persist each trade's positive exact-decimal initial structural risk amount from executed entry to structural stop, and document net-PnL classification, realized-R denominator, return/drawdown sampling, time-in-market exposure, benchmark availability, and edge cases. PR #112 merged; the trade ledger now preserves the risk denominator required for realized R.
   - **M13.5.2 — Performance metrics calculation engine (complete):** calculate exact-rational trade statistics, net/gross profit and loss, profit factor with explicit undefined status, expectancy, realized R, total/period returns, observed-equity drawdown, union time-in-market exposure, and optional strictly aligned benchmark comparison. Pure domain calculation only. PR #113 merged; GitHub Actions run #414 passed.
6. **M13.6 — Reproducible run records and provenance:** persist immutable strategy version, canonical parameters, dataset fingerprint, universe policy, execution/cost assumptions, engine/metric versions, trades, equity observations, warnings, missing-data report, and run status. Ensure deterministic reruns for identical inputs and versions.
   - **M13.6.1 — Run manifest and reproducibility input contracts (complete):** define a versioned run manifest, lifecycle timestamp/status rules, explicit missing-data and warning records, and a SHA-256 input fingerprint over canonical strategy parameters, dataset identity, scopes, evaluation range, universe policy, execution/portfolio/cost assumptions, and engine/metric versions. Runtime metadata and outputs are excluded from the input fingerprint. PR #114 merged; GitHub Actions run #419 passed.
   - **M13.6.2 — PostgreSQL run manifest persistence (complete):** add immutable `cip.backtest_runs` JSONB manifests and append-only lifecycle events, enforce legal queued → running → terminal transitions transactionally, reconstruct/validate manifest state on reads, and verify persistence/immutability with PostgreSQL integration tests. PR #115 merged; GitHub Actions run #424 passed.
   - **M13.6.3.1 — Backtest result storage schema (complete):** add immutable PostgreSQL tables for run result metadata, trade records, equity observations, carry records, rejected orders, and performance metrics. Keep high-volume trades/equity as indexed rows rather than embedding the complete output in the manifest. PR #116 merged; GitHub Actions check succeeded.
   - **M13.6.3.2 — Backtest result repository (complete):** persist successful simulation outputs and performance metrics atomically; bind output policies to the immutable run manifest; reject duplicate writes; reconstruct typed results and verify SHA-256 fingerprints on reads. PostgreSQL round-trip, duplicate-write, missing-result, and append-only integration coverage is included. PR #117 merged; the follow-up integration-test fix isolates expected trigger violations with savepoints.
7. **M13.7 — Backtest application and API integration:** connect validated run requests to the durable compute queue and computation worker; expose run lifecycle and persisted results without duplicating simulation logic in HTTP handlers. Follow the transaction and source-of-truth rules in `docs/architecture/backtest-application-orchestration.md`.
   - **M13.7.1 — Atomic run submission (complete):** add caller-owned transaction methods to the run-manifest and durable-job repositories; create the immutable queued manifest and matching `backtest.execute` queue job in one PostgreSQL transaction; enforce queue-capacity rollback and reference-only payloads. PostgreSQL integration coverage verifies both records commit together and queue rejection leaves no orphan run. PR #119 merged; post-merge GitHub Actions run #436 passed all checks.
   - **M13.7.2 — Dataset and strategy execution contracts (complete):** define a versioned canonical finalized-candle snapshot, exact-version strategy executor registry, and PostgreSQL resolver that verifies the manifest fingerprint before execution. Production pattern strategies remain M14 scope.
     - **M13.7.2.1 — Canonical dataset snapshot and strategy registry contracts (complete):** implement `market-candle-dataset-v1` canonical hashing, bounded snapshot validation, portfolio candle conversion, and exact ID/version executor registration/resolution. Deterministic unit tests cover order-independent fingerprints, content changes, incomplete/untrusted observations, duplicate registration, and unknown versions. PR #120 merged; GitHub Actions run #444 passed.
     - **M13.7.2.2 — PostgreSQL dataset resolver (complete):** resolve exact provider/instrument/timeframe/range observations, verify canonical instrument venue/market type, reject incomplete or untrusted candle sets, normalize exact decimal representations without float conversion, and compare the recomputed dataset fingerprint to the immutable manifest. PostgreSQL integration coverage verifies successful round-trip, source-data mutation mismatch, and scope identity rejection. PR #121 merged; GitHub Actions run #448 passed.
   - **M13.7.2.3 — Consistent dataset snapshot resolution (complete):** resolve all pooled dataset observations from one PostgreSQL MVCC snapshot so concurrent candle revisions cannot produce a mixed-time dataset fingerprint. PR #147 merged.
   - **M13.7.3 — Worker orchestration and atomic finalization (complete):** add a Go backtest job executor that coordinates input resolution, strategy signals, portfolio simulation, and metrics. Persist result rows, append the run terminal event, and complete/fail the queue job under a transaction-aware lease check. Include cancellation, retry, lease-loss, and crash-window tests. Do not mark a run succeeded before its result is durable.
     - **M13.7.3.1 — Transaction-aware successful finalization (complete):** add caller-owned transaction methods for result persistence, run lifecycle append, and queue completion under an active worker lease. Coordinate all three writes in one transaction with rollback on lease loss. PR #122 merged; GitHub Actions run #451 passed.
     - **M13.7.3.2 — Atomic failure and cancellation finalization (complete):** lease-checked transactional queue failure handling. Retryable failures with attempts remaining requeue the job while keeping the run lifecycle non-terminal; exhausted/permanent failures and requested cancellations append the matching terminal run event in the same transaction. PR #123 merged; GitHub Actions run #454 passed.
     - **M13.7.3.3 — Go backtest computation pipeline (complete):** load the running immutable manifest, resolve the exact strategy version and fingerprinted dataset, execute strategy signals, run the Go portfolio simulator, and calculate performance metrics. Persistence and queue dispatch remain separate boundaries. PR #124 merged; GitHub Actions run #457 passed.
     - **M13.7.3.4.1 — Lease-guarded run start transition (complete):** append the queued-to-running lifecycle event only while the claimed queue job has an active lease owned by the current worker. Run transition and lease verification share one transaction; expired or stale leases roll back the lifecycle write. PR #125 merged; GitHub Actions check `go` passed.
     - **M13.7.3.4.2 — Supervisor-managed lifecycle delegation (complete):** add managed job handler registration and delegate start, execution, success, failure/retry, and cancellation finalization while preserving supervisor-owned heartbeat/shutdown. Existing generic worker behavior remains intact. PR #126 merged; GitHub Actions run #464 passed.
     - **M13.7.3.4.3 — Concrete backtest managed handler (complete):** register `backtest.execute` in `apps/worker`; validate queue schema and reference-only payload; connect retry-safe lease-guarded start, Go execution pipeline, and atomic success/failure/cancellation finalizers with consistent queue-to-run lock ordering; permanently reject unknown backtest job types instead of routing them to Python. Handler tests and worker wiring are complete. The production strategy registry remains intentionally empty until M14. PR #127 merged; GitHub Actions run #480 passed.
     - **M13.7.3.5 — Resource-aware dataset execution bounds (complete):** default to 50,000 total candles per run, permit explicit worker override up to a hard ceiling of 500,000, enforce the limit during PostgreSQL resolution and canonical snapshot construction, and document one-job-per-worker behavior. This is an input-size bound, not a measured RAM guarantee. PR #128 merged. The resource bound is implemented; hardware performance remains unvalidated until M19 benchmarks.
   - **M13.7.4 — Backtest HTTP API:** add bounded DTOs and submit/status/result/cancel endpoints. Return `202 Accepted` for queued submission; handlers must not load candle histories or execute simulations.
     - **M13.7.4.1 — Submission and status API (complete):** add strict 1 MiB request decoding, server-computed input fingerprint, atomic manifest+queue submission, `202 Accepted` response, canonical run-ID validation, and lifecycle status read. No candle reads or simulation in handlers. PR #129 merged; GitHub Actions run #494 passed.
     - **M13.7.4.2 — Bounded result API (complete):** expose result summary/metrics/counts and keyset-paginated trades, equity, carry, and rejections. Page size defaults to 50 and is capped at 100; cursors are bound to run/ledger; HTTP handlers do not use the unbounded full-result read. PR #130 merged; GitHub Actions run #505 passed.
     - **M13.7.4.3 — Cooperative cancellation API (complete):** add `DELETE /api/v1/backtests/{run_id}`; queued cancellation commits the queue terminal state and `queued → cancelled` run event atomically without setting `started_at`; running cancellation persists a cooperative request and returns `202` until the worker acknowledges it; repeat DELETE also reconciles a queue cancellation finalized by lease recovery after worker loss. Handler and PostgreSQL integration coverage includes immediate queued cancellation, retry-window cancellation, idempotency, running request, worker acknowledgement, and lease-expiry reconciliation. PR #131 merged; GitHub Actions run #513 passed.
   - **M13.7.6 — Source-backed carry capability guard (complete):** enforce the currently implemented production scope as spot-long-only at submission and again in the worker. Reject non-spot scopes until funding observations are resolved from an explicit source, and reject spot shorting until borrow observations are resolved from an explicit source. Keep historical manifests readable; unsupported queued/legacy inputs fail closed before strategy or dataset execution. PR #149 merged; post-merge Go CI run #48986943756 passed.
   - **M13.7.5 — PostgreSQL end-to-end acceptance (complete):** exercise submission through the real PostgreSQL queue and actual worker supervisor/managed-handler path against deterministic finalized-candle fixtures. Verify immutable input and dataset fingerprints, duplicate run rejection, successful result persistence and SHA-256 digest reconstruction, retry-then-success with one running lifecycle event, permanent unknown-strategy failure without result persistence, and matching queue/run terminal states. The dedicated M13.7.4.3 PostgreSQL integration test covers cancellation acknowledgement and recovery; see `docs/domain/backtest-postgres-end-to-end-acceptance.md`. Production strategies remain M14 scope; this is infrastructure acceptance, not a strategy-performance test. PR #132 merged; GitHub Actions check passed.
8. **M13.8 — XLSX report export:** generate a versioned, actual Office Open XML workbook through Python openpyxl. The report is derived only from immutable persisted results; it must not rerun simulation or mutate a backtest. Use bounded keyset reads, incremental workbook writing, explicit row/byte limits, and durable artifact metadata with SHA-256 of final workbook bytes. Export is asynchronous so HTTP handlers remain bounded.
   - **M13.8.1 — Export architecture and lifecycle contract (complete):** PR #133 merged. Async job lifecycle, bounded reads, local artifact storage, idempotency, integrity verification, and final-byte checksum semantics are documented.
   - **M13.8.2 — Export metadata schema and domain contract (complete):** migration 000008 adds export metadata and append-only lifecycle events; `internal/backtest/export` defines and tests queued/running/available/failed metadata invariants. PR #134 merged; GitHub Actions Go check passed.
   - **M13.8.3 — Export repository and lifecycle orchestration (complete):** add PostgreSQL persistence for idempotent export identity, source-result eligibility, append-only lifecycle events, active-lease guarded start/publication, and atomic export-job submission. PR #135 merged; GitHub Actions passed. XLSX generation, worker registration, and HTTP endpoints remain subsequent increments.\n   - **M13.8.4 — Local artifact storage adapter (complete):** add an opaque-key filesystem store with bounded streaming writes, SHA-256 calculation, private file permissions, atomic no-overwrite publication, verified reads, and idempotent deletion. PR #136 merged; GitHub Actions passed.
   - **M13.8.5 — XLSX workbook generator (complete):** implement the versioned seven-sheet workbook using openpyxl write-only mode, bounded row counts, exact-decimal preservation policy, UTC timestamps, monthly returns derived from persisted equity observations, OOXML validation, and independent workbook reopen checks. PR #137 merged; GitHub Actions passed.
   - **M13.8.6.1 — Bounded persisted-result export reader (complete):** validate aggregate trade/equity row bounds before streaming persisted result ledgers through the existing keyset pagination API. Retain at most one page (maximum 100 rows), preserve stable ordering, propagate cancellation, and reject invalid JSON/cursor stalls. This avoids the full-result reconstruction API, which materializes the complete result in memory. PR #138 merged; a subsequent formatting correction is present on main.
   - **M13.8.6.2 — Dedicated Python XLSX streaming process (complete):** add a separate `cip-xlsx-export` NDJSON consumer with strict record ordering, 1 MiB line ceiling, 512 MiB aggregate input ceiling, 500,000-row bound, private temporary JSONL spooling, file-backed iterators, and write-only workbook generation. Keep workbook bytes out of the generic 8 MiB JSONL worker frame. PR #139 merged; GitHub Actions passed. Go-side process invocation, managed worker lifecycle, and artifact publication are tracked in M13.8.6.3 and M13.8.6.4 below.

   - **M13.8.6.3 — Go-side XLSX stream producer and process invocation (complete):** connect bounded persisted-result streaming to the dedicated Python XLSX process, with bounded process output and cancellation/error propagation. PR #140 merged.
   - **M13.8.6.4 — Managed XLSX export worker and atomic artifact publication (complete):** register the export job with the supervisor, validate reference-only payloads, generate the workbook from immutable persisted data, publish opaque-key artifacts, and atomically finalize export metadata with queue completion/retry/failure/cancellation. PR #141 merged.
   - **M13.8.6.5 — Export download API and integrity verification (complete):** expose a run-scoped download route that only serves available exports, verifies exact stored byte count and SHA-256 before response headers, and streams the verified file with safe XLSX headers. Tests cover unknown/unavailable/mismatched exports, integrity failures, method/identifier validation, and response metadata. PR #142 merged. Download authorization remains dependent on the future multi-user authentication model; the current single-user/local deployment has no authenticated principal.
   - **M13.8.6.6 — Export submission and status API (complete):** add `POST /api/v1/backtests/{run_id}/exports` and `GET /api/v1/backtests/{run_id}/exports/{export_id}` using the existing atomic submission service and PostgreSQL export repository. Strictly validate the export schema version, return `202 Accepted` for queued/running resources and `200 OK` when an idempotent repeat finds an already available artifact, scope status reads to the parent run, and never expose storage keys or filesystem paths. PR #143 merged; GitHub Actions passed.
   - **M13.8.6.7 — PostgreSQL end-to-end XLSX export-worker acceptance (complete):** extend the dedicated PostgreSQL acceptance path from a succeeded backtest through export submission, durable queue dispatch, the real managed export handler, the dedicated Python streaming process, local artifact publication, and atomic export/queue finalization. Verify the persisted SHA-256 and byte count, reopen the OOXML package, assert all seven worksheets, and confirm staging cleanup. CI run #586 passed formatting, Go tests, race detector, vet, frontend lint/typecheck/tests/build, and Python contract tests. PR #144 merged.
   - **M13.8.6.8 — Conservative artifact reconciliation contract (complete):** define read-only inventory classifications, bounded scanning, symlink handling, cancellation, and deletion-phase safety prerequisites. PR #145 merged.
   - **M13.8.6.9 — Read-only artifact inventory (complete):** add bounded keyset reads of available database references and a deliberate operator-invoked inventory command. Classify referenced artifacts, orphan candidates, missing references, stale temporary files, staging candidates, and ignored entries. The command must fail closed on incomplete scans and must never mutate files or metadata. PR #146 merged.
   - **M13.8.6 exit boundary:** M13 requires the read-only inventory and end-to-end export acceptance; destructive orphan cleanup and export retention are explicitly moved to M19 operational hardening. They are not blockers for closing the M13 backtesting/export capability.


**M13 acceptance — complete for the defined foundation scope:** the deterministic evaluator and portfolio engine, explicit trading/carry assumptions, exact metrics, immutable run/result persistence, consistent dataset snapshot, supported engine-version enforcement, bounded HTTP/worker lifecycle, cooperative cancellation/retry/lease handling, PostgreSQL end-to-end worker acceptance, asynchronous XLSX generation/download/integrity verification, and read-only artifact inventory are implemented and merged. PR #149 closes the last execution-safety gap; its post-merge Go CI run #48986943756 passed.

**Accepted limitations (not hidden completion claims):** production execution is spot-long-only until source-backed borrow/funding observations are integrated; the production strategy registry remains empty and concrete research strategies belong to M14; resource bounds are input limits rather than measured RAM guarantees, with 4 GB/8 GB benchmarking reserved for M19; export download authorization requires the future authenticated multi-user boundary. Therefore M13 completes the backtesting infrastructure, not strategy research, live trading, multi-user security, or production-scale performance certification.

### M14 — Strategy research

Implement explicit, versioned, reproducible trading strategies on top of the M13 backtest engine. This milestone is research-only; passing a backtest is not proof of future profitability. See `docs/architecture/strategy-research.md` for design principles, contracts, sequence, and acceptance gates.

1. **M14.1 — Strategy specification and catalog contracts (complete):** `internal/strategy` defines immutable versioned strategy metadata, typed parameter schemas/defaults/bounds, required-data finality/quality, execution semantics, strict parameter normalization with stable JSON and SHA-256 fingerprint, and an append-only exact-version in-memory catalog with defensive copies. Unit tests cover schema rejection, defaults, unknown/duplicate keys, numeric bounds, canonicalization, immutable catalog behavior, and exact-version lookup. PR #152 merged; GitHub Actions run #606 passed. No signals, persistence, HTTP endpoint, or production worker registration were added.
2. **M14.2 — Signal and structural-stop semantics (complete; PR #153 merged, Go CI run #612 passed):** `internal/strategy/signal.go` defines versioned resolver identity/registry, evidence-backed resolved stops, validated strategy signals, and an adapter to the M13 portfolio signal contract. Validation binds a confirmed M12 candidate to manifest scope/range, requires the confirmation candle to be finalized/valid, waits until its close before signal availability, enforces next-open execution timing, and rejects unsupported directions/scopes or invalid stop provenance. Resolver inputs intentionally exclude future candle high/low/close. Unit tests cover no-lookahead timing, finality, scope, exact resolver versions, and stop evidence. No concrete resolver algorithm or trading strategy is introduced in M14.2.
3. **M14.3 — First deterministic reference strategy (in progress):** PR #154 selected and specified `cip.pattern.inverse-head-shoulders@1`. The first executor implementation is in `internal/application/backtest/inverse_head_shoulders.go` and is registered by `apps/worker`; it fixes the M12 swing window at 2 left / 2 right, applies the five-swing geometry and neckline/invalidation rules, validates next-open execution through M14.2, and emits M13 portfolio signals with the right-shoulder low as evidence-backed stop. The immutable manifest fingerprints `strategy.implementation_id`, and the executor enforces the exact implementation identity. Unit tests now cover shoulder/head geometry, neckline interpolation, wick-only rejection, invalidation precedence, the exact 20-bar boundary, missing next candle, entry/stop rejection, gaps, provisional/suspect candles, fixed parameters, implementation identity, and deterministic output. `TestPostgresInverseHeadShouldersWorkerAcceptance` exercises the real PostgreSQL queue/worker and verifies the persisted next-open trade plus result fingerprint. GitHub Actions run `49077367305` passed Go tests (including the PostgreSQL worker acceptance), the race detector, `go vet`, frontend lint/type-check/API client tests/build, and Python contract tests. PR #155 merged to `main` (merge commit `5e0c55c9020356506a78866876508c4c2f6fb766c26da65f7a86187b78001a6a`). M14.3 is complete for its defined foundation scope. No profitability claim is implied.
4. **M14.4 — Bounded parameter experiments (M14.4.1 and M14.4.2 implemented; orchestration in progress):** see `docs/architecture/m14-4-bounded-experiment-contract.md`. **M14.4.1 (complete; PR #157 merged):** `internal/experiment` validates exact strategy/implementation identity, finite canonical parameter grids, deterministic Cartesian trial enumeration, normalized parameter and M13 input fingerprints, deterministic trial IDs, and hard trial/dataset/concurrency budgets. **M14.4.2 (complete; PR #158 merged; post-merge Go CI run #663 passed):** migration `000009_create_experiments` and `internal/platform/database/experiment_repository.go` persist immutable plan payloads, all bounded trial records, initial queued events, and append-only lifecycle/attempt events. Repository creation is transactional; duplicate experiment identity is rejected; trial retries append a new attempt rather than overwriting history. PostgreSQL acceptance tests use the disposable `CIP_TEST_DATABASE_URL` database. **M14.4.3.1 (complete; PR #159 merged; Go CI run #665 passed):** persist the base M13 reproducibility input inside the immutable plan and reconstruct each trial input from its normalized parameters with fingerprint verification. **M14.4.3.2 (complete; PR #160 merged; final-head Go CI run #668 and merge-commit run #669 passed):** migration `000010_create_experiment_submission_keys` and `ExperimentRepository.CreateIdempotent` atomically bind a caller idempotency key to an immutable plan, all trial rows, and initial queued events. Repeated same-key/same-fingerprint requests return the original experiment; same-key/different-fingerprint requests are rejected. **M14.4.3.3 (complete; PR #161 merged; Go CI run #678 passed):** `internal/application/experiment.SubmissionService` atomically resolves the idempotent experiment and enqueues one deterministic, reference-only `experiment.trial.execute` job per trial in the same PostgreSQL transaction. It reuses the global queue admission lock/limit; insufficient capacity rolls back the experiment, key, trials, and all sibling jobs. Retries dispatch from the persisted plan and return existing job IDs. **M14.4.4.1 (complete; PR #162 merged):** `TrialStartService` verifies the current queue lease, resolves the immutable plan and exact trial ID/ordinal, reconstructs the M13 input through `Plan.InputForTrial`, and atomically appends the trial running event, creates/binds the M13 run manifest, and starts its lifecycle. A retry reuses the existing running run only after checking its input fingerprint; a retry after an explicit trial failure creates a new M13 run and attempt event. PR #162 merged; final-head CI run #49091332409 passed. Post-merge CI run #49091580207 passed.

**M14.4.4.2–M14.4.4.4 (implemented):** transactional trial finalization, the managed handler, retry/permanent-failure/cancellation lifecycle, and fail-closed supervisor routing are implemented. **M14.4.5 acceptance and production registration are complete for the finite-grid scope (through PR #196):** PostgreSQL supervisor acceptance covers success, retry, permanent failure, and cancellation, and `apps/worker` registers the managed handler. Adaptive, random, Bayesian, and AI-generated search remain out of scope.

5. **M14.5 — Out-of-sample and walk-forward evaluation (in progress):** M14.5.1–M14.5.3 implement immutable chronological UTC splits, purge/embargo, sample-level leakage enforcement, signal/trade provenance, and trade-backed sample evidence. M14.5.4 implements validation-only selection, durable selection artifacts, frozen test-execution identity, and final-test lifecycle services. PostgreSQL supervisor acceptance covers success, retry, permanent failure, cancellation, and corrupted frozen-selection isolation (PRs #221–#226). PR #227 registers the dedicated final-test handler in `apps/worker` and verifies the managed-handler registry. PR #229 adds production-process shutdown and lease-reclaim acceptance against PostgreSQL, including reuse of the same frozen execution identity and M13 run. PR #230 adds an immutable final-test evidence manifest, SHA-256 verification, and atomic persistence alongside the M13 result, final-test lifecycle event, and queue completion. This increment adds a read-only API report over the verified evidence payload; it does not rerun M13 or recompute metrics. PR #231 exposes the verified evidence through a read-only API report without rerunning M13 or recomputing metrics. PR #232 adds the deterministic rolling/anchored schedule domain. M14.5.5.2 adds immutable PostgreSQL schedule/window persistence with canonical fingerprint verification and idempotent writes. Schedule-level reconciliation of every executable/skipped window is implemented in PR #241; the next increment adds PostgreSQL success/evidence acceptance and a read-only schedule report API. Cross-window performance comparison and downloadable XLSX reporting remain M14.6 work. Per-window selection isolation, execution/lifecycle integration, PostgreSQL retry/replay acceptance, and the read-only per-window evidence report API are implemented. Do not mark M14.5 complete until schedule-report acceptance and remaining reporting gates pass.
6. **M14.6 — Research comparison and reporting (in progress):** M14.6.1 defines the evidence-backed compatibility cohort and M14.6.2 derives deterministic descriptive metrics from immutable per-source observations (PRs #243–#244). M14.6.3.1 adds immutable PostgreSQL persistence for a complete, fingerprinted comparison artifact with idempotent writes and integrity-verified reads. The persistence adapter requires its caller to load source manifests, M13 results, and evidence through integrity-verifying repositories; client-supplied metrics are not authoritative. Read-only report API and downloadable XLSX comparison export remain subsequent increments. Reports must disclose sample sizes, availability, drawdown, exposure, benchmark context, and limitations; never rank solely by win rate or in-sample return.

**M14.4.5.1–M14.4.5.4 — PostgreSQL supervisor acceptance (implemented):** the finite-grid managed handler has end-to-end acceptance for multi-trial success, retry, permanent failure, and requested cancellation. The production worker registration was completed through PR #196. The tests verify queue/run/trial lifecycle consistency, immutable dataset fingerprints, result digests, and terminal-state behavior.


**M14 acceptance gate:** at least one fully specified versioned strategy must execute through the real worker and persist reproducible results; bounded experiments must preserve all attempts; out-of-sample/walk-forward evaluation must prevent leakage; reporting must disclose costs, samples, trials, date ranges, benchmarks, and limitations. Live execution, shorting, and derivatives remain outside this milestone.

### M14.5.4.5.5 — Production final-test worker registration (this increment)
- Construct the PostgreSQL-backed ManagedTestPartitionHandler from the same immutable execution repository, lifecycle services, and shared M13 execution pipeline used by acceptance.
- Register experiment.test_partition.execute in the production apps/worker managed-handler map. It must never fall through to the generic Python executor.
- Add a worker registration-map test that proves the final-test job type resolves to the dedicated handler and that all existing managed job registrations remain intact.
- Preserve supervisor-owned lease heartbeats, cancellation, retry, and shutdown behavior; do not add a separate polling loop or duplicate lifecycle service.
- **Exit:** the worker constructs the final-test handler successfully, the canonical job type is registered exactly once, and Go CI plus PostgreSQL final-test supervisor acceptance pass.

### M14.5.5 — Rolling walk-forward windows (in progress)
- **M14.5.5.1 — Deterministic schedule domain (this increment):** `BuildWalkForwardSchedule` supports fixed-length rolling windows and expanding anchored windows. Each window binds the dataset, strategy/parameter fingerprint, engine and metric versions, execution-cost fingerprint, ordered instrument/timeframe scopes, UTC range, split ratios, and purge/embargo policy. It reuses the chronological split and leakage-safe split builders, derives stable window/schedule SHA-256 identities, rejects overlapping test intervals, and records incomplete trailing windows explicitly. The schedule is a pure domain artifact only; it does not persist, select parameters, enqueue work, or execute M13.
- **M14.5.5.2 — Durable schedule persistence (this increment):** store the verified schedule and each complete window atomically in PostgreSQL, tied to its parent experiment and dataset fingerprint. Parent schedule and child window rows are append-only; identical stores are idempotent; reads rebuild and verify the schedule fingerprint and compare normalized window rows before returning it. This increment does not create lifecycle states or enqueue execution.
- Define whether selection is repeated per window and how prior windows may or may not inform later windows; never allow future windows to influence earlier decisions.
- Persist immutable schedules and window-level selection/test lifecycle records with stable identities and idempotent retries.
- PostgreSQL acceptance must cover boundary alignment, insufficient history, gaps, overlap rejection, retries, partial completion, and deterministic replay.
- **Exit:** a complete rolling evaluation can be replayed from immutable inputs and reports every window, skipped window, selected configuration, and untouched test result.

### M14.5.5.7 — PostgreSQL reconciliation acceptance and schedule report API (this increment)

One PR must close the remaining M14.5.5.6 PostgreSQL acceptance gap and expose the reconciled schedule read model:
- Add PostgreSQL integration acceptance that persists a canonical schedule, per-window selection, immutable execution identity, a valid queued → running → succeeded lifecycle, and a matching immutable evidence manifest; assert the persisted reconciliation returns exactly one `succeeded` window with the matching result fingerprint.
- Keep the existing corruption checks and prove corrupted evidence still fails closed after the successful reconciliation assertion.
- Expose `GET /api/v1/experiments/{experiment_id}/walk-forward-schedules/{schedule_fingerprint}/report` as a read-only endpoint backed by the PostgreSQL reconciliation repository. Return canonical window ordering, explicit states/counts, skipped reasons, and integrity details; do not recalculate M13 metrics.
- Validate canonical UUID/fingerprint, reject non-GET methods and unexpected query parameters, use `private, no-store` caching, and map missing schedule, integrity failure, and unavailable storage to stable API errors.
- Add handler, dispatcher, production wiring, and PostgreSQL integration tests. The API must consume `ReconcilePersistedWalkForwardSchedule`; no second reconciliation implementation is allowed.
- Explicitly document that independent immutable repository reads are not a global repeatable-read snapshot; do not claim atomic snapshot semantics.

**Exit:** PostgreSQL success/evidence reconciliation acceptance passes, the read-only endpoint returns the same verified domain read model, and all configured CI checks pass. Cross-window performance aggregation, pooled ranking, and XLSX remain outside this increment and belong to M14.6.

### M14.6 — Research comparison and reporting (in progress)

#### M14.6.1 — Evidence-backed comparison cohort identity (this increment)

Implemented in PR #243:
- Define a versioned, deterministic comparison cohort envelope for two or more immutable run/evidence references.
- Require a shared compatibility identity covering exact strategy ID/version, implementation, dataset snapshot, scope, universe policy, execution assumptions, cost policy, portfolio policy, engine version, and metric policy.
- Keep strategy parameter values and evaluation range outside the shared identity so distinct parameter trials and walk-forward windows can be compared, while requiring the same underlying dataset and execution semantics.
- Bind each source to the exact cohort compatibility-identity fingerprint and require valid input, result, and immutable evidence SHA-256 fingerprints; reject missing evidence, duplicate source IDs, malformed digests, and undersized cohorts.
- Canonically order sources and fingerprint the cohort deterministically. This is a domain contract only: it does not calculate metrics, rank strategies, persist reports, or generate XLSX.

**Exit:** incompatible source identities cannot enter one cohort; identical source sets produce the same cohort fingerprint regardless of input order; unit tests and full CI pass.

#### M14.6.2 — Evidence-derived comparison metrics (in progress)

- Build a deterministic, versioned comparison-metrics domain report from per-source M13 performance metrics admitted by M14.6.1; application adapters must load result/evidence records through integrity-verifying repositories before invoking it.
- Bind every metric observation to the exact cohort source ID and input/result/evidence fingerprints; reject missing, extra, duplicate, or mismatched source records and incompatible metric policies.
- Preserve explicit available, unavailable, and undefined states. An unavailable/undefined value must never be coerced to zero or included in numeric summaries.
- Provide per-source observations and descriptive mean, median, minimum, maximum, and availability counts for net return, trade count, expectancy, profit factor, drawdown, exposure, benchmark/excess return, and average realized R.
- Treat summaries as distributions of source observations only: do not pool equity curves, compound overlapping windows, combine trade counts into a synthetic portfolio, rank strategies, or make profitability claims.
- Define metric formula/version and exact decimal rounding semantics; retain source count and availability coverage in every series.

**Exit:** identical cohort+source metric inputs reproduce the same report; source/evidence mismatch and invalid availability/value combinations fail closed; unavailable/undefined observations remain excluded from numeric summaries; unit tests and full CI pass.

#### M14.6.3 — Durable comparison report and API (implemented; PRs #245–#247)

- M14.6.3.1 persists a versioned, immutable comparison artifact in PostgreSQL with canonical JSONB SHA-256, normalized metadata checks, idempotent writes, and integrity-verified reads.
- M14.6.3.2 exposes a read-only JSON report endpoint backed exclusively by the verified artifact repository.
- M14.6.3.3 exports the persisted report as a bounded XLSX workbook (Summary, Cohort, Metrics, Observations) without rerunning M13, recomputing metrics, or introducing a second queue/storage lifecycle.
- Export preserves decimal values as text and uses inline strings to avoid spreadsheet precision loss and formula injection.

**Exit:** persistence, read API, and XLSX export are implemented; source assembly from verified M13/M14 repositories is tracked separately in M14.6.4.

#### M14.6.4 — Verified comparison source assembly (implemented; PR #249)

- Accept only an experiment ID plus immutable evidence references (final-test execution IDs or walk-forward window-test execution IDs); clients cannot submit metrics, compatibility identities, or fingerprints.
- Resolve each evidence record through its integrity-verifying repository, then resolve the linked M13 run manifest and result through integrity-verifying repositories.
- Require evidence experiment/run association, evidence input fingerprint = immutable run input fingerprint, evidence result fingerprint = integrity-verified M13 result fingerprint, and successful M13 lifecycle status.
- Derive comparison identity exclusively from immutable manifest inputs: strategy/implementation, dataset, canonicalized scopes, universe policy, execution, costs, portfolio, engine, and metric policy.
- Build the cohort and descriptive metrics from verified source records, then persist through the immutable/idempotent report repository. Replays of identical source sets converge on the same artifact.
- `POST /api/v1/experiments/{experiment_id}/comparisons/assemble` supports final-test and walk-forward window-test evidence and accepts references only. It delegates verification to the application service.
- PostgreSQL acceptance verifies successful two-source assembly, integrity-verified report retrieval, idempotent replay, missing/corrupt evidence, input/result fingerprint mismatch, and incompatible source identity. Unit tests additionally cover walk-forward source assembly and foreign-experiment evidence.
- No M13 rerun, pooled equity curve, automatic ranking, profitability claim, or live execution is introduced.

**Exit: passed.** No caller-controlled metrics or identity data enter the artifact; evidence-to-run-to-result links are verified; PostgreSQL negative and positive paths pass; full CI passed on run [#1190](https://github.com/Fatih918/crypto-tools/actions/runs/52119225197).
## Phase C — Product completion

### M15 — Advanced validation
**Status: in progress; M14.5/M14.6 research gates are complete.** This milestone determines whether selected strategies remain robust outside the exact tuning sample. It must not reuse the final test set to choose parameters.

#### M15.1 — Validation protocol and immutable evaluation manifests
**Status: complete.** Protocol identity, immutable persistence, atomic reference-only dispatch, lease-bound M13 execution, and strict public submission API are merged (PRs #250–#254).

#### M15.2 — Sensitivity and parameter stability
**Status: complete for the defined one-factor sensitivity and stability-report scope.** Bounded pairwise interaction design, candidate execution, evidence-derived stability classification, immutable evidence/report persistence, and read-only report API are merged (PRs #255–#262). Pairwise interaction execution is not included in this completion claim.

#### M15.3 — Regime and market-condition analysis
**Status: complete after M15.3.4 (this PR) passes CI.**
- **M15.3.1 — Deterministic market-regime domain (merged PR #263):** define a versioned policy and pure classifier for trailing trend, candle-range volatility, and quote-volume liquidity. Use exact decimal inputs, fixed contiguous bar intervals, UTC evaluation timestamps, and only observations available at or before evaluation time. Insufficient samples produce explicit unknown labels and no derived metrics.
- **M15.3.2 — Integrity-backed market-data resolution (merged PR #264):** resolve one bounded, provider/instrument/timeframe-scoped persisted candle window; request final candles only; require exact contiguous coverage, valid quality, and quote-volume evidence; fingerprint the exact selected candle payload and bind the resulting classification to that dataset identity.
- **M15.3.3 — Immutable regime artifact persistence (merged PR #265):** bind provider/instrument/timeframe, evaluation time, policy and dataset fingerprints, and the complete classification into a versioned artifact. Persist normalized identity plus canonical JSONB and SHA-256 digest; exact replay is idempotent, conflicting data for the same policy/evaluation identity is rejected, and reads verify digest, domain fingerprints, and normalized columns.
- **M15.3.4 — Regime performance segmentation, coverage, and read-only report (this PR):** attribute each completed trade to the latest matching artifact evaluated no later than trade entry; reject stale artifacts beyond one policy bar interval; report trend, volatility, and liquidity segments with sample count, date coverage, trade-level PnL/realized-R aggregates, and explicit data-quality status. Coverage reports classified, insufficient-evidence, stale, and missing-artifact counts. The read-only endpoint derives output only from integrity-verified M13 results and immutable regime artifacts.
- **Exit:** every segment carries its classification definition, sample count, date coverage, and evidence quality. The report identifies missing/stale evidence and documents that descriptive segmentation does not establish causality or statistical significance.

#### M15.4 — Bias and robustness diagnostics
**Status: implemented in this PR; complete only after final-head CI passes.**
- **M15.4.1 — Fail-closed bias and robustness domain:** versioned policy and deterministic diagnostics for trade feature availability/look-ahead, point-in-time universe and delisted-history coverage, complete trial accounting and isolated evaluation windows, overlapping trade samples, adverse execution/cost scenarios, and conservative ambiguous-OHLC handling.
- The report is promotion-eligible only when every required diagnostic passes. Missing evidence is incomplete; contradictory evidence fails. The application layer must resolve every evidence reference through authoritative integrity-verifying repositories before calling the domain.
- **Exit:** negative fixtures prove invalid or incomplete evidence cannot be marked promotion-eligible. This domain increment does not add persistence/API; M15.5 owns the reproducible report and promotion workflow.

#### M15.5 — Validation report and promotion gate
**Status: in progress.** M15.5.1 implements immutable validation-report assembly and a fail-closed promotion decision; it does not yet satisfy the complete M15.5 exit.
- **M15.5.1 — Evidence-linked validation report (implemented in PR #268):** assemble the immutable validation protocol, every declared evaluation manifest, all submission attempts, immutable M13 run bindings, integrity-verified M13 result metrics, benchmark availability, limitations, and objective checks. Persist an append-only JSONB artifact with SHA-256 verification and expose POST assembly / GET integrity-verified read endpoints.
- Default gate requires all protocol evaluations succeeded, minimum 30 final-test trades, maximum drawdown at most 20%, excess return at least 0%, benchmark availability, persisted M15.4 diagnostics, and persisted uncertainty evidence. These are versioned defaults requiring review, not universal promotion advice.
- **M15.5.2 — Verified final-test uncertainty evidence (implemented in PR #269):** deterministic moving-block bootstrap over net realized R, persisted only from the protocol-declared final-test manifest, accepted attempt, immutable run binding, succeeded M13 run, and integrity-verified result. Append-only JSONB artifact with digest; reads rebuild from authoritative sources. Validation-report assembly and reads independently resolve the persisted uncertainty artifact.
- **M15.5.2 — Immutable execution-stress evidence (implemented in PR #270):** deterministic baseline/stress selection plan, derived evidence artifact, append-only PostgreSQL persistence with normalized run references and JSONB digest, idempotent replay/conflict checks, and application-layer source re-resolution from immutable M13 manifests and integrity-verifying results. Baseline is derived only from the protocol-declared final-test run binding.
- **M15.5.2 continuation — Final-test robustness report integration (merged in PR #271):** assemble the M15.4 report from the protocol final-test M13 run and verified stress artifact; bind report to the exact stress artifact fingerprint; validate report-to-final-test identity; persist/read through the existing immutable validation report; missing universe/trial evidence is represented as incomplete, not fabricated or silently treated as a pass.
- **Remaining fail-closed limitation:** point-in-time universe history and a complete research-wide trial ledger are not yet resolved from authoritative persisted sources. The current instrument registry cannot prove historical delisted membership. Stress evidence is only attached when exactly one immutable plan exists for the final-test baseline. Promotion remains blocked while universe or multiple-testing checks are incomplete.
- **M15.5.3.1 — Source-bound base trial ledger (implemented in PR #272; final-head CI required):** derive base candidate counts and outcomes only from the integrity-verified M14 selection artifact. Bind the ledger fingerprint to the validation protocol, selection metric, every immutable base-trial lifecycle event/attempt, candidate outcomes, and inventories of sensitivity and walk-forward source families. Missing selection artifacts never create inferred candidate counts.
- **M15.5.3 continuation — Remaining research families (not complete):** reconcile sensitivity candidate plans and execution attempts, walk-forward schedules and every execution event, and persist the currently domain-only parameter-interaction plans/lifecycle. Until each source family is integrity-verified and reconciled, it is explicitly missing from the ledger and the data-snooping gate remains incomplete.
- **M15.5.3.2.3 — Walk-forward window lineage reconciliation (implemented in this PR):** rebuild every scheduled window from integrity-verified schedule artifacts; bind selections and immutable execution manifests; validate the complete append-only execution event chain against M13 run states; and require integrity-verified M13 result/evidence manifests for successful windows. Windows without selections, executions, or lifecycle events remain in the denominator as unresolved. Cancellation is retained as unresolved for the aggregate completeness gate rather than silently counted as a successful or ordinary failed trial. PostgreSQL acceptance covers persisted schedule inventory and unselected-window denominator preservation; domain tests cover retry, success, permanent failure, cancellation, deterministic reconstruction, and invalid fingerprints. This increment exposes a family-specific lineage artifact; it does not yet assemble the all-family canonical research ledger.

- **M15.5.3.2.4 — Immutable parameter-interaction plan persistence (implemented in this PR):** persist the bounded interaction envelope, canonical declared parameter pairs, and every generated candidate as append-only PostgreSQL artifacts. The repository reloads the immutable parent experiment, the sole canonical selection artifact, and the exact persisted sensitivity source; validates the interaction plan by deterministic domain reconstruction; and writes envelope plus normalized pair/candidate rows atomically. Reads verify JSONB SHA-256, normalized columns, row counts/order, and canonical reconstruction. Exact replay is idempotent; candidate-row corruption is detected on read and replay. This is persistence only: it does not dispatch or execute interaction candidates, and the all-family ledger remains incomplete.
- **M15.5.3 continuation — Universe and benchmark provenance (not complete):** no historical point-in-time instrument membership/delisted-history source currently exists. The current instrument registry cannot prove past membership. Benchmark provenance must also be tied to an immutable data/run source rather than an availability flag.
- **Exit:** one deterministic ledger reconciles every candidate and attempt across all research families, including failed/cancelled attempts, plus immutable point-in-time universe and benchmark evidence. PostgreSQL acceptance proves source integrity and lifecycle reconciliation; promotion remains impossible when required evidence is missing, failed, ambiguous, or inconsistent.

### M16 — Paper trading
**Status: planned.** Paper trading is the first execution-like workflow; it is not live trading.

#### M16.1 — Paper account and ledger
- Define isolated paper accounts, cash balances, asset balances, account currency, and immutable ledger entries.
- Define idempotent ledger posting and reconciliation invariants.
- Exit: double-entry or explicitly balanced ledger invariants are covered by property and PostgreSQL tests.

#### M16.2 — Order and fill lifecycle
- Define order states, client idempotency, partial fills, cancellation, rejection, expiry, and deterministic simulated fill rules.
- Bind fills to a versioned market-data/execution model; never imply exchange execution.
- Exit: replaying the same market events cannot duplicate fills or ledger postings.

#### M16.3 — Portfolio, risk, and position accounting
- Track positions, average cost, realized/unrealized P&L, fees, exposure, and risk limits.
- Reconcile positions against the immutable fill and ledger history.
- Exit: invariant tests cover partial fills, fees, reversals, gaps, and restart recovery.

#### M16.4 — Strategy-to-paper signal bridge
- Consume only explicitly approved strategy versions and validated signals.
- Require account-level risk limits, kill switch, stale-data protection, and auditable configuration.
- Exit: a strategy cannot create an order when data, risk, or account state is invalid.

#### M16.5 — Paper operations and acceptance
- Add paper portfolio APIs/UI, activity history, reconciliation reports, and operational alerts.
- Exit: end-to-end acceptance covers restart, duplicate delivery, cancellation, stale market data, and ledger reconciliation.

### M17 — Analytics and visualization
**Status: planned; build on persisted domain results rather than frontend-only calculations.**

#### M17.1 — Research result API contracts
- Define paginated/filterable contracts for experiments, trials, runs, trades, equity curves, evidence, and reports.
- Enforce authorization boundaries and bounded query/result sizes.
- Exit: API contract tests cover pagination, filtering, invalid identifiers, and large-result limits.

#### M17.2 — Strategy and experiment comparison
- Compare net return, drawdown, expectancy, profit factor, exposure, trade count, costs, and benchmark context.
- Preserve incomparable/missing metrics as unavailable; do not coerce them to zero.
- Exit: comparison tests reject mismatched datasets, ranges, assumptions, and metric versions unless explicitly normalized.

#### M17.3 — Time-series and trade visualization
- Add equity/drawdown curves, benchmark overlays, trade markers, exposure, and regime annotations.
- Use server-side aggregation or bounded windows for large histories.
- Exit: visualized values reconcile to canonical persisted results.

#### M17.4 — Research workspace and report library
- Provide searchable experiment/run history, reproducibility metadata, warnings, and downloadable XLSX reports.
- Exit: users can trace every chart/table to its source run and immutable assumptions.

#### M17.5 — Frontend workflow acceptance
- Cover loading, empty, partial, failed, stale, and permission-denied states.
- Exit: browser-level acceptance exercises the complete research-to-report workflow against the real API contract.

### M18 — Hybrid distribution and deployment
**Status: planned; web-first, desktop later.**

#### M18.1 — Deployment profiles and configuration
- Define local single-user, remote API, and optional worker deployment profiles.
- Specify configuration precedence, secrets injection, data directories, ports, and safe defaults.
- Exit: deployment profiles are reproducible and contain no hard-coded credentials.

#### M18.2 — API and worker service lifecycle
- Define process supervision, health/readiness, graceful shutdown, worker draining, and lease recovery for each profile.
- Exit: integration tests prove shutdown/restart does not lose or duplicate durable work.

#### M18.3 — Desktop packaging
- Select the Windows desktop framework only after web workflows stabilize.
- Package the desktop client as a distribution shell over the same Go API; no duplicated domain logic.
- Define installer, upgrades, uninstall, logs, local data path, and backup/restore behavior.
- Exit: clean-install, upgrade, rollback, and uninstall acceptance pass on supported Windows versions.

#### M18.4 — Web/desktop compatibility
- Version API contracts and define compatibility policy for client/server upgrades.
- Exit: supported version skew is tested; unsupported clients fail with actionable diagnostics.

#### M18.5 — Optional remote deployment
- Document TLS, network exposure, reverse proxy, remote worker trust, and data ownership.
- Keep cloud/remote capabilities optional for local-first operation.
- Exit: security and connectivity acceptance passes without weakening local defaults.

### M19 — System hardening
**Status: planned; release gate after core product workflows.**

#### M19.1 — Security baseline
- Authentication, authorization/RBAC, session lifecycle, CSRF/CORS policy, rate limits, and audit events.
- Secret storage/injection, rotation, redaction, and least-privilege database roles.
- Threat model for API, worker subprocesses, uploads/exports, and remote deployment.
- Exit: security tests and documented threat-model mitigations pass.

#### M19.2 — Data quality and provenance operations
- Detect missing, duplicate, out-of-order, stale, and revised candles; define provider disagreement policy.
- Persist data-quality warnings and source provenance through scanner, backtest, experiment, and report outputs.
- Exit: corrupted and incomplete datasets fail closed or are visibly qualified.

#### M19.3 — Reproducibility and artifact retention
- Fingerprint engine, strategy, dataset, metric, provider snapshot, configuration, and report schema versions.
- Define retention, archival, deletion, and export integrity policies.
- Exit: a historical result can be independently verified from retained inputs or clearly marked non-reproducible.

#### M19.4 — Resource and performance budgets
- Benchmark API, ingestion, scanner, backtest, experiment workers, and PostgreSQL under bounded concurrency.
- Measure peak RAM, CPU, wall time, database load, queue latency, and API responsiveness on representative 4 GB and 8 GB machines.
- Define configurable concurrency, backpressure, cancellation, and result-size budgets.
- Exit: publish measured hardware requirements only after repeatable benchmark evidence.

#### M19.5 — Backup, restore, and disaster recovery
- Define PostgreSQL backup cadence, retention, encryption, restore verification, and recovery objectives.
- Include migration rollback/forward-fix policy and recovery drills.
- Exit: restore drill verifies schema, data integrity, queue state, and artifact references.

#### M19.6 — Observability and operational readiness
- Standardize structured logs, bounded-cardinality metrics, traces/correlation, alert thresholds, and runbooks.
- Add operational views for queue saturation, stale leases, failed outbox tasks, and provider health.
- Exit: incident simulations are diagnosable from telemetry and documented recovery procedures.

#### M19.7 — Release and compatibility gate
- Define versioning, migration compatibility, release notes, rollback strategy, dependency updates, and vulnerability response.
- Exit: release checklist and automated CI gates cover supported deployment profiles.

## Cross-cutting workstreams
These are mandatory across milestones, not deferred until M19:
- **Security and privacy:** authentication/authorization before exposing multi-user or remote workflows; least privilege and secret redaction from the first production-facing endpoint.
- **Data quality:** candle completeness, finality, duplicate handling, provider provenance, and revision policy must be visible to every downstream research artifact.
- **Reproducibility:** persist immutable fingerprints for code/engine, strategy, data, assumptions, metrics, and report schema.
- **Resource governance:** hard bounds for request size, dataset size, trial count, worker concurrency, memory-intensive operations, and queue admission.
- **Operational recovery:** migrations, backups, restore drills, graceful shutdown, leases, and outbox recovery need explicit acceptance tests.
- **Product/API alignment:** every user-facing feature needs an API contract, error/empty/loading states, authorization, and end-to-end acceptance.

## Scope control
- M1 is documentation and repository policy, not implementation of all future modules.
- Do not introduce microservices, Kafka, Kubernetes, or Redis without measured need.
- Do not implement live trading before paper-trading and risk controls are validated.
- Do not select a desktop framework or build a second backend before the desktop milestone.
- Excel export is a required M13 capability and its contract is defined during M1.


**M14.4.5.3 — Permanent failure and requested cancellation PostgreSQL acceptance (complete):** real worker-supervisor acceptance verifies non-retryable failure is terminal after one claim and that requested cancellation propagates cooperatively, with queue, M13 run, and experiment trial ending in matching terminal states. Together with M14.4.5.1 success and M14.4.5.2 retry, the PostgreSQL lifecycle acceptance matrix is complete.
**M14.4.6 — Production worker registration (implemented in this PR):** `apps/worker` constructs the PostgreSQL-backed experiment managed handler through the shared `NewPostgresManagedHandler` factory and registers `experiment.trial.execute` with the existing worker supervisor. All three lifecycle acceptance tests use the same factory and real supervisor; the existing M13 execution pipeline remains the only strategy/simulation execution path. GitHub Actions must pass before this increment is accepted.


**M14.5.1 — Chronological dataset split contract (implemented in PR):** `internal/experiment/split.go` creates deterministic, dataset-fingerprint-bound train/validation/test ranges. Ratios are configurable in basis points (default 70/15/15), all boundaries align to the least common multiple of declared timeframe intervals, and each partition records expected candle counts per scope. Ranges are contiguous and half-open; rounding remainder is assigned to test. This is a pure domain contract only. It does not verify persisted candle rows, apply purge/embargo, execute OOS runs, or implement walk-forward windows. Do not call these splits leakage-safe until the subsequent purge/embargo work is applied.


### M14.5.3.4 — Strategy signal feature provenance

Add feature-window start/end and feature availability to emitted strategy signals. The reference inverse-head-and-shoulders executor derives the interval from the first swing's left-side context through breakout close. This is a prerequisite for authoritative sample-window construction; OOS gating remains incomplete until outcomes are also bound and sample-window validation is mandatory in the evaluation workflow.


### M14.5.3.5 — Signal-to-trade provenance

Persist candidate identity, feature interval, and availability on each realized portfolio trade, and retain the dataset fingerprint on the simulation result. This enables deterministic trade-backed sample-window construction. Rejected signals do not have realized trade outcomes and are not silently converted into samples; coverage for non-executed candidates remains an explicit follow-up decision.


### M14.5.3.6 — Derive trade-backed sample windows

Implemented in `internal/experiment/sample_window_validation.go`: `BuildTradeSampleWindows` binds realized trade records to candidate feature provenance and outcome intervals, verifies immutable dataset identity, assigns partitions by source ranges, and fails closed on missing/duplicate candidate provenance or timestamps outside the split. Purge/embargo samples remain present for explicit rejection by `ValidateSampleWindows`; they are not silently discarded. PostgreSQL is not required for this pure domain transformation. OOS selection is still not allowed to claim leakage safety until sample validation becomes a mandatory execution gate. Non-executed signals remain outside this realized-trade-only label set.


### M14.5.4.1 — Chronological parameter selection contract

Defined in `docs/architecture/m14-5-4-parameter-selection-contract.md`. Candidate configurations must have separate training and validation M13 results with identical normalized parameters, strategy/implementation identity, immutable dataset/split identity, engine/metric versions, and execution-cost assumptions. Both partitions require trade-backed sample construction and mandatory sample-window validation; rejected windows remain visible and minimum accepted sample counts are policy-declared. An immutable versioned policy defines the primary validation metric, eligibility constraints, deterministic tie-breaks, and treatment of every terminal trial. Failed/cancelled trials remain disclosed and cannot be silently dropped. The test partition is forbidden from eligibility, ranking, tie-breaking, or policy tuning; it can be evaluated only after one selection artifact is frozen. This increment is architecture-only: no selection code, persistence, or worker execution is added.


### M14.5.4.2 — Deterministic selection domain

Implemented in `internal/experiment/selection.go` (PR #179), with rejected-provenance hardening and this validation reconciliation. Policies declare a supported primary metric, maximize/minimize direction, minimum accepted train/validation samples, and optional drawdown/exposure limits. Every plan trial must appear exactly once with a terminal outcome. The selection boundary verifies deterministic trial IDs, normalized parameter bytes and fingerprints, resource limits, reconstructed M13 inputs, and the immutable plan fingerprint. Partition evidence binds the exact usable range, dataset/strategy/implementation/execution identity, result/input fingerprints, and sample-validation artifact. Sample artifacts are checked for schema, all three partition counts, non-negative/non-duplicate counts, exact partition isolation, unique sample IDs, rejection reasons, temporal validity, and count reconciliation. M13 trade count must equal accepted plus rejected trade-backed samples; any rejected sample makes the candidate ineligible because aggregate metrics cannot isolate accepted-only outcomes. Metric availability/status and decimal values are validated before use. Failed/cancelled trials cannot carry partition results; successful trials cannot carry failure reasons. Deterministic validation-only ranking uses exact rational comparison and lexical trial-ID tie-breaking. Selection result schema v2 fingerprints an explicit no-selection reason when no candidate qualifies. No persistence, worker execution, API, or final test evaluation is added.

Implemented in `internal/experiment/selection.go` (PR #179), with the rejected-provenance eligibility hardening in this follow-up. Versioned policies declare one supported primary metric, maximize/minimize direction, minimum accepted train/validation sample counts, and optional maximum validation drawdown/exposure. Every M14.4 plan trial must appear exactly once with a terminal succeeded/failed/cancelled outcome; missing, duplicate, unknown, or non-terminal trials fail closed. Successful trials require separate train and validation evidence whose run-input fingerprints are recomputed from the exact normalized plan parameters and leakage-safe usable ranges. Evidence binds dataset, strategy/implementation, execution assumptions, engine/performance versions, result identity, and a fingerprinted `SampleWindowValidation` artifact. Accepted windows are revalidated against the split; rejected windows and counts remain in the audit decision. Because M13 aggregate metrics cannot isolate accepted-only outcomes, any rejected sample makes the candidate ineligible; each partition's M13 trade count must reconcile exactly with its accepted plus rejected trade-backed samples. Only the declared validation metric ranks eligible candidates, using exact rational decimal comparison and stable lexical trial-ID tie-breaking. All candidates remain in the result, including explicit no-selection outcomes. The selection artifact binds plan, dataset, source/leakage split, policy, candidate set, and deterministic decisions. No persistence, worker execution, API, or final test evaluation is added.


### M14.5.4.3 — Partition-specific trial execution inputs

Implemented in `internal/experiment/partition_trial_input.go`. `BuildPartitionTrialInputs` reconstructs every exact normalized M14.4 trial input, derives one input for each leakage-safe train and validation usable range, validates M13 input and resource bounds, and fingerprints every derived input. It verifies dataset/split identity and partition candle-count reconciliation. Output ordering is deterministic: all train inputs by trial ordinal, followed by all validation inputs. The API deliberately never constructs a test-partition input and does not mutate the immutable plan. Tests verify exact trial identity/parameters, unchanged execution assumptions, deterministic partition ranges, fingerprint parity, dataset mismatch rejection, and invalid candle-count rejection. No execution or persistence is added.


### M14.5.4.4 — Durable selection evidence

Implemented in `internal/experiment/selection_artifact.go`, `internal/platform/database/experiment_selection_repository.go`, and `internal/application/experiment/selection_artifact.go`. The service rebuilds the deterministic selection from complete train/validation evidence and stores a compact immutable artifact. It retains every candidate outcome and binds the plan, dataset, source/leakage-safe split, policy, candidate-set, selection, M13 run/result/input, and sample-validation fingerprints. Raw M13 result payloads and sample windows are not duplicated; canonical source records remain authoritative. PostgreSQL verifies the artifact against the persisted experiment plan and every referenced successful M13 run/result, enforces append-only storage, and supports idempotent identical writes plus integrity-checked retrieval. Multiple distinct artifacts remain as append-only history; final-test evaluation must reference one exact frozen artifact fingerprint. Integration tests cover migration, persistence, idempotency, retrieval, missing records, tampering, and mutation rejection. No train/validation worker execution or test-partition execution is added in this increment.

### M14.5.4.5 — PostgreSQL execution acceptance

In progress.

- **M14.5.4.5.1 — Partition-scoped execution identity:** implemented as a domain contract. One immutable candidate trial now derives separate deterministic train and validation execution identities and M13 inputs from the leakage-safe usable ranges. Each identity binds the plan, trial, dataset, split, partition, and exact M13 input fingerprint. The test partition is explicitly rejected as an execution target in this selection stage.
- **M14.5.4.5.2 — Durable partition orchestration:** in progress. Immutable train/validation identities and split snapshots are persisted and rebuilt against the immutable plan. PR #189 adds migration `000013_create_experiment_partition_execution_events`, an append-only per-execution event ledger, an initial `queued` event created atomically with the partition identity, and caller-transaction methods to append/read lifecycle events. The reference-only queue envelope is defined in `internal/application/experiment/partition_job.go` (PR #188). The partition start service in `internal/application/experiment/partition_start.go` (stacked PR #190) reconstructs the exact partition-scoped M13 input under the active queue lease, validates engine/carry support, creates and binds a dedicated M13 run, and reuses the same run on lease retry. The partition finalization service (stacked PR #191) atomically persists successful M13 results and matching queue/run/partition success states; retryable failures retain the same running attempt/run, while exhausted/permanent failures and cancellations terminate all three ledgers consistently. Lock order is queue → partition execution → M13 run. PR #192 adds `ManagedPartitionHandler`: it validates the reference-only queue envelope, starts the persisted train/validation partition under its lease, executes only the bound M13 run through the shared `ExecutionPipeline`, and delegates terminal accounting to the partition finalizer. The handler is not registered and jobs are not dispatched yet. PR #193 adds `PartitionDispatchService.DispatchAll`: it reloads the persisted immutable plan, derives only train/validation identities for every trial, stores each identity and initial queued event, and enqueues reference-only jobs in the same transaction. Deterministic idempotency keys are checked against the exact queue payload, and capacity failure rolls back the full dispatch. PR #194 adds PostgreSQL-backed worker acceptance for both partitions through the real supervisor, managed partition handler, and M13 execution pipeline; it verifies idempotent dispatch, terminal queue/partition/M13 success, exact leakage-safe input ranges, and absence of test-partition execution. PR #195 adds PostgreSQL-backed retry, permanent-failure, and cancellation acceptance. It verifies retries resume the same M13 run, permanent failure terminates queue/partition/M13 state consistently, and durable cancellation terminates all three ledgers. PR #196 registers `PartitionExecuteJobType` with `ManagedPartitionHandler` in `apps/worker`; the supervisor routes these jobs through the partition lifecycle and never the generic Python executor. The partition dispatch service is still not exposed through an API or called by a production producer.
- **M14.5.4.5.3.3 — Explicit zero-realized-trade evidence:** implemented in this increment. A successful M13 partition with zero realized trades now produces a fingerprinted evidence artifact with empty accepted/rejected windows and explicit zero counts for train/validation/test. Empty evidence is not a fabricated sample; selection still applies the declared minimum accepted-sample policy, so zero-trade candidates remain ineligible. PostgreSQL positive-path acceptance is added in PR #202 for both non-empty and zero-trade evidence, including idempotent writes, integrity-checked retrieval, sample-count consistency, and append-only mutation rejection.

**M14.5.4.5.3 — Evidence assembly:** in progress. **M14.5.4.5.3.1 — Partition sample evidence domain (implemented):** `internal/experiment/partition_sample_evidence.go` reconstructs trade-backed sample windows from one M13 simulation and binds them to the exact successful partition event, execution/trial identity, input fingerprint, dataset, and leakage-safe split. It rejects non-success events, run/result identity gaps, test-partition execution, cross-partition trades, invalid provenance, and tampered evidence. The artifact retains raw windows plus the complete sample-validation result and a deterministic SHA-256 fingerprint. Unit tests cover train/validation binding and negative/tampering cases. This is a pure domain contract only: persisted-result loading, independent result-fingerprint verification, durable evidence storage, and selection integration remain for subsequent increments. Runs with zero realized trades currently fail evidence construction; a separate explicit zero-sample/ineligible-candidate policy is still required rather than inventing samples. **M14.5.4.5.3.2 — Durable partition sample evidence (this PR):** migration `000014_create_experiment_partition_sample_evidence` adds an append-only artifact table. `ExperimentPartitionSampleEvidenceRepository` reconstructs persisted execution and latest event, requires a succeeded M13 manifest with matching completion timestamp, compares the partition event digest to the persisted M13 result digest, then rebuilds the evidence through the integrity-verifying result repository. Identical writes are idempotent; retrieval replays reconstruction and checks indexed metadata. PostgreSQL acceptance covers fail-closed rejection of mismatched event/result digests and positive non-empty/zero-trade evidence persistence, idempotency, retrieval, sample-count consistency, and append-only mutation rejection.
- **M14.5.4.5.4 — Frozen selection and untouched test evaluation:** in progress. PR #209 defines the frozen-artifact gate and untouched-test isolation contract. **M14.5.4.5.4.2 — Test partition execution identity (implemented):** `BuildTestPartitionExecution` accepts only a valid selection artifact with an eligible selected trial and exact successful train/validation references; it reconstructs the selected trial's M13 input over the leakage-safe test usable range and binds identity to the artifact, trial, plan, dataset, split, input fingerprint, range, and candle count. It rejects no-selection, tampered, foreign-plan, and incomplete selected-candidate evidence. **M14.5.4.5.4.3 — Durable test execution identity (implemented in this increment):** migration `000018_create_experiment_test_partition_executions` adds a dedicated append-only table keyed to the exact persisted selection artifact. `ExperimentTestPartitionExecutionRepository` independently reloads the immutable plan and frozen artifact, validates the artifact and rebuilds the expected test identity before storing or returning it; identical writes are idempotent and conflicting identities fail closed. `TestPartitionExecutionService.Create` first performs integrity-verified selection-artifact read-back, then loads the plan, derives the test identity, and persists it. It does not resolve candles, read test market data, enqueue work, or execute M13. Unit tests verify the artifact-readback gate; PostgreSQL integration covers persistence, idempotency, retrieval, missing records, and append-only mutation rejection. This does not yet prove test data isolation in a real worker because no test-data resolver or test worker is introduced. **M14.5.4.5.4.4 — Test execution lifecycle ledger (implemented in this increment):** migration `000019_create_experiment_test_partition_execution_events` adds an append-only event ledger with an atomic initial `queued` event. `ExperimentTestPartitionExecutionRepository` exposes caller-transaction append/read methods that lock the immutable execution identity and validate each transition. Domain tests cover valid retry/success and invalid histories; PostgreSQL acceptance checks initial state, duplicate queued rejection, and append-only mutation protection. This is lifecycle storage only: no queue dispatch, M13 run creation, worker, test-data resolution, or final result persistence is included. **M14.5.4.5.4.5 — Test partition queue admission (implemented):** adds a separate `experiment.test_partition.execute` job/schema and strict two-reference payload parser. `TestPartitionDispatchService.Dispatch` integrity-reads the exact frozen selection artifact first, then the persisted test execution identity, verifies the artifact fingerprint and selected trial binding, and only then enqueues an idempotent queue job in a caller-owned PostgreSQL transaction. The train/validation dispatcher remains separate. **M14.5.4.5.4.6 — PostgreSQL queue admission acceptance (implemented, PR #214):** PostgreSQL-backed acceptance verifies durable queue insertion, repeat-dispatch idempotency, exact reference-only payload, and queue-capacity rejection without a persisted test job. Artifact/execution integrity is covered by their independent PostgreSQL repository tests.
**M14.5.4.5.4.7 — Test partition start service (implemented, PR #215):** integrity-reads the frozen selection before the test execution identity, reconstructs the exact leakage-safe test input, verifies the queue lease, and atomically creates the M13 run plus running lifecycle event. It does not resolve candles or execute M13.
**M14.5.4.5.4.8 — Retry binding hardening (implemented, PRs #216–#217):** rejects failed events without a prior run/error binding, reuse of the previous run ID, and running events carrying terminal metadata.
**M14.5.4.5.4.9 — PostgreSQL start acceptance (implemented, PR #218):** uses real persisted frozen selection and test execution records, the PostgreSQL queue lease, M13 run repository, and lifecycle ledger. It proves rejected-lease rollback, initial start binding, exact test-range input, and idempotent running-run reuse.
**M14.5.4.5.4.10 — Final-test finalization service (implemented, PR #219):** adds atomic M13 result persistence, result-digest binding, terminal M13/test lifecycle transitions, and queue completion/failure coordination. It validates the exact frozen artifact, selected trial, input fingerprint, attempt, and M13 run before finalizing.
**M14.5.4.5.4.11 — PostgreSQL finalization acceptance (implemented in this increment):** verifies success, retry, permanent failure, cancellation, result fingerprint read-back, and rollback across the real PostgreSQL queue, M13 repositories, and final-test lifecycle ledger.

**M14.5.4.5.4.12 — Managed final-test worker handler and production registration (implemented, PR #227):** `ManagedTestPartitionHandler` consumes only the dedicated reference-only final-test job. Before starting, it integrity-reads the persisted test execution identity; that repository read independently verifies the exact frozen selection artifact and all referenced train/validation evidence. It then starts the exact test-range M13 run under the active queue lease, executes through the shared deterministic Go `ExecutionPipeline`, and delegates success/retry/permanent-failure/cancellation accounting to the atomic final-test finalizer. The handler binds every stage to the artifact fingerprint, selected trial, test execution ID, input fingerprint, attempt, and M13 run ID. Unit tests cover frozen identity propagation, exact run execution/finalization, mismatch rejection, and fail-closed execution without a start binding. Production registration maps `experiment.test_partition.execute` to this handler in `apps/worker`; it does not route final-test jobs through the generic Python executor.

The domain contract alone is not proof of execution isolation. Do not mark M14.5.4.5 complete until PostgreSQL acceptance verifies finalization atomicity, final worker acceptance verifies test-data resolver isolation, and persisted final result/evidence references plus durable artifact creation are proven.


### M14.5.4.5.3.5 — Durable evidence assembly outbox

Implemented in this increment: migration `000016_create_partition_evidence_assembly_outbox` creates a durable per-partition evidence assembly task ledger. Successful train/validation partition finalization inserts one pending task in the same PostgreSQL transaction that commits the M13 result, succeeded partition event, and queue completion. The outbox is keyed by experiment + partition execution, so duplicate finalization cannot create duplicate assembly work. Failed, cancelled, and test partitions do not enqueue evidence work. The PostgreSQL worker acceptance now verifies one pending task for each successful train/validation execution. This increment establishes atomic durable handoff only; task claiming, retries, evidence generation, and completion processing are the next implementation step. Do not describe evidence as automatically assembled until that processor is implemented and registered.


### M14.5.4.5.3.6 — Automatic evidence assembly processor

Implemented in this increment: the worker runs a bounded PostgreSQL outbox processor alongside the compute supervisor. Claims use `FOR UPDATE SKIP LOCKED`, a per-claim fencing token, a ten-minute lease, and crash recovery for expired processing rows. Evidence is reconstructed only through the integrity-verifying partition evidence repository; successful zero-trade runs therefore produce explicit empty evidence without fabricated samples. Successful assembly marks the outbox completed. Failures use bounded exponential retry (maximum eight attempts); exhausted attempts become terminal failed records with the error retained. The processor does not mutate successful partition or M13 lifecycle records. The next acceptance increment must exercise PostgreSQL concurrency, lease recovery, retry exhaustion, and worker shutdown behavior before this processor is treated as fully validated.


### M14.5.4.5.3.7 — Evidence assembly processor PostgreSQL acceptance

Acceptance coverage now exercises two concurrent processor instances claiming separate rows, recovery of an expired processing lease, a transient evidence persistence failure followed by retry, and successful assembly of zero-trade train/validation results. The test reads each persisted artifact through the integrity-verifying repository and checks that zero samples are explicitly represented with `sample_count = 0`. It also confirms that both partition jobs and M13 runs were already successful before evidence assembly. Retry exhaustion and worker-process shutdown remain separate hardening checks; this test does not claim those paths are certified.

### M14.5.4.5.3.8 — Evidence processor acceptance isolation

- Added an optional experiment scope to the durable evidence assembly processor. An empty scope preserves the production global-outbox behavior; a configured scope limits both claim selection and exhausted-lease cleanup to that experiment.
- The PostgreSQL concurrency/retry acceptance configures its processors with the fixture experiment ID, preventing concurrently running integration tests from consuming each other's outbox tasks.
- This is test isolation, not a change to the production worker's default queue semantics.

### M14.5.4.5.3.9 — Evidence processor retry exhaustion and shutdown recovery

PostgreSQL acceptance now verifies that a persistence failure on the final configured attempt transitions the outbox task to terminal `failed` while retaining the error, and that an expired processing lease already at the attempt limit is terminalized rather than stranded. Cancellation during evidence persistence stops the processor promptly without clearing or completing a claim it no longer owns; after lease expiry, another processor recovers the same task and completes evidence idempotently. This validates processor cancellation and lease recovery, not an OS-level signal test of the complete worker executable. Full worker-process shutdown orchestration remains subject to deployment-level acceptance.


### M14.5.4.5.4.13 — Managed final-test worker PostgreSQL acceptance

Added a real PostgreSQL-backed worker-supervisor acceptance path for the dedicated `experiment.test_partition.execute` job. The test persists an immutable plan, train/validation evidence, frozen selection artifact, and test execution identity; then enqueues and leases the reference-only final-test job. A real managed handler runs the shared Go M13 execution pipeline with the PostgreSQL dataset resolver and a test-only deterministic strategy. The acceptance verifies the resolver is reached only with an integrity-readable frozen artifact and the exact immutable test range, the generic Python executor is not used, and the final M13 result, test lifecycle event, and queue result fingerprint are durably bound. This acceptance does not yet register the handler in the production worker or prove failure/cancellation/retry behavior through the complete supervisor.


### M14.5.4.5.4.15 — Managed final-test PostgreSQL resolver retry acceptance

The real PostgreSQL worker-supervisor acceptance injects one transient dataset-resolver outage after integrity-reading the frozen selection artifact and checking the exact immutable test range. The managed final-test handler classifies the error as retryable; the finalizer requeues the job while retaining the same running test-execution lifecycle event and M13 run. The supervisor retries the reference-only job and completes the pipeline. Assertions cover two queue attempts, no terminal failure event during retry, two resolver invocations, one successful strategy execution, and durable result/result-fingerprint binding. Permanent failure and cancellation are covered by the later M14.5.4.5.4.16 acceptance.


### M14.5.4.5.4.14 — Managed final-test failure lifecycle unit coverage

Added handler-level unit coverage for retry classification, exact retry-finalization identity forwarding, cancellation classification, and cleanup of the process-local start binding. PostgreSQL supervisor-level retry, permanent-failure, and cancellation acceptance is separately covered by M14.5.4.5.4.13–.16.


### M14.5.4.5.4.16 — Managed final-test permanent-failure and cancellation PostgreSQL supervisor acceptance

The managed final-test PostgreSQL worker acceptance exercises retryable resolver failure followed by success, permanent resolver failure, and durable cancellation while the resolver is blocked. Permanent failure verifies one attempt, a terminal failed queue job, a failed test-lifecycle event with the injected error code, and a failed M13 run. Cancellation verifies queue, final-test lifecycle, and M13 run become cancelled without a result fingerprint. Resolver invocations integrity-read the frozen selection and verify the exact immutable test range; the generic Python executor remains unused. The corrupted-artifact negative path is tracked separately in M14.5.4.5.4.17. Production registration is implemented separately in PR #227; this acceptance covers handler behavior through the supervisor, not process shutdown/reclaim.


### M14.5.4.5.4.17 — Frozen-selection corruption resolver-isolation acceptance

Added PostgreSQL-backed negative-path acceptance for the managed final-test boundary. After persisting a valid immutable test execution identity, the fixture simulates privileged/out-of-band corruption of the frozen selection payload inside an isolated transaction, restoring the immutable trigger before commit. The handler rejects the corrupted artifact before lifecycle start; assertions verify zero resolver calls, zero strategy-executor calls, and a lifecycle that remains queued. **Validation: merged PR #226; GitHub Actions Go CI passed.** Production registration is implemented in PR #227. Production-process shutdown/reclaim acceptance is tracked in M14.5.4.5.4.18; immutable evidence persistence is implemented in M14.5.4.5.4.19; report/export presentation remains outstanding.


### M14.5.4.5.4.18 — Production-process shutdown and final-test lease-reclaim acceptance

### M14.5.4.5.4.19 — Immutable final-test evidence artifact

Successful final-test finalization now builds a versioned evidence manifest binding the experiment, frozen selection fingerprint, selected trial, immutable test-execution ID, M13 run/input identity, final result fingerprint, completion timestamp, dataset fingerprint, result-ledger counts, and persisted performance metrics. The manifest is stored as JSONB with a SHA-256 digest in an append-only PostgreSQL table. Evidence persistence shares the same transaction as M13 result rows, M13 terminal status, final-test lifecycle success, and queue completion; cancellation or any later finalization failure rolls the evidence insert back with the rest of the transaction. The repository verifies the digest on read. This is durable machine-readable evidence, not yet a user-facing report or XLSX artifact; presentation/export remains separate.


This increment exercises the registered final-test handler through two PostgreSQL-backed worker-supervisor instances. The first worker begins final-test execution, then its process context is cancelled while the resolver is blocked. The acceptance verifies shutdown leaves the queue job running under its original lease rather than falsely finalizing failure or cancellation. After the lease expires, a second worker reclaims the same job. The second attempt must integrity-read the same frozen selection and test execution identity, reuse the original running M13 run, and produce one terminal success with one result fingerprint. Assertions cover two queue attempts, two resolver invocations, one strategy execution, one `running` lifecycle event, and no duplicate final result. This is an acceptance test for graceful process shutdown and lease-based recovery; immutable evidence persistence and report presentation remain separate work.


### M14.5.5.3.1 — Walk-forward window selection domain identity and validation

Implemented in this increment: `WalkForwardWindowSelection` binds a deterministic `SelectionResult` to one exact canonical schedule fingerprint, window ID/index/range, chronological split, leakage-safe split, dataset/strategy/engine/metric/execution-cost identity, and window-specific experiment-plan fingerprint. The builder validates the supplied schedule, resolves exactly one canonical window, requires the plan range and dataset/engine identity to match, and delegates candidate eligibility/ranking to the existing train/validation-only `BuildSelection` contract. The validator recomputes the envelope digest from the supplied payload and rebuilds the expected selection from the canonical schedule, plan, policy, and evidence. Unit tests cover valid binding, unknown-window and plan-range rejection, mutated envelope/selection rejection, and test-partition evidence rejection. This is a pure domain increment: no PostgreSQL persistence, queue, worker, or test-window execution is added.

### M14.5.5.3.2 — Durable PostgreSQL window-selection artifact

Implemented and merged in PR #236; GitHub Actions and PostgreSQL acceptance passed. Migration `000022_create_experiment_walk_forward_window_selections` creates an append-only per-window artifact table with a composite foreign key to the canonical persisted schedule window. `ExperimentWalkForwardWindowSelectionRepository` loads the immutable parent plan and canonical persisted schedule, validates the envelope and embedded durable `SelectionArtifact`, checks referenced successful M13 run manifests/results and their exact train/validation input fingerprints, then stores the artifact. Identical writes are idempotent; a different selection for the same schedule/window is rejected. Reads repeat schedule, plan, payload, and M13 reference integrity validation. PostgreSQL integration coverage includes create/replay/read-back, conflicting selection, missing record, and append-only mutation rejection. This does not yet provide worker execution or resolver-isolation proof; M14.5.5.3.3 remains required.


### M14.5.5.3.3 — Walk-forward selection preflight boundary

Implemented and merged in PR #238. WalkForwardWindowSelectionPreflight integrity-reads the immutable per-window selection through the PostgreSQL repository for the exact requested experiment, schedule fingerprint, and window ID. PostgreSQL-backed supervisor acceptance verifies rejection of a foreign-schedule window reference, an unselected future window, persisted test-partition evidence, and a real later-window M13 run reference with recomputed artifact digests. Each rejected path leaves the durable queue job running under its claimed lease and does not invoke managed execution or lifecycle finalizers. The acceptance handler is test-only; production walk-forward execution remains the next milestone.

### M14.5.5.4 — Walk-forward window execution lifecycle (implemented and merged; PR #239)

Implement one independently executable, immutable test execution for every persisted executable schedule window that has a valid, integrity-verified window-selection artifact. Reuse the established M14.5.4.5 final-test lifecycle patterns only where their invariants match; do not reuse the frozen-selection repository or identity because walk-forward artifacts are bound to schedule fingerprint + window ID.

Required scope in this single milestone/PR:

1. **Execution identity and durable persistence:** deterministic identity binds experiment, schedule fingerprint, exact canonical window ID/index/range, window-selection fingerprint, selected trial, plan/dataset/engine/strategy/metric/execution-cost identities, leakage-safe test usable range, candle count, and reconstructed M13 input fingerprint. Store append-only identity with normalized columns cross-checked against JSON payload and composite foreign keys to canonical schedule/window and selection.
2. **Lifecycle ledger:** append-only events with initial queued event and strict transitions queued → running → succeeded/failed/cancelled; an explicitly modeled restart may begin a new logical attempt after failure. Retryable queue deliveries and lease reclaim preserve the existing running lifecycle attempt and exact M13 run. Every running/terminal event binds the exact M13 run and logical attempt. Reject duplicate terminal events, attempt gaps, timestamp regression, mismatched run reuse, and terminal metadata on non-terminal events.
3. **Queue admission:** dispatch all executable windows only after integrity-reading the persisted canonical schedule and exact per-window selection for each window. Use reference-only payloads containing experiment ID, schedule fingerprint, and window execution ID. Persist identities, initial lifecycle events, and idempotent queue jobs atomically; capacity failure rolls back the whole dispatch.
4. **Lease-guarded start and execution:** verify the active queue lease, reload immutable plan/schedule/selection/identity, reconstruct the exact M13 input from the selected trial and that window's test usable range, then atomically create or reuse the bound M13 run and append running event. Execute only through the shared Go M13 pipeline and the PostgreSQL dataset resolver; never use the generic Python executor.
5. **Atomic finalization:** success atomically persists M13 result, result fingerprint/evidence manifest, M13 run success, window lifecycle success, and queue completion. Retryable failure preserves the same running logical attempt and M13 run while queue delivery attempts/retry policy control the next delivery. Permanent failure and cancellation atomically terminate M13 run, window lifecycle, and queue state. Evidence must match the execution's dataset fingerprint. Lease loss must prevent stale finalizers from mutating any ledger.
6. **Production integration:** register the dedicated managed handler in apps/worker, route only the exact walk-forward job type, preserve graceful shutdown semantics, and keep test-window jobs separate from train/validation partition jobs and the existing single frozen final-test job.
7. **Acceptance:** PostgreSQL-backed tests cover canonical dispatch and replay, capacity rollback, cross-schedule/window/selection mismatch, test/future evidence rejection, success, transient retry and same-run reuse, permanent failure, cancellation, lease loss, process shutdown and lease reclaim, atomic rollback, and one-result idempotency. CI must pass formatting, Go tests, race detector, vet, frontend checks/build, and Python contract tests.

PR #239 is merged to main. PostgreSQL acceptance covers three-window reference-only dispatch, identical replay, conflicting idempotency payload rejection, all-or-nothing queue-capacity rollback, successful result/evidence persistence, dataset identity mismatch rejection, injected finalization rollback, transient retry, permanent failure, cancellation, stale lease rejection, and production-supervisor shutdown/reclaim with exactly-once M13 result persistence. The final PR-head GitHub Actions run #1099 passed formatting, Go tests, race detector, vet, frontend lint/TypeScript/API tests/build, and Python contract tests.

Non-goals: cross-window aggregation or pooled ranking, adaptive/warm-start selection, XLSX/report presentation, live orders, and any access to future-window market data.

### M14.5.5.5 — Walk-forward window evidence report API (implemented in this increment)

Expose one completed window execution through a read-only API backed only by the immutable PostgreSQL evidence repository. The route binds experiment ID, schedule fingerprint, and execution ID; repository digest/manifest verification remains the source-of-truth integrity boundary. The endpoint does not rerun M13, resolve market data, recalculate metrics, synthesize incomplete windows, or aggregate across windows. Cross-window schedule reconciliation and XLSX output remain separate M14.5.5/M14.6 work.


### M14.5.5.6 — Walk-forward schedule reconciliation contract (implemented; PR #241 merged)

Define and implement a deterministic read model that reconciles every canonical executable/skipped schedule window with its persisted per-window selection, execution identity, lifecycle history, and immutable evidence manifest. The reconciler must use integrity-verified repository reads, preserve pending/not-dispatched/queued/running/succeeded/failed/cancelled/integrity-error distinctions, and fail closed on orphan, duplicate, cross-schedule, lifecycle, or evidence mismatches. Successful windows require both terminal-success lifecycle evidence and a matching verified immutable evidence manifest. Skipped windows remain separate with their canonical reasons. No M13 rerun, metric recomputation, cross-window performance aggregation, ranking, or XLSX output is included.

The contract and acceptance boundary are specified in `docs/architecture/m14-5-5-6-walk-forward-schedule-reconciliation.md`. The pure domain reconciler and PostgreSQL read-model orchestration are implemented. The initial PostgreSQL acceptance verifies selected-but-not-dispatched state, corrupted-selection rejection, and complete lifecycle-history reads. The subsequent M14.5.5.7 increment must close the PostgreSQL successful-lifecycle + immutable-evidence acceptance gap and expose this same read model through a read-only API; it must not duplicate reconciliation logic.


M14.5.5.6 implementation progress: PR #241 merged the pure domain reconciler, PostgreSQL read-model orchestration, and initial acceptance coverage. The domain preserves executable/skipped schedule entries, derives explicit states including per-window integrity_error, verifies artifact-to-window identity, execution fingerprints and canonical test ranges, validates complete lifecycle transition sequences, and requires matching success evidence. The PostgreSQL read model uses the immutable schedule, selection, execution, and evidence repositories; it integrity-reads the full append-only lifecycle history. Initial integration tests cover persisted selected-but-not-dispatched output, corrupted-selection fail-closed behavior, and lifecycle history reads. The additional PostgreSQL success/evidence reconciliation acceptance is intentionally carried into M14.5.5.7 rather than split into a separate PR.
