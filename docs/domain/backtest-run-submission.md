# Atomic backtest run submission

## Contract

`SubmissionService.Submit` creates the immutable queued run manifest and its durable compute job inside one PostgreSQL transaction.

The job contract is:
- type: `backtest.execute`
- schema: `cip.backtest.execute.v1`
- idempotency key: `backtest:<run_id>`
- payload: `run_id` and `manifest_schema_version` only

Market candles, signals, and result data must never be embedded in the queue payload. The worker resolves those inputs from the immutable manifest.

## Transaction ownership

The application service owns the transaction. It calls:
- `BacktestRunRepository.CreateInTx` to insert the immutable manifest and initial queued lifecycle event;
- `jobs.Repository.EnqueueInTx` to apply queue capacity admission and insert the compute job.

Neither repository method commits or rolls back the caller's transaction. A queue admission error (including queue capacity) rolls back the run manifest and lifecycle event. A run insert error prevents queue admission. The service commits only after both operations succeed.

The existing standalone `Create` and `Enqueue` methods retain their own transaction behavior for existing callers.

## Limits and behavior

- New runs must be queued manifests with valid reproducibility fingerprints.
- A non-empty correlation ID is required; PostgreSQL validates its UUID representation.
- Queue max-attempts and payload bounds are enforced by the queue repository.
- Queue capacity is checked under the existing transaction-scoped advisory lock.
- Duplicate run IDs return the existing run conflict. Queue idempotency is additionally scoped to the job type and run ID.
- This increment does not claim that submission is safely repeatable after an ambiguous network failure; the API idempotency-key contract will be defined with M13.7.4.

## Validation

The PostgreSQL integration test verifies:
1. a submission commits both the queued manifest and queue job;
2. the job type/schema and reference-only payload are correct;
3. a full queue rejects a second submission;
4. the rejected submission leaves no orphan backtest run.

The test uses `CIP_TEST_DATABASE_URL` and the shared integration advisory lock. It truncates only `cip.compute_jobs` in the dedicated test database; backtest run fixtures use unique IDs and remain append-only.
