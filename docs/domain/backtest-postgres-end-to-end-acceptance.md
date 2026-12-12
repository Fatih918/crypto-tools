# PostgreSQL backtest end-to-end acceptance

## Scope

M13.7.5 validates the real PostgreSQL-backed execution path without registering a production strategy. The test-only strategy executors are deterministic fixtures; they do not represent a supported user-facing strategy or profitability evidence.

The acceptance test runs against the CI PostgreSQL service through `CIP_TEST_DATABASE_URL` and exercises:

1. Insert a canonical instrument and finalized OHLCV fixture into PostgreSQL.
2. Build the expected canonical dataset fingerprint from that fixture.
3. Submit immutable run manifests through `SubmissionService`; the manifest and reference-only queue job are committed atomically.
4. Reject a duplicate run ID without creating a second queue entry.
5. Run the actual `workersupervisor.Supervisor` with the PostgreSQL queue repository and registered `backtest.execute` managed handler.
6. Resolve candles from PostgreSQL, recompute and compare the dataset fingerprint, execute the exact registered test strategy, simulate the portfolio, and calculate metrics.
7. Persist result rows, append the succeeded lifecycle event, and complete the queue under the lease-guarded success transaction.
8. Reconstruct the persisted result and verify its stored SHA-256 digest through `BacktestResultRepository.Get`.

## Acceptance cases

- **Successful execution:** one queue attempt reaches `succeeded`; the run reaches `succeeded`; the persisted result has a non-empty result fingerprint and equity observations; full result reconstruction verifies the digest.
- **Retry then success:** a deterministic test strategy fails once with a retryable error and succeeds on its second attempt. The queue records two attempts; the run remains running across retry and receives only one running event before its succeeded event.
- **Permanent strategy failure:** a manifest referencing an unregistered strategy ID/version fails closed after one attempt. The queue and run both reach `failed`; no result snapshot is written.
- **Duplicate submission:** reusing the same run ID is rejected and the idempotency-scoped queue entry count remains one.
- **Cancellation:** the dedicated cancellation PostgreSQL integration test covers queued cancellation, cooperative running cancellation and worker acknowledgement, retry-window cancellation, idempotency, and expired-lease reconciliation. The supervisor unit suite separately covers heartbeat-driven cancellation delegation. These tests run in the same Go CI workflow.

## What this does not prove

- No production strategy is registered by this test; production strategy implementations remain M14 scope.
- The fixture is intentionally tiny and deterministic. It is not a throughput, large-history, or low-memory benchmark.
- External funding and borrow event datasets are not part of the manifest and are not inferred from OHLCV.
- The acceptance test validates the application/queue/supervisor/worker-handler path in-process. It does not launch a second OS worker executable or exercise deployment packaging.
- Live exchange trading is out of scope.

## Run locally

Set `CIP_TEST_DATABASE_URL` to a dedicated disposable PostgreSQL database, then run:

```bash
go test ./internal/application/backtest -run 'TestPostgresBacktestWorkerEndToEndAcceptance|TestCancellationServicePostgresAtomicQueuedAndCooperativeRunning' -count=1 -v
```

The tests apply migrations and truncate only `cip.compute_jobs` while holding the shared integration advisory lock. Use a dedicated test database; never point these tests at a database containing user or production data.
