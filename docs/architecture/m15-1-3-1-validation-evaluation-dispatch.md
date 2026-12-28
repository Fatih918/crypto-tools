# M15.1.3.1 — Atomic validation evaluation dispatch

## Purpose

This increment connects an already-persisted validation evaluation manifest to the durable PostgreSQL queue. It does not accept caller-supplied M13 inputs, ranges, metrics, or run manifests.

## Admission contract

`ValidationEvaluationDispatchService.Submit` accepts only:

- the parent experiment ID;
- the persisted evaluation ID;
- a UTC admission timestamp;
- bounded queue priority and retry count.

The service integrity-reads the manifest through `ExperimentValidationRepository.GetManifest`, which verifies the JSONB digest, normalized columns, parent protocol, domain fingerprint, and binding to the immutable experiment plan. It validates the derived M13 input and supported engine/carry assumptions before admission.

The queue payload is reference-only and contains exactly `experiment_id`, `evaluation_id`, and `manifest_schema_version`. Market data and M13 inputs are never copied into the queue.

## Atomicity and idempotency

The service locks the immutable manifest row to serialize logical submission attempts. Queue admission and the append-only attempt record share one transaction:

- accepted admission records the exact queue `job_id` in the attempt payload and normalized column;
- queue-admission rejection rolls back to a savepoint, records a stable failure code, and commits the failed attempt without leaving a queue job;
- accepted replay returns the already-bound job and does not create another attempt or queue item;
- a later submission is permitted only after a prior admission attempt was recorded as failed.

Migration `000028_bind_validation_attempts_to_queue_jobs` adds a nullable UUID job reference and unique index for non-null references. The reference is intentionally not a foreign key: queue retention/reset must not mutate or delete immutable audit history. The job ID participates in the attempt fingerprint and is cross-checked on integrity reads. Historical M15.1.2 accepted records without job references remain readable but cannot be silently dispatched again.

## Scope boundary

This is the dispatch/admission layer only. It does not register a worker handler, create or execute M13 run manifests, finalize queue/run lifecycle, expose public HTTP endpoints, or claim that an accepted queue job has run successfully. Those are M15.1.3.2 and M15.1.3.3.

The worker layer must re-resolve the persisted manifest and enforce one-time final-test execution across all protocols for an experiment before creating an M13 run.
