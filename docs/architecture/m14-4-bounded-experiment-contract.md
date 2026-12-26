# M14.4 — Bounded parameter experiment contract

## Status

Architecture contract for M14.4. The bounded domain plan, immutable PostgreSQL persistence, idempotent submission/queue dispatch, leased start, transactional finalization, managed handler, retry/permanent-failure/cancellation lifecycle, PostgreSQL supervisor acceptance, and production `apps/worker` registration are implemented for the current finite-grid scope (through PR #196). Random, Bayesian, adaptive, and AI-generated search remain out of scope. The separate M14.5 final-test handler is not registered in production; see `docs/roadmap/implementation-roadmap.md` for its remaining gates.

## Purpose

Run controlled, reproducible parameter experiments against an exact registered strategy implementation and the existing M13 execution pipeline. The experiment layer schedules and records trials; it must not implement a second backtest engine or reinterpret trade accounting.

## Immutable experiment definition

An experiment definition must bind:

- a stable experiment schema ID and version;
- exact strategy ID/version and exact implementation ID;
- a canonical, validated parameter grid whose values are normalized through the M14.1 strategy definition;
- immutable dataset identity/fingerprint, instrument scope, and UTC evaluation range;
- identical execution, fee, spread, slippage, and supported carry assumptions for every comparable trial;
- engine, metric, and experiment-runner versions;
- explicit maximum trial count, per-trial dataset bound, total experiment dataset budget, and maximum parallel workers;
- a deterministic ordering rule for enumerating parameter combinations.

The definition is immutable after submission. Any change to the grid, strategy implementation, data, range, execution assumptions, or resource budget creates a different experiment fingerprint.

## Canonical parameter grid

- Grid dimensions must name declared strategy parameters only.
- Every value must pass the exact strategy schema's type, enum, and inclusive-bound validation.
- Values are normalized before fingerprinting; semantically identical normalized configurations must not create duplicate trials.
- The Cartesian product is counted with overflow-safe arithmetic before any trial is materialized.
- Reject an experiment whose combination count exceeds the configured hard maximum. Never silently truncate, sample, or reorder the requested grid.
- Enumerate combinations in stable parameter-name order and stable declared value order. Persist the ordinal and canonical parameter JSON for every trial.
- M14.4 v1 supports an explicit finite grid only. Random, Bayesian, adaptive, and AI-generated search are out of scope until separately specified and versioned.

## Trial lifecycle and complete accounting

Each enumerated configuration receives a durable trial record before execution. At minimum retain:

- experiment ID/fingerprint and deterministic trial ordinal/ID;
- exact strategy and implementation identities;
- normalized parameter JSON and parameter fingerprint;
- dataset fingerprint, scope, range, and execution-assumption fingerprint;
- queued/running/succeeded/failed/rejected/cancelled terminal state;
- attempt count, timestamps, bounded error classification, and source M13 run ID when created;
- result fingerprint and summary reference only when an M13 result is successfully persisted.

Rejected configurations are recorded as rejected rather than disappearing. Runtime failures remain failed or retryable according to a fixed classification policy. Cancellation records every not-yet-started trial as cancelled and requests cooperative cancellation for running M13 jobs. A trial is never deleted or overwritten by a retry; attempts and terminal transitions are append-only/auditable.

The experiment is complete only when every enumerated trial has a terminal state. Partial completion must be represented explicitly and must never be reported as a complete experiment.

## Idempotency, retry, and concurrency

- Submission is idempotent on the immutable experiment fingerprint and caller idempotency key; duplicate submission returns the existing experiment.
- A unique constraint prevents duplicate trial identity within an experiment.
- Trial claim/lease ownership must be atomic and compatible with the existing durable PostgreSQL queue.
- Retries reuse the same trial identity and immutable inputs, increment attempt metadata, and must not create a second logical trial or duplicate successful M13 result.
- Worker concurrency is bounded by both experiment policy and global worker capacity. No per-experiment fan-out may bypass global admission control.
- Cancellation is cooperative, durable, idempotent, and lease-aware. Stale workers cannot finalize trials.
- A failed or cancelled experiment retains all trial records and any completed results.

## Resource and low-device policy

- Enforce the trial-count limit before creating trial rows.
- Enforce dataset candle limits before M13 resolution and again at the experiment boundary.
- Bound queued work, active trials, database page sizes, and retained error/output metadata.
- Do not load the full grid, all trial results, or candle histories into memory. Enumerate and read using bounded pages/keyset pagination.
- Default parallelism is one trial per experiment worker; higher concurrency requires explicit operator configuration and remains capped by global worker capacity.
- A resource limit rejection is visible and auditable; no silent downsampling or partial dataset substitution.
- These are deterministic input/concurrency bounds, not a measured RAM guarantee. Hardware certification remains M19.

## Comparability and research integrity

- All trials in one experiment use the same dataset snapshot, date range, universe policy, engine/metric versions, and execution assumptions.
- Parameter changes are the only permitted independent variable in a comparable grid.
- Persist every attempted configuration, including losing, rejected, failed, and cancelled trials. Never publish only the best trials.
- Do not rank by win rate alone. M14.4 stores trial outcomes; M14.6 owns statistically honest comparison/reporting.
- M14.4 is in-sample exploration only. It must not label any trial out-of-sample or claim predictive validity. M14.5 defines chronological splits, purge, and embargo.

## Proposed implementation increments

1. **M14.4.1 — Experiment domain contracts:** immutable experiment identity/definition, grid normalization/counting, deterministic trial enumeration, fingerprints, bounded policy, and validation tests. No persistence or execution.
2. **M14.4.2 — PostgreSQL persistence:** experiment and trial schema, append-only lifecycle/attempt records, uniqueness/idempotency, bounded repositories, and transaction tests.
3. **M14.4.3 — Experiment submission and orchestration:** atomic experiment + trial creation, bounded queue admission, deterministic reference-only per-trial queue dispatch, and idempotent submission; M14.4.4 owns worker-side M13 run creation. M14.4.3.1 reconstructs exact M13 inputs from persisted base inputs and normalized trial parameters. M14.4.3.2 persists caller idempotency keys atomically with immutable experiment/trial records. M14.4.3.3 admits one reference-only queue job per trial in the same transaction, reusing the global queue's serialized pending-job limit.
4. **M14.4.4 — Worker lifecycle:** bounded claims/concurrency, lease-safe retries/finalization, cancellation propagation, and complete terminal accounting.
5. **M14.4.5 — End-to-end acceptance:** real PostgreSQL queue/worker runs multiple parameter trials through M13, including failure, retry, cancellation, duplicate submission, and reproducible result verification.

## M14.4 acceptance

- The exact finite grid is fully counted and bounded before execution.
- Every combination has one durable logical trial record, regardless of outcome.
- Every successful trial references an immutable M13 run and result fingerprint.
- Duplicate submission and retries cannot duplicate logical trials or successful results.
- Cancellation and worker loss are recoverable without losing trial accounting.
- Comparable trials share all non-parameter assumptions and dataset identity.
- Real PostgreSQL worker acceptance proves the full path.
- No profitability, out-of-sample, or live-trading claim is made.


## M14.4.1 implementation status

The domain-only implementation is being delivered in `internal/experiment`. It binds each trial to the exact M14.1 strategy identity and implementation ID, normalizes every full parameter configuration through the registered strategy definition, fingerprints each immutable M13 input, and derives deterministic trial IDs from the experiment fingerprint and ordinal. Grid dimensions are sorted by parameter name while each dimension's declared value order is preserved. The Cartesian product and aggregate dataset candle budget are checked before trial enumeration. Hard limits cap trials, per-trial candles, total candle evaluations, and parallel worker policy. This increment adds no persistence, API, queue dispatch, or backtest execution; those belong to M14.4.2 onward.


## M14.4.2 persistence implementation

The PostgreSQL persistence layer is implemented in migration `000009_create_experiments` and `internal/platform/database/experiment_repository.go`.

- The immutable experiment row stores the canonical plan payload, plan fingerprint, exact strategy/implementation identity, dataset fingerprint/count, resource limits, and the base `BacktestReproducibilityInput` required to reconstruct each M13 trial.
- Every bounded trial is inserted in the same transaction, with a unique ordinal and normalized-parameter fingerprint per experiment.
- Every trial receives an initial `queued` event. Lifecycle/attempt events are append-only and are the source of truth; retries append a new `running` event with the next attempt number rather than overwriting prior attempts.
- Database triggers reject updates/deletes to experiment definitions, trial records, and trial events.
- Repository creation is atomic: a failure inserting any trial or initial event rolls back the experiment and all sibling trials.
- The plan is bounded by M14.4.1's hard limit of 256 trials; `Get` returns the bounded plan payload rather than loading an unbounded result set.
- `Plan.InputForTrial(ordinal)` clones the persisted base input, substitutes only that trial's normalized strategy parameters, validates the reconstructed M13 input, and verifies its SHA-256 fingerprint against the immutable trial record. A worker can therefore reconstruct the exact input from experiment/trial references without placing large input payloads in queue messages.

This increment does not add an HTTP endpoint, idempotent client submission key, queue admission, worker claims/leases, automatic retries, cancellation orchestration, or M13 execution. Those remain M14.4.3 onward. PostgreSQL acceptance tests require the disposable `CIP_TEST_DATABASE_URL` CI database; no local database result is implied by this document.


## M14.4.3.2 — Idempotent submission persistence

Migration `000010_create_experiment_submission_keys` adds an append-only mapping from a caller-supplied idempotency key to the immutable experiment ID and plan fingerprint.

- The repository serializes concurrent requests for the same key with a transaction-scoped PostgreSQL advisory lock.
- First submission creates the experiment definition, every trial, each initial queued event, and the idempotency mapping in one transaction.
- A repeat with the same key and plan fingerprint returns the original experiment ID without inserting duplicate trial rows.
- Reusing the same key with a different plan fingerprint fails with an explicit idempotency conflict.
- The key is bounded to 1–200 characters and stored without user/account identity because the current product boundary is single-user/local; authenticated multi-user key scoping must be added with the authentication boundary.
- The immutable key mapping cannot be updated or deleted.

This increment adds no HTTP endpoint or compute queue jobs. Queue admission and per-trial M13 job dispatch are separate subsequent steps; therefore a successful idempotent persistence call means the experiment is durably recorded, not that execution has started.


## M14.4.3.3 — Atomic bounded trial queue dispatch

The application submission service is implemented in `internal/application/experiment/submission.go`.

- A single PostgreSQL transaction persists (or resolves) the idempotent experiment, then admits one durable compute job per trial.
- Each job uses the fixed type `experiment.trial.execute` and schema `cip.experiment.trial.execute.v1`.
- Queue payloads contain references only: experiment ID, trial ID, and ordinal. The immutable plan and M13 inputs are not copied into queue messages.
- Per-trial idempotency keys are deterministic from experiment ID and trial ID. Repeated submission returns the original experiment and original queue job IDs.
- Repeated submissions dispatch from the persisted immutable plan, not caller-supplied trial data.
- Admission reuses `jobs.Repository.EnqueueInTx`, including its transaction-scoped global admission lock and configured pending-job ceiling. Every enqueue participates in the same transaction; if any trial cannot be admitted, the experiment, idempotency mapping, all trial rows, and all sibling jobs roll back together.
- The queue limit is global across queued/running compute jobs. It is not a separate experiment-only quota.
- The service is not exposed through an HTTP route in this increment. The current worker does not yet register an experiment trial handler; do not enable a producer until M14.4.4 deploys that handler. This increment only establishes atomic durable dispatch, not execution.
- PostgreSQL integration tests verify deterministic idempotent dispatch, reference-only payloads, and all-or-nothing rollback when capacity is insufficient.



## M14.4.4.2 — Atomic terminal trial persistence primitives

`internal/platform/database/experiment_trial_finalization.go` adds transaction-aware primitives for terminal trial accounting.

- `LockRunningTrialInTx` locks the immutable trial row and verifies the latest event is the expected running attempt bound to the exact M13 run ID. Callers must acquire the queue lease first; the resulting lock order is queue -> trial -> run.
- `AppendTerminalEventInTx` appends only succeeded, failed, or cancelled events for the same currently running attempt and bound run. It rejects stale attempts, mismatched run IDs, invalid terminal types, non-monotonic timestamps, missing failure codes, and success events without a lowercase SHA-256 result fingerprint.
- `BacktestResultRepository.ResultFingerprintInTx` exposes the immutable persisted result digest inside the caller's transaction, so a future success finalizer can bind the experiment trial to the exact M13 result without trusting caller-supplied digests.
- PostgreSQL integration coverage exercises an atomic terminal failure across queue state, M13 run lifecycle, and experiment trial event.

This increment supplies persistence primitives only. It does not yet add the application-level managed handler, success/failure finalization service, worker registration, or cancellation orchestration. Those remain subsequent M14.4.4 work; the experiment job type must remain unregistered until those paths are integrated.

## M14.4.4.1 — Atomic trial start and M13 run binding

`internal/application/experiment.TrialStartService` establishes the worker-side start boundary without registering a worker handler or exposing a producer route.

- The service validates the leased queue job through `jobs.Repository.AssertLeaseInTx` before changing trial state.
- It loads the persisted immutable plan and verifies the exact trial ID/ordinal pair. Caller-supplied parameters are never accepted.
- `Plan.InputForTrial` reconstructs the M13 input and verifies its fingerprint before a run can be created.
- A single transaction appends the trial `running` event, creates the immutable M13 run manifest and initial lifecycle event, transitions the M13 run to `running`, and commits only while the queue lease remains valid.
- A retry that finds an already-running trial reuses its recorded M13 run ID. The run's indexed input fingerprint is checked against the reconstructed trial input before reuse.
- A retry after an explicitly recorded trial failure creates a new M13 run and appends the next trial attempt. Prior trial events and M13 runs remain immutable.

This increment only establishes atomic start and run binding. It does not execute the M13 pipeline, finalize trial success/failure, propagate cancellation, or register `experiment.trial.execute` in the worker supervisor. Those remain subsequent M14.4.4 increments. The worker must not be enabled until all managed lifecycle paths are wired and acceptance-tested.


## M14.4.4.3 — Atomic application trial finalization

`internal/application/experiment.TrialFinalizationService` composes the existing M13 repositories and queue transaction primitives.

- Successful finalization verifies the active queue lease, locks the exact running trial attempt, persists the M13 result, reads the persisted result fingerprint, appends the M13 succeeded event, appends the trial succeeded event with that exact digest, and completes the queue job in one transaction.
- Failure finalization first transitions the queue under its lease. A retryable failure that remains eligible for retry requeues the job and leaves the trial attempt and M13 run running so the next lease resumes the same run. Exhausted/permanent failures append both the M13 failed event and trial failed event in the same transaction.
- If a cancellation request is already persisted, the queue repository gives cancellation precedence; the service appends both M13 cancelled and trial cancelled events instead of failure.
- All finalization paths preserve queue -> trial -> M13 run lock ordering. Caller-owned transactions are committed only after every corresponding durable write succeeds.
- PostgreSQL success acceptance verifies queue completion, terminal M13 run state, persisted result reconstruction, and a trial event bound to the stored result digest.

This increment adds application finalization services only. It does not register the experiment job type or execute the M13 pipeline from an experiment worker; the next increment owns the managed handler and full retry/cancellation worker integration.


## M14.4.4.4 — Managed experiment trial handler

`internal/application/experiment.ManagedHandler` adapts the experiment lifecycle services to `workersupervisor.ManagedJobHandler`.

- It accepts only `experiment.trial.execute` with schema `cip.experiment.trial.execute.v1` and an exact three-field reference payload: experiment ID, trial ID, and ordinal. It rejects extra fields, non-canonical IDs, and fractional/negative ordinals.
- `Start` delegates to `TrialStartService`, which verifies the current lease and resolves the immutable trial input/run binding. The handler retains only the lease-local `TrialStart` identity, never the M13 input or candle dataset.
- `Execute` invokes the existing M13 `ExecutionPipeline` using the bound run ID. It does not implement a second strategy, simulator, or metrics engine.
- `FinalizeSuccess`, `FinalizeFailure`, and `FinalizeCancellation` delegate to `TrialFinalizationService`. Retry clears only the in-memory lease binding; the durable running trial and M13 run remain available for a later lease to resume.
- Worker supervisor now fails unregistered `experiment.*` jobs closed instead of forwarding them to the generic Python executor. Existing backtest fail-closed behavior is preserved.

This increment deliberately does not register the handler in `apps/worker`. Registration requires the next PostgreSQL acceptance increment to prove the complete experiment queue -> trial start -> M13 execution -> atomic success/failure/cancellation lifecycle using the real worker supervisor. Until then, experiment jobs cannot accidentally execute through Python.


## M14.4.5.1 — Multi-trial PostgreSQL success acceptance

The experiment-package PostgreSQL acceptance test builds a four-trial finite grid from two distinct values for each of two parameters. It uses a test-only strategy definition/executor and a dedicated finalized-candle fixture; the production inverse-head-and-shoulders v1 definition and registry remain unchanged.

The test submits the plan through the durable experiment submission service, starts the real worker supervisor with the experiment managed handler, and routes each trial through the real M13 PostgreSQL dataset resolver, execution pipeline, portfolio simulator, metrics calculator, result repository, and atomic trial finalizer. The synthetic executor emits an empty signal set deliberately: this proves the orchestration and result lifecycle without manufacturing a trading edge or performance claim.

Assertions cover:
- exactly four distinct trial queue jobs admitted from the immutable plan;
- every job reaches succeeded exactly once on its first attempt;
- the test-only strategy executor is invoked once per trial and the generic Python executor is never used;
- each trial has one running event and one succeeded terminal event;
- every succeeded trial is bound to a persisted M13 run ID and SHA-256 result fingerprint;
- each M13 run is succeeded and retains the exact immutable dataset fingerprint.

This is the positive-path, multi-trial acceptance slice only. Retry, permanent failure, and requested cancellation still require end-to-end PostgreSQL worker acceptance before M14.4.5 can be called complete. The experiment handler remains intentionally unregistered in `apps/worker` until those lifecycle cases pass. This test is infrastructure evidence, not strategy validation or profitability evidence.


## M14.4.5.2 — Retry lifecycle PostgreSQL acceptance

A dedicated PostgreSQL worker acceptance test injects one transient failure at the managed pipeline boundary, then delegates the retry to the real M13 execution pipeline. It verifies that the durable queue is claimed exactly twice while the experiment trial remains within one domain attempt: the trial has one running event and one succeeded event, no terminal failed event, and both worker claims use the same bound M13 run ID.

The second execution reaches the real strategy executor, portfolio simulator, metrics calculator, result persistence, and atomic success finalizer. The resulting M13 run retains the original immutable dataset fingerprint and the successful trial event stores its result digest. The fault injection is test-only and does not alter production strategy or worker behavior.

This covers retryable execution recovery only. Permanent failure and requested cancellation still require end-to-end PostgreSQL worker acceptance; the production worker registration gate remains closed.


## M14.4.5.3 — Permanent failure and requested cancellation PostgreSQL acceptance

The terminal lifecycle acceptance test runs both scenarios through the real PostgreSQL queue, worker supervisor, managed experiment handler, trial-start service, and atomic finalization service.

- Permanent failure injects a classified non-retryable execution error. It verifies the queue job is failed after one claim, the M13 run is failed, and exactly one terminal trial event records the same failure code.
- Requested cancellation blocks execution until the durable queue cancellation request is observed by the worker heartbeat. It verifies cooperative context cancellation and atomic cancelled states for the queue job, M13 run, and experiment trial.
- Both scenarios use a test-only strategy definition and finalized-candle fixture. They do not modify production strategy behavior or claim profitability.

Together with M14.4.5.1 multi-trial success and M14.4.5.2 retry recovery, this closes the PostgreSQL worker lifecycle acceptance matrix. The next increment registers the same PostgreSQL-backed handler factory in the production `apps/worker` executable.


## M14.4.6 — Production worker registration

`apps/worker` now constructs the experiment handler through `experiment.NewPostgresManagedHandler`, using the production M13 execution pipeline and PostgreSQL pool. The handler is registered under the exact `experiment.trial.execute` job type in `workersupervisor.Config.ManagedHandlers`.

The shared factory constructs `TrialStartService` and `TrialFinalizationService` from the worker's PostgreSQL pool and binds both terminal finalization interfaces to the same service instance. The existing supervisor continues to own claims, leases, heartbeats, cancellation, retry scheduling, and shutdown. Experiment trial execution reuses the existing M13 pipeline; the generic Python executor is not used for this job type.

The three PostgreSQL worker acceptance scenarios (multi-trial success, retry recovery, and permanent failure/cancellation) now construct the handler through this same production factory before running the real `WorkerSupervisor`. This verifies the dependency composition used by `apps/worker` as well as the end-to-end lifecycle. Production registration is implemented; CI remains the acceptance authority for this change.
