# Backtest managed worker handler

## Responsibility

`backtest.ManagedHandler` adapts the application execution pipeline and the three transaction-aware lifecycle services to `workersupervisor.ManagedJobHandler`.

The supervisor remains responsible for claiming, lease heartbeats, cancellation observation, shutdown, and worker metrics. The managed handler owns the domain execution boundary and delegates every durable lifecycle transition to the corresponding finalization service.

## Queue contract

The handler accepts only:

- Job type: `backtest.execute`
- Queue schema: `cip.backtest.execute.v1`
- Payload keys: exactly `run_id` and `manifest_schema_version`
- `run_id`: non-empty canonical string
- `manifest_schema_version`: integer equal to the current run-manifest schema version (1)

The queue payload contains references only. Candle data, strategy output, and simulation results are resolved or computed by the worker and are never embedded in the queue message.

Unknown `backtest.*` job types must not be sent to the generic Python worker. The supervisor marks such queue items as permanently failed with `UNSUPPORTED_BACKTEST_JOB_TYPE`.

## Lifecycle

1. `Start` validates the queue contract and invokes `StartFinalizationService`. The first attempt appends queued-to-running only while the current worker owns an active queue lease; a retry with an already-running run preserves the original event and verifies the new lease without appending a duplicate transition.
2. `Execute` loads the immutable running manifest, resolves the exact strategy ID/version and fingerprint-verified finalized candle dataset, then executes the Go portfolio simulator and performance metric engine.
3. `FinalizeSuccess` accepts only an `ExecutionOutput` for the same run ID and delegates to `SuccessFinalizationService`. Result rows, the succeeded run event, and queue completion commit in one transaction under the lease.
4. `FinalizeFailure` delegates the structured error and retry delay to `FailureFinalizationService`. Retryable failures may requeue the queue job while the run remains running; the next claim can resume that run without attempting an illegal running-to-running transition. Exhausted/permanent failures terminate both lifecycles atomically.
5. `FinalizeCancellation` delegates a non-retryable cancellation reason. The queue repository gives a persisted cancellation request precedence and the handler requires the resulting queue state to be `cancelled`.

No handler method writes queue rows or run lifecycle events directly.

## Failure classification

The handler marks malformed queue contracts, unknown strategy ID/version, run-state mismatch, and dataset identity/fingerprint/scope/size violations as permanent. Other execution errors are retryable by default. The supervisor passes the classification to the failure finalizer without replacing it with a generic worker error.

A lease-loss error during start/finalization is not converted into a queue failure by the handler; stale workers must not write lifecycle state.

## Strategy availability boundary

The worker executable registers the managed handler with an initially empty strategy registry. This is intentional: production strategy implementations are M14 scope and no placeholder strategy is fabricated. Until an exact strategy ID/version is registered, the job fails closed with `UNSUPPORTED_STRATEGY_VERSION`. This increment wires the real computation and lifecycle path; it does not claim that a production pattern strategy is available yet.

Funding and borrow events also remain explicit inputs. The current run manifest has no source-backed carry-event dataset, so the execution pipeline passes empty event lists rather than inferring funding or borrow costs from OHLCV candles.


## Transaction lock ordering

Every managed finalization transaction locks/verifies the queue job row before locking the backtest run/result rows. Start, success, and failure finalization therefore share queue-then-run ordering. Success checks lease ownership before inserting result rows; its later completion call revalidates the lease/cancellation state in the same transaction. This prevents a stale worker holding the run lock while a reclaimed worker holds the queue lock.
