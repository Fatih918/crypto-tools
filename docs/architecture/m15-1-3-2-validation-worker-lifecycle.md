# M15.1.3.2 — Lease-bound validation evaluation worker

## Queue contract

The worker accepts only the persisted reference envelope produced by M15.1.3.1:
- `experiment_id`
- `evaluation_id`
- `manifest_schema_version`

Unknown fields, caller-supplied ranges, M13 inputs, and correlation-ID mismatches are rejected.

## Trust and run binding

Every worker lease re-reads the evaluation manifest through the integrity-verifying validation repository. The M13 reproducibility input and fingerprint are derived from that immutable manifest; no queue payload fields can override them.

The worker persists one immutable `(experiment_id, evaluation_id) -> (job_id, run_id)` binding. Run creation, binding insertion, queue lease verification, and the first running transition share one PostgreSQL transaction. A reclaimed lease must resolve to the same job, fingerprint, role, and M13 run. Conflicting bindings fail closed.

A partial unique index allows at most one `final_test` run per experiment, regardless of protocol fingerprint. This prevents creating another final-test execution by minting a second protocol.

## Lifecycle

- Start: verify the active queue lease, integrity-resolve the manifest, bind or reuse the M13 run, and ensure the run is running.
- Success: persist M13 results, append the succeeded run event, append validation execution evidence, and complete the queue job in one transaction.
- Retryable failure: requeue the same queue job and retain the same running M13 run for the next lease.
- Permanent/exhausted failure: fail the queue job and M13 run atomically.
- Cancellation: cancellation wins over retry and atomically cancels the queue job and M13 run.
- Execution events are append-only and keyed by queue attempt; repeated Start calls within one lease do not duplicate the start event.

The worker does not mutate immutable protocol, manifest, or submission-attempt records. The public protocol/manifest/submission HTTP contract remains M15.1.3.3.
