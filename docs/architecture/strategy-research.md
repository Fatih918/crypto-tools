# M14 Strategy Research Architecture

## Purpose

M14 turns CIP's deterministic pattern and market observations into explicit, versioned, reproducible trading strategies that can be evaluated by the existing M13 backtest engine.

M14 is a research capability. A strategy passing implementation tests or producing a positive historical result is not evidence of future profitability. No strategy may be described as profitable, safe, or production-ready solely because it passes an in-sample backtest.

## Current baseline and constraints

- M13 provides immutable backtest manifests, a deterministic portfolio simulator, exact cost accounting, metrics, durable worker execution, bounded result APIs, and XLSX export.
- The production worker registers the deterministic `cip.pattern.inverse-head-shoulders@1` executor through the M13 execution pipeline. Exact strategy ID/version and implementation identity matching are enforced; the registry is not an open-ended dynamic plugin catalog.
- The current supported execution envelope is spot-long-only. Short strategies and non-spot markets must remain unavailable until source-backed borrow/funding observations are integrated.
- M12 pattern recognition produces geometric observations. It does not itself assign trade direction, entry rules, invalidation levels, or predictive confidence.
- Strategies must consume finalized, quality-checked observations and must not use information before its actual confirmation/availability timestamp.
- Strategy implementations must remain deterministic for identical immutable manifest and dataset inputs.

## Design principles

1. **Explicit semantics:** every strategy version specifies its signal conditions, direction, entry timing, structural stop, invalidation, exit behavior, and supported market envelope.
2. **Immutable identity:** strategy ID/version and canonical parameter values are persisted with each run. A behavior change requires a new version; never silently alter an existing version.
3. **No lookahead:** signals may only depend on observations available at their decision timestamp. Pivot confirmation time, not pivot location time, governs availability.
4. **Execution separation:** strategy code emits validated signals and stop levels; the M13 portfolio engine remains responsible for sizing, fills, costs, cash, trade ledger, and metrics.
5. **Fail closed:** unknown versions, invalid parameters, unsupported market types, unavailable data, and ambiguous signals are rejected or explicitly represented; never guessed.
6. **Bounded research:** experiments have explicit limits on combinations, runs, data size, concurrency, and retained outputs. Do not require loading an entire experiment matrix into memory.
7. **Statistical honesty:** report sample size, rejected/inconclusive observations, costs, benchmark, date range, and all tested parameter combinations. Separate in-sample selection from untouched out-of-sample evaluation.
8. **No implicit live execution:** M14 produces research/backtest capability only. Live trading is outside this milestone.

## Strategy definition contract

A strategy definition must preserve at least:

- stable strategy ID and positive version;
- human-readable name and concise research hypothesis;
- supported market types, directions, and timeframe constraints;
- exact parameter schema, defaults, bounds, and validation rules;
- required data inputs and their finality/quality requirements;
- signal availability and decision-time semantics;
- entry condition and execution timing;
- structural stop resolver identity/version and invalidation condition;
- exit/target policy and any time-based exit;
- unsupported conditions and explicit rejection behavior;
- deterministic implementation identity and test vectors.

Display metadata is not executable semantics. A UI label or free-form description must never determine a trade.

## Proposed milestone sequence

### M14.1 — Strategy specification and catalog contracts

Define immutable, versioned strategy metadata and parameter validation. Canonicalize parameters for stable identity and reproducibility. Define a catalog/read API contract without adding trading signals. Tests must cover unknown fields policy, invalid bounds, default resolution, canonicalization, and exact-version lookup.

The initial Go contract implementation lives in `internal/strategy`. A definition captures an exact `backtest.StrategyIdentity`, research hypothesis, supported market/direction/timeframe envelope, typed parameter schema, required-data finality/quality, signal availability, entry/stop/invalidation/exit semantics, unsupported behavior, and implementation identity. Definition validation rejects incomplete or duplicate schema entries. Parameter normalization applies declared defaults, rejects unknown and duplicate JSON keys, validates types/enums/numeric bounds, emits deterministic JSON, and returns a SHA-256 fingerprint. The in-memory catalog is append-only for each ID/version, resolves exact versions only, returns defensive copies, and lists definitions in stable order. This is a domain contract only: it adds no signal generator, persistence, HTTP endpoint, or production worker registration.

### M14.2 — Signal and structural-stop semantics

Define the common strategy output contract and validate signals against manifest scope/range, confirmation availability, candle finality, and execution constraints. Specify versioned structural-stop resolvers and their provenance. Tests must prove no signal is emitted before confirmation and no stop is inferred from missing or ambiguous structure.

The Go contract is implemented in `internal/strategy/signal.go`. A signal binds an exact strategy ID/version and confirmed M12 candidate to a manifest instrument/market/timeframe scope, evaluation range, direction, emitted-at time, next-open execution time, and a versioned structural-stop result with swing-point provenance. The confirmation candle must be finalized and quality-valid; because M12's confirmation timestamp is the candle open time, signal availability cannot precede that candle's close (`open_time + timeframe`). A later candidate lifecycle confirmation can only move availability later. Execution is accepted only at the first supplied candle open at or after availability, within one timeframe, and the execution candle must match scope and be finalized/valid.

Stop resolvers receive only the confirmed candidate, direction, execution timestamp, and entry open price—not the future execution candle's high/low/close—so they cannot use future intrabar information to choose a stop. A resolved stop must cite an exact swing point in the candidate, use a directionally correct swing type (low for long, high for short), have been confirmed no later than the candidate detection, match the cited price, and lie on the correct side of the next-open entry. Resolver ID/version registration is exact and append-only. `Signal.ToPortfolioSignal` adapts a validated signal to M13's existing simulator event contract without changing M13 persistence or execution semantics.

This increment defines contracts and validation only. It deliberately does not ship a concrete stop algorithm or reference trading strategy; M14.3 must select and document that hypothesis/rule set before implementation.

### M14.3 — First deterministic reference strategy

The selected hypothesis is **Inverse Head-and-Shoulders v1**, specified in `docs/strategy/reference-inverse-head-and-shoulders-v1.md`. It is restricted to spot-long 1h, uses five confirmed alternating swings (low-high-low-high-low), bounded shoulder/head geometry, a close above the interpolated neckline, head-low invalidation precedence, next-open entry, and the exact right-shoulder low as structural stop. M13 supplies the existing 2R target, stop-first ambiguity policy, position sizing, and all execution costs.

The specification is a research hypothesis, not a profitability claim. Implementation must include deterministic fixtures, geometry/breakout/invalidation cases, no-lookahead and next-open tests, bounded/cancellable processing, and a real PostgreSQL M13 worker acceptance run. Any behavior change requires a new strategy version.

**Implementation progress:** `internal/application/backtest/inverse_head_shoulders.go` now provides the exact `cip.pattern.inverse-head-shoulders@1` executor and registers it in the production worker. The implementation uses the M12 extractor with fixed `left_bars=2` and `right_bars=2`, the five-point low/high/low/high/low geometry, the documented shoulder/head constraints, rational neckline comparison, head-low invalidation precedence, 20-bar breakout window, next-open signal validation through M14.2, and the exact right-shoulder low resolver. The immutable manifest also carries `strategy.implementation_id`, included in the input fingerprint and checked by the executor, so the selected implementation identity is explicit rather than implicit in the worker binary. The executor emits M13 `PortfolioSignal` values only; M13 remains responsible for execution, fixed 2R target, stop-first handling, costs, sizing, and accounting. Unit tests and `TestPostgresInverseHeadShouldersWorkerAcceptance` now cover the signal rules and real PostgreSQL worker path, including persisted trade output and result fingerprint reconstruction. GitHub Actions run `49077367305` passed the full quality gate: Go tests (including the PostgreSQL worker acceptance), race detector, `go vet`, frontend lint/type-check/API client tests/build, and Python contract tests. PR #155 has been merged to main (merge commit `5e0c55c9020356506a78866876508c4c2f6fb766c26da65f7a86187b78001a6a`). M14.3 is complete for its defined foundation scope; this confirms deterministic implementation and worker persistence, not profitability.

### M14.4 — Bounded parameter experiments

The detailed contract is in `docs/architecture/m14-4-bounded-experiment-contract.md`. M14.4 uses finite deterministic parameter grids only; it binds exact strategy/implementation versions, canonical parameters, immutable dataset/range and execution assumptions, and bounded resource policy. Every enumerated configuration must have a durable trial record—including rejected, failed, and cancelled trials. Submission, retries, and cancellation are idempotent and lease-safe. Adaptive/random/AI-generated search is explicitly out of scope for v1.

### M14.5 — Out-of-sample and walk-forward evaluation

Define chronological train/validation/test partitions and rolling walk-forward windows. Prevent leakage from overlapping signal/outcome horizons using explicit purge and embargo rules. Parameter selection must use training/validation data only; final out-of-sample windows remain untouched until evaluation. Tests must cover boundary leakage, insufficient samples, overlapping trades, and reproducible split fingerprints.

### M14.6 — Research comparison and reporting

Compare strategy versions and experiment candidates using net-of-cost metrics, sample sizes, benchmark context, drawdown, exposure, and stability across windows/regimes. Report all trials and uncertainty/limitations; never rank solely by win rate or in-sample return. Reuse persisted M13 results and XLSX export rather than rerunning simulations inside report handlers.

## M14 acceptance gates

M14 is complete only when:

- at least one fully specified and versioned reference strategy is registered in the production worker;
- its signal and stop semantics are deterministic, tested, and free of lookahead against finalized data;
- a real PostgreSQL worker acceptance run can execute that strategy through M13 and persist reproducible results;
- bounded experiments preserve every attempted configuration and are safely cancellable/retryable;
- chronological out-of-sample and walk-forward evaluation prevent train/test leakage;
- reports disclose costs, sample sizes, all trials, data range, benchmark, and known limitations;
- no claim of profitability is made without robust out-of-sample evidence.

## Explicit non-goals

- Live order execution or exchange account connectivity.
- Enabling short or derivatives execution before source-backed borrow/funding datasets exist.
- Automatic strategy generation or opaque AI-generated trading rules.
- Optimizing solely for win rate or one in-sample metric.
- Claiming predictive accuracy from M12 geometry or M13 infrastructure acceptance.


### M14.5.1 — Chronological dataset split contract

The domain contract is implemented in `internal/experiment/split.go`. It binds train/validation/test half-open UTC ranges to one immutable dataset fingerprint and exact scope set, validates positive basis-point ratios summing to 10,000 (default 70/15/15), aligns boundaries to the least common multiple of all declared timeframe intervals, and fingerprints the normalized split descriptor. Expected candle counts are recorded per partition and per scope. The builder is pure: it does not load candle rows, persist split records, execute backtests, or select parameters.

This increment creates chronological disjoint ranges, not yet leakage-safe evaluation. Outcomes/signals may cross partition boundaries; purge and embargo must be implemented and applied in a subsequent M14.5 increment before OOS results can be treated as leakage-controlled.


### M14.5.2 — Purge and embargo policy

The pure domain transformation is implemented in `internal/experiment/purge_embargo.go`. `ApplyPurgeEmbargo` verifies the M14.5.1 source split fingerprint, requires non-negative purge/embargo durations aligned to the least common multiple of all scope intervals, and derives deterministic usable ranges. It purges the tail of train and validation, embargoes the head of validation and test, recalculates per-scope candle counts, and fingerprints the full descriptor. Empty usable partitions are rejected.

This is a fixed-duration boundary guard, not complete sample-specific leakage prevention. The later evaluation workflow must check each observation's actual feature/label interval and reject cross-boundary outcomes before OOS results can be considered leakage-controlled. No persistence, execution, parameter selection, or walk-forward orchestration is added here.


### M14.5.3 — Sample-level leakage enforcement

`internal/experiment/sample_window_validation.go` adds `ValidateSampleWindows`. Every sample must provide a unique ID, partition, UTC half-open feature interval, feature availability timestamp, and UTC half-open outcome interval. The complete feature and outcome windows must remain inside the same partition's M14.5.2 usable range; features must be available by decision time and outcomes cannot begin before availability. Malformed batches fail closed, individual temporal violations are explicitly reported, results are sorted by sample ID, bounded to 100,000 samples, and fingerprinted with dataset/split identity and accepted/rejected counts. This is a domain validation contract only: authoritative feature/outcome interval derivation and mandatory integration into OOS execution are still required before the system can claim end-to-end leakage prevention.


### M14.5.3.4 — Strategy signal feature provenance

The PortfolioSignal domain now optionally carries a complete UTC feature interval and an explicit availability timestamp. The inverse-head-and-shoulders v1 executor derives the interval from the first swing's required left-context candle through the finalized breakout candle close; availability is the breakout close, while the existing signal execution timestamp remains the following candle open. Partial, empty, non-UTC, or temporally inconsistent provenance is rejected. This is the provenance source needed by the subsequent OOS sample-window integration; it does not yet run sample-window validation or certify an OOS evaluation as leakage-safe.


### M14.5.3.5 — Bind signal provenance to realized portfolio outcomes

Portfolio simulation results now retain the immutable dataset fingerprint. Every generated trade preserves its originating candidate ID and, when supplied by the strategy, the complete feature interval and availability timestamp from the originating signal. Trade validation rejects partial or temporally invalid provenance and requires entry after feature availability. This creates a verifiable signal-to-trade link for subsequent sample-window derivation. Rejected portfolio orders remain rejections and are not mislabeled as realized trade outcomes; sample coverage for non-executed signals requires a separate explicit outcome-labeling policy.


### M14.5.3.6 — Derive sample windows from realized trade outcomes

`BuildTradeSampleWindows` converts each realized `TradeRecord` into one `SampleWindow`, binding the candidate ID, feature interval, availability timestamp, and realized outcome interval `[EntryAt, ExitAt)`. It requires the simulation dataset fingerprint to exactly match the leakage-safe split, validates the simulation/trades, rejects missing provenance and duplicate candidate outcomes, and assigns each sample using the partition's original half-open `SourceRange`.

Source-range assignment is deliberate: samples whose availability falls in a purge/embargo exclusion are retained and then explicitly rejected by `ValidateSampleWindows` against the partition's `UsableRange`. The builder never silently filters these samples. Its output is sorted by candidate ID for deterministic downstream processing.

Scope remains realized trades only. Portfolio-rejected signals are not represented as zero-return outcomes; they require a separately specified labeling policy. This increment derives windows but does not yet make validation a mandatory gate in parameter selection or OOS execution.


### M14.5.4.2 — Deterministic chronological selection domain

The `internal/experiment/selection.go` domain contract defines versioned `SelectionPolicy`, partition-specific M13 evidence, terminal trial outcomes, per-candidate eligibility decisions, and a fingerprinted `SelectionResult`. A selection request must cover every enumerated M14.4 trial exactly once and only with a terminal succeeded/failed/cancelled status. Successful candidates require both train and validation evidence. The domain recomputes each partition run's immutable M13 input fingerprint from the plan's exact normalized parameters and the partition's leakage-safe usable range; it also verifies dataset, strategy/implementation, execution assumptions, engine version, performance policy, and result/sample-validation fingerprints.

The sample-validation artifact is carried as a complete `SampleWindowValidation`, not just caller-supplied counts. Its dataset/split identity and fingerprint are checked, accepted windows are independently revalidated, and accepted/rejected counts are retained. Portfolio-rejected signals remain outside the realized-trade sample set. Policy thresholds and metric values use canonical decimal strings and exact rational comparison. Only validation metrics rank candidates; ties use ascending stable trial ID. Every failed/cancelled/ineligible candidate remains in the result, and an all-ineligible candidate set produces an explicit no-selection result.

This increment is pure domain logic. It does not persist selection artifacts, execute partition runs, expose an API, evaluate the test partition, or claim complete OOS leakage prevention. The final test partition is not accepted by the selection function.


### M14.5.4.5.2 — Durable partition lifecycle ledger

Each immutable train/validation partition execution has its own append-only lifecycle event stream in `cip.experiment_partition_execution_events`. The first `queued` event is inserted in the same transaction as its partition execution identity. Later writers use caller-owned transactions and lock the immutable execution row before reading the latest event and appending the next transition.

The domain transition contract is `queued → running → succeeded|failed|cancelled`. A retry after a terminal failed attempt starts a new monotonically numbered attempt with a new M13 run ID; within one running attempt, terminal accounting must retain the exact run ID. Event timestamps are explicit UTC and monotonic. Success requires a lowercase SHA-256 M13 result fingerprint; failure requires a structured error code. Events reject UPDATE/DELETE at the database layer.

This ledger is only the persistence/state-machine foundation. It does not yet enqueue partition jobs, create or start M13 manifests, coordinate leases, finalize queue/run state, or register a worker handler. The test partition remains non-executable in this stage.


### M14.5.4.5.2 — Partition-scoped M13 run start

`PartitionStartService` is the application boundary for starting a durable partition execution under a currently owned queue lease. It reloads the immutable experiment plan and persisted execution/split, reconstructs the exact M13 input through `BuildPartitionExecution`, verifies the rebuilt execution identity, and rechecks engine/carry support before creating a run. The M13 manifest, partition `running` event, and M13 `running` event are committed in one caller-owned PostgreSQL transaction.

A lease retry while the partition event is `running` reuses the same M13 run after verifying its input fingerprint. A new attempt and new run are created only after a terminal `failed` event. Succeeded and cancelled executions cannot be started again. Lock order remains queue lease → partition execution → M13 run.

This service is not yet wired to a managed handler or queue admission. Success/failure/cancellation finalization and real worker acceptance remain separate work; no partition job is dispatched by this change.


### M14.5.4.5.2 — Atomic partition finalization

`PartitionFinalizationService` completes the durable partition lifecycle without introducing a second simulation engine. Successful finalization persists the M13 result through `BacktestResultRepository.StoreInTx`, reads the persisted result fingerprint, transitions the M13 run to succeeded, appends the partition success event, and completes the leased queue job in one PostgreSQL transaction.

Failure finalization first applies the queue's retry/cancellation policy. A retryable failure that returns the job to `queued` leaves the same partition attempt and M13 run in `running`, allowing the next lease to resume that exact run. Exhausted/permanent failure and requested cancellation append matching terminal events to the M13 run and partition ledger atomically. Cancellation takes precedence when the queue has a durable cancellation request.

Finalization preserves lock order: queue lease/job → partition execution identity → M13 run. `LockRunningInTx` verifies the exact attempt and run binding while holding the partition identity lock before any result/run mutation. The finalizer is an application service only; queue admission, managed handler registration, and real worker acceptance remain separate increments. No test-partition execution is introduced.

### M14.5.4.5.2 — Managed partition handler adapter

`ManagedPartitionHandler` accepts only the strict reference-only `experiment.partition.execute` envelope. Under the current queue lease it delegates partition start to `PartitionStartService`, retains only the lease-local partition/run binding, and executes the bound M13 run through the existing shared `ExecutionPipeline`. Success, retryable/permanent failure, and requested cancellation delegate to `PartitionFinalizationService`; retry clears only in-memory lease state so a later claim can resume the durable attempt. The adapter rejects any start result bound to the `test` partition and preserves structured permanent/retryable error classifications. A PostgreSQL-backed constructor is available for worker wiring, but production registration remains disabled until real worker acceptance covers success, retry, permanent failure, and cancellation. `PartitionDispatchService.DispatchAll` now reloads the immutable persisted plan and, in one caller-owned transaction, persists exactly one train and one validation execution per trial and enqueues matching reference-only jobs. Deterministic idempotency keys are bound to exact payload references; the transaction rolls back all sibling execution identities and jobs if any admission fails. The service is not exposed through an API route or called by production startup. A PostgreSQL-backed acceptance test dispatches exactly train and validation for a persisted candidate, starts the real worker supervisor with only the partition managed handler registered, executes both through the shared M13 pipeline, and verifies terminal queue/partition/run state plus exact leakage-safe ranges. It also replays dispatch to verify idempotency and asserts no test execution identity exists. Retry, permanent-failure, cancellation acceptance and production registration remain separate. PR #196 registers `PartitionExecuteJobType` with `ManagedPartitionHandler` in the production worker supervisor. The generic Python executor remains a fail-closed fallback for unregistered job types; partition jobs are now explicitly managed.


### M14.5.4.5.2 — Partition retry and terminal acceptance

PostgreSQL-backed worker acceptance covers retry, permanent failure, and durable cancellation. A retryable first failure requeues the same partition job; the next lease reuses the same running M13 run and completes successfully. A permanent error transitions queue, partition event ledger, and M13 run to failed. A durable queue cancellation interrupts the running pipeline and transitions all three to cancelled. These acceptance cases exercise the real worker supervisor and managed partition handler; they do not register the partition handler in production startup.