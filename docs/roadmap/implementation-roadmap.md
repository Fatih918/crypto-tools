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
3. **M14.3 — First deterministic reference strategy (planned):** select one M12 pattern-based hypothesis after documenting complete directional, entry, structural-stop, invalidation, and exit rules. Implement only for the currently supported spot-long envelope. Include deterministic fixtures, no-lookahead tests, negative cases, and real PostgreSQL M13 worker acceptance. Do not assume geometric patterns imply profitability.
4. **M14.4 — Bounded parameter experiments (planned):** define immutable experiment inputs and fingerprints; enforce explicit combination, concurrency, dataset, and resource bounds; persist every attempted configuration including rejected/failed runs; support idempotent submission, retry, and cancellation.
5. **M14.5 — Out-of-sample and walk-forward evaluation (planned):** implement chronological train/validation/test splits and rolling windows with explicit purge/embargo rules for overlapping signal/outcome horizons. Prevent parameter selection from using final test windows; fingerprint split definitions and test leakage boundaries.
6. **M14.6 — Research comparison and reporting (planned):** compare net-of-cost results, sample sizes, drawdown, exposure, benchmark context, and stability across windows/regimes. Disclose all trials and limitations; never rank solely by win rate or in-sample return. Reuse persisted M13 results and XLSX export.

**M14 acceptance gate:** at least one fully specified versioned strategy must execute through the real worker and persist reproducible results; bounded experiments must preserve all attempts; out-of-sample/walk-forward evaluation must prevent leakage; reporting must disclose costs, samples, trials, date ranges, benchmarks, and limitations. Live execution, shorting, and derivatives remain outside this milestone.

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
Security review, load/performance tests, recovery drills, retention policies, and release documentation. Include reproducible low-resource benchmarks on representative 4 GB and 8 GB machines; measure peak resident memory, wall time, CPU utilization, database memory, and API responsiveness before publishing minimum hardware requirements.

## Scope control
- M1 is documentation and repository policy, not implementation of all future modules.
- Do not introduce microservices, Kafka, Kubernetes, or Redis without measured need.
- Do not implement live trading before paper-trading and risk controls are validated.
- Do not select a desktop framework or build a second backend before the desktop milestone.
- Excel export is a required M13 capability and its contract is defined during M1.
