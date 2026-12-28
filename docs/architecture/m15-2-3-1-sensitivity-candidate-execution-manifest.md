# M15.2.3 — Sensitivity candidate execution lifecycle

## Scope

This is one end-to-end milestone, not three independently merged sub-PRs. It connects M15.2.2 immutable sensitivity persistence to the existing M13 execution pipeline.

## Canonical candidate execution identity

Each candidate receives a deterministic manifest derived from the persisted sensitivity plan and immutable parent experiment plan. It binds:
- candidate ID and ordinal;
- sensitivity, selection-artifact, source-plan, and dataset fingerprints;
- exact validation usable range;
- complete M13 reproducibility input and input fingerprint;
- stable execution ID and manifest fingerprint.

The worker does not accept caller-supplied M13 inputs or ranges. It integrity-reads the stored sensitivity plan and manifest and reconstructs the manifest from canonical source artifacts on every lease.

## Dispatch contract

A candidate dispatch creates one bounded queue job with only four references: experiment ID, sensitivity fingerprint, candidate ID, and manifest schema version. The payload contains no parameters, ranges, strategy configuration, metrics, or M13 input.

The immutable execution manifest is persisted before queue admission. The candidate manifest row is locked while dispatch history is checked and updated. Queue admission and the accepted/failed dispatch attempt are committed in one transaction. A queue-capacity failure is recorded as a failed attempt after rolling back the queue savepoint. Replaying an accepted dispatch returns the exact existing job; it must not create duplicate work.

## Worker and M13 run binding

The worker validates the exact reference envelope and resolves the immutable parent plan, strategy definition, sensitivity plan, and execution manifest. It verifies the manifest digest and canonical reconstruction before creating work.

The first active lease atomically:
1. asserts queue lease ownership;
2. inserts one immutable candidate-to-M13-run binding;
3. creates the M13 run using the exact candidate input;
4. verifies the persisted input fingerprint;
5. moves the M13 run to running;
6. appends a start event.

The unique candidate binding ensures lease reclaim reuses the same M13 run and rejects a different job or input. Queue attempt number is event metadata, not execution identity.

## Finalization

Success stores M13 result records, reads the persisted result fingerprint, appends the M13 succeeded status, appends candidate execution evidence, and completes the queue job in one PostgreSQL transaction.

Retryable failure requeues the same job and retains the same M13 run. Permanent/exhausted failure and cancellation atomically transition both queue and M13 run. Execution events are append-only and unique by job, queue attempt, and event type.

## Data isolation and non-goals

- Candidate input is always narrowed to the sensitivity plan's validation usable range.
- The selected baseline is referenced as evidence and is never rerun.
- Final-test windows and final-test artifacts are never queried or executed.
- No pairwise interactions, full Cartesian grid, adaptive search, or stability classification.
- No new queue backend; use the existing PostgreSQL-backed compute queue.
- No live trading or exchange execution.

## Acceptance requirements

- Deterministic manifest and tamper rejection.
- PostgreSQL persistence, digest verification, normalized-column checks, and append-only mutation rejection.
- Strict reference-only queue payload and idempotent accepted dispatch.
- Queue-full rollback with durable failed dispatch attempt.
- Missing/tampered source artifact rejection before M13 run creation.
- Lease ownership enforcement and one candidate-to-run binding.
- Lease reclaim reuses the exact run.
- Retry, permanent failure, cancellation, and success finalize queue/run/evidence atomically.
- No final-test execution path.


## HTTP dispatch entry point (follow-up)

The candidate execution lifecycle is submitted through:

`POST /api/v1/experiments/{experiment_id}/parameter-sensitivity/{sensitivity_fingerprint}/candidates/{candidate_id}/dispatch`

The request body is empty or contains only `max_attempts` (bounded to 100). Experiment, sensitivity, and candidate identities are path references. The handler does not accept M13 input, strategy parameters, evaluation ranges, metrics, or queue priority. The application service rebuilds the candidate manifest from the immutable persisted parent plan and sensitivity artifact before queue admission.

A newly admitted job returns HTTP 202; an identical accepted replay returns HTTP 200 with the original queue job reference. Queue saturation returns HTTP 429. Responses are marked `private, no-store`.

PostgreSQL acceptance is being extended in PR #259. Its lifecycle fixture uses real immutable M14 selection evidence and persisted M15 sensitivity artifacts, then exercises queue-full rollback, accepted replay, lease ownership, retry/reclaim, success, permanent failure, cancellation, and the validation-only M13 input range. These checks must pass on the exact PR head before M15.2.3 can be closed.
