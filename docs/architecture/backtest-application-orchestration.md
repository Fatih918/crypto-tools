# Backtest application and worker orchestration

## Purpose

M13.7 connects the existing backtest domain, immutable run records, PostgreSQL result repository, durable compute queue, and HTTP API. It must not move simulation rules into HTTP handlers or make the queue payload a second source of truth.

This document records the implementation boundaries, ordering constraints, and acceptance evidence for the M13.7 workflow. The PostgreSQL-backed application/queue/supervisor/managed-handler path is exercised by the M13.7.5 acceptance test; production strategy registration remains M14 scope.

## Existing capabilities

- `internal/backtest` contains deterministic pattern outcome evaluation, portfolio simulation, trading/carry accounting, and performance metrics.
- `cip.backtest_runs` stores immutable run manifests; `cip.backtest_run_events` stores append-only run lifecycle events.
- `BacktestResultRepository` persists the simulation and metrics as one immutable result snapshot and verifies its SHA-256 digest on read.
- `internal/jobs` provides a durable PostgreSQL queue with idempotent enqueue, bounded payloads, leases, heartbeat, retries, cancellation, and result persistence.
- `internal/workersupervisor` claims queue jobs, maintains leases, and delegates managed lifecycle execution or bounded subprocess work by job type.
- The worker executable registers `backtest.execute` with the Go backtest managed handler; other computation jobs continue through the Python JSONL worker protocol.
- Backtest portfolio simulation and performance metrics execute in Go. Unknown `backtest.*` job types fail closed and never fall through to Python.

## Critical lifecycle constraint

The existing `Store` method accepts writes only when the parent backtest run is already `succeeded`, while the transaction-aware `StoreInTx` method accepts a `running` run so a worker can persist output before appending the terminal event. The latter is coordinated with run-event and queue completion writes in one caller-owned transaction:

1. A worker computes the simulation and metrics.
2. The result must be durably stored.
3. Only after the result is stored should the backtest run become `succeeded`.
4. The compute job should become `succeeded` consistently with the backtest run.

Marking the run succeeded before storing its result can leave a terminal run with no result if persistence fails. Storing first is currently rejected because the run is still running. Completing the queue independently introduces another split-brain failure window.

**Required resolution:** use `SuccessFinalizationService` to commit the result envelope and all child rows, the backtest run's terminal lifecycle event, and the compute job's successful completion under one PostgreSQL transaction and current lease ownership. `CompleteInTx` rejects an expired/mismatched lease or a persisted cancellation request. The transaction is all-or-nothing. Do not weaken append-only constraints or mark a run successful before its result is durable. Failure/cancellation finalization is implemented by `FailureFinalizationService` and the transaction-aware `FailInTx` queue transition. It locks the running job, verifies the current unexpired lease, and gives a persisted cancellation request precedence over failure classification.

Failure finalization appends the backtest run's failed/cancelled event and persists the queue terminal/retry state with explicit ownership checks in one transaction. A retryable failure with attempts remaining requeues the job after the configured delay and leaves the run lifecycle non-terminal (currently its latest event remains running); a permanent/exhausted failure marks both job and run failed. A cancellation request takes precedence and marks both cancelled. The immutable run manifest is never rewritten.

## Required boundaries

### Source of truth

- The run manifest is the immutable definition of what was requested.
- The run event stream is the authoritative public backtest lifecycle.
- The queue row is the authoritative worker lease/retry/cancellation lifecycle.
- A run's terminal state and corresponding queue transition must be committed together when the execution result is finalized.
- Queue payloads contain references (at minimum `run_id` and manifest schema version), not candle arrays, trades, or full simulation output.
- Queue idempotency is scoped to the backtest run identity.

### Submission

The submission application service validates the manifest, creates the queued run record, and enqueues one `backtest.execute` job. Run creation and queue admission must share one transaction; a successful API response must never represent a run that has no corresponding durable job, and a rejected queue admission must not leave an orphan run.

Use transaction-aware repository methods or an equivalent single-transaction application boundary. Do not implement a best-effort sequence of independent commits.

### Execution inputs

The worker loads inputs by the immutable manifest's dataset identity, scopes, and evaluation range. It must:
- resolve the exact finalized candle set from PostgreSQL;
- validate quality, chronological continuity, and scope/range boundaries;
- recompute the dataset fingerprint from the canonical input representation and compare it with the manifest;
- reject missing, changed, or ambiguous data rather than silently substituting a different dataset;
- pass validated candles and signals to the existing pure Go portfolio engine.

The manifest currently stores strategy identity and JSON parameters, but there is not yet a production strategy registry/executor that turns candles into `PortfolioSignal` values. The orchestration layer must define a versioned strategy-executor interface and reject unknown strategy ID/version pairs. It must not invent pattern signals or infer structural stops. Production pattern strategy implementations belong to the strategy-research work in M14 unless explicitly scoped earlier.

### Worker execution

`ExecutionPipeline` is the computation boundary for a running manifest. It loads the immutable run, requires the lifecycle to be `running`, resolves the exact registered strategy ID/version, resolves and rechecks the dataset fingerprint, passes source observations to the strategy, and then calls the pure Go portfolio simulator and performance metric calculator. It returns an in-memory simulation/metrics pair and does not persist or mutate run/queue state. Strategy absence, dataset mismatch, invalid execution inputs, and context cancellation fail closed. Funding and borrow inputs are currently empty because the manifest has no external carry-event dataset contract; the pipeline does not infer them from OHLCV.

`backtest.ManagedHandler` adapts this pipeline to `workersupervisor.ManagedJobHandler`. It delegates start, success, failure/retry, and cancellation transitions to the lease-aware application finalizers. The supervisor must not independently complete/fail/acknowledge a managed backtest job; doing so would split the backtest lifecycle from queue state.


The worker must dispatch by a stable job type and schema version. Backtest simulation remains in the Go domain engine; the worker adapter coordinates data loading, strategy execution, simulation, metrics, and finalization. Python remains available for computation tasks that actually have a Python implementation (and later XLSX generation); do not serialize large OHLCV arrays through the generic 1 MiB queue payload or unnecessarily reimplement the Go simulator in Python.

The worker must honor context cancellation and current queue lease ownership. A stale worker must not persist results or terminal lifecycle events.

Before `ExecutionPipeline.Execute` can run, the queue claim must be reflected in the public run lifecycle. `StartFinalizationService` ensures the run is running and verifies the current unexpired queue lease under one caller-owned transaction. The first claim appends queued-to-running; a retry whose latest run event is already running does not append a duplicate event. It locks and verifies the queue lease first, then locks the run state in the same transaction; if lease verification fails, no run event is written and the run remains queued. The lease check deliberately permits an already-persisted cancellation request: the supervisor can observe it on heartbeat and route it through `FailureFinalizationService`, which gives cancellation precedence and atomically finalizes both records. This start transition must not be implemented as an unguarded `AppendStatus` call.

### Read API

The API exposes:
- submit run → `202 Accepted` with run ID and current queued status;
- get run → manifest identity, lifecycle status, timestamps, warnings, and missing-data summary;
- get result → summary plus keyset-paginated persisted ledgers; HTTP never uses the unbounded full-result reconstruction path;
- cancel run → queued cancellation commits the queue terminal state and `queued → cancelled` run event atomically; running cancellation persists a request and returns `202` until the worker acknowledges it. The API never claims that a running computation has stopped merely because the request was accepted.

Handlers perform bounded parsing, validation, application-service calls, and response mapping only. They do not load full candle histories or run calculations.

## Delivery sequence

1. **M13.7.1 — Atomic run submission:** transaction-aware run and queue repository operations; validated submission service; idempotency; rollback and capacity tests.
2. **M13.7.2 — Dataset and strategy execution contracts:** bounded PostgreSQL candle resolver with fingerprint verification; versioned strategy executor interface; deterministic test strategy/fixtures; explicit unsupported-strategy behavior.
3. **M13.7.3 — Worker orchestration and atomic finalization:** Go backtest job executor; metrics calculation; transaction-aware result persistence plus run/queue lifecycle finalization; cancellation, retry, lease-loss, and crash-window tests. M13.7.3.1 provides atomic successful finalization; M13.7.3.2 provides atomic failure/cancellation and retry transitions; M13.7.3.3 provides the in-memory Go computation pipeline; M13.7.3.4.1–M13.7.3.4.3 provide lease-guarded start, supervisor-managed delegation, and the concrete `backtest.execute` handler. PostgreSQL end-to-end acceptance remains outstanding.
4. **M13.7.3.5 — Resource-aware dataset execution bounds:** enforce a conservative default candle budget, configurable worker override under a hard ceiling, and one-job-per-worker execution; document that candle count is not a RAM guarantee.
5. **M13.7.4 — Backtest HTTP API:** submit, status, result, and cancellation endpoints with strict DTOs, bounded JSON, stable errors, and handler tests.
6. **M13.7.5 — PostgreSQL end-to-end acceptance:** exercise atomic submission, the real PostgreSQL queue, worker supervisor, managed handler, dataset resolver, Go simulator/metrics, and atomic result finalizer against deterministic fixture data. Verify successful digest reconstruction, duplicate rejection, retry-then-success without duplicate run-start events, permanent unsupported-strategy failure, and queue/run lifecycle agreement. The cancellation integration suite verifies cooperative acknowledgement and lease-recovery reconciliation. See `docs/domain/backtest-postgres-end-to-end-acceptance.md`.

## Non-goals

- No live exchange trading or exchange account credentials.
- No strategy profitability claims or inferred confidence.
- No strategy parameter search, walk-forward evaluation, or train/test orchestration (M14).
- No XLSX generation in M13.7 (M13.8).
- No Redis, Kafka, microservices, or separate backtest service.
- No large market-data payloads inside queue messages.


### Supervisor-managed job lifecycle delegation

The generic worker supervisor retains polling, lease heartbeat, cancellation observation, shutdown behavior, and metrics. A job type may be registered with a `ManagedJobHandler` when its domain lifecycle cannot use the generic worker-result persistence path.

For a registered managed job type, the supervisor:
1. Calls the handler start transition before computation.
2. Runs domain execution under the supervisor-owned cancellable context.
3. Delegates successful, failed, and requested-cancellation finalization to the handler.
4. Never calls generic queue `Complete`, `Fail`, or `AcknowledgeCancellation` for that job.

The handler receives the complete claimed queue job, including its queue schema version and reference-only payload. It must use the existing lease-aware finalization services and must not persist terminal state after lease loss. Start, success, and failure finalizers acquire locks in queue-then-run order to avoid deadlocks between stale and reclaimed worker attempts. Unregistered non-backtest job types continue through the generic Python worker path; unregistered `backtest.*` types are permanently rejected rather than sent to Python. On shutdown or lease loss, the supervisor cancels execution and leaves the lease to expire; it does not ask the handler to finalize.


### Concrete backtest handler

The worker registers `backtest.execute` with `backtest.ManagedHandler`. The handler validates the queue schema and reference-only payload, starts the run under the current lease, invokes `ExecutionPipeline`, and delegates terminal transitions to the transaction-aware success/failure finalizers. It validates that the returned simulation belongs to the referenced run before allowing success persistence. See `docs/domain/backtest-managed-worker-handler.md` for the payload contract and failure classification.

The execution pipeline accepts only the exact engine identifier `cip-backtest-engine-v1`. The HTTP handler and submission service reject unsupported versions before queue admission; the worker checks again before strategy or dataset resolution. A future incompatible engine must register a distinct implementation/version rather than silently changing this identifier.

The production strategy registry is currently empty by design because concrete pattern strategies are M14 work. The worker therefore has the correct execution and lifecycle wiring, but any submitted strategy without an exact registered implementation is rejected permanently as `UNSUPPORTED_STRATEGY_VERSION`; this is not a successful production-strategy acceptance. External funding/borrow event inputs also remain unavailable in the run manifest and are not inferred from candles.


### Low-resource execution envelope

The supervisor processes one queue job at a time per worker process. Backtest dataset resolution has a global-per-run candle budget: 50,000 by default, configurable through `CIP_BACKTEST_MAX_DATASET_CANDLES`, with an absolute ceiling of 500,000. The resolver applies the limit while reading PostgreSQL rows and the canonical builder enforces the same limit before constructing intermediate dataset representations. A dataset over budget fails explicitly; the worker must not truncate or sample it.

This is a deterministic input-size bound, not a promise of a particular RAM footprint. Running multiple worker processes multiplies concurrency. On low-memory machines, operate one worker process and retain the default budget. Hardware-specific minimum RAM claims require separate measured benchmarks on representative devices; no automatic host-memory detection or cross-process resource scheduler is implemented in this increment. See `docs/domain/backtest-resource-budgets.md`.


### Submission and status API

The first HTTP API increment exposes `POST /api/v1/backtests` and `GET /api/v1/backtests/{run_id}`. Submission accepts a canonical UUID and the immutable reproducibility input; the API computes the canonical input fingerprint and creates the queued manifest plus reference-only queue job through the existing atomic `SubmissionService`. The request body is capped at 1 MiB and unknown fields/trailing JSON are rejected. The supplied run ID is unique; a repeated POST returns conflict rather than claiming idempotent replay. The status endpoint reads and validates the immutable manifest and append-only lifecycle stream. Neither handler reads candles or runs computation.

Result retrieval uses a bounded summary and keyset-paginated trade, equity, carry, and rejection ledgers; the current repository `Get` still reconstructs all child records in memory and must not be exposed directly as a potentially unbounded HTTP response. The cancellation API uses queue-row-first locking, then locks the run row. This matches worker start and terminal finalization lock order. A queued cancellation does not fabricate a running event. A running cancellation only sets the durable queue request flag; the existing worker heartbeat/supervisor path and `FailureFinalizationService` remain responsible for acknowledgement. If lease recovery terminalizes a cancelled queue row after a worker disappears, repeating the cancellation request invokes an idempotent run-state reconciliation so the public lifecycle does not remain stuck at running.


### PostgreSQL end-to-end acceptance evidence

M13.7.5 adds a CI PostgreSQL integration test that starts the actual `workersupervisor.Supervisor` against the real queue repository and dispatches `backtest.execute` through the concrete managed handler. A deterministic fixture instrument and finalized candles are persisted in PostgreSQL; the manifest is fingerprinted from the canonical dataset snapshot. The test covers a successful run, a retryable first-attempt strategy error followed by success, a permanently unsupported strategy, and duplicate run submission. It verifies queue attempt counts, run lifecycle event counts, matching terminal states, and result SHA-256 reconstruction. Cancellation acceptance remains in the dedicated M13.7.4.3 PostgreSQL integration test. This evidence validates orchestration, not production strategy behavior, performance, or hardware resource targets.
