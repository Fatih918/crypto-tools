# Backtest atomic successful finalization

## Purpose

A successful worker execution must not expose a succeeded run without a durable result, or a succeeded queue job while the run is still non-terminal. M13.7.3.1 adds transaction-aware repository operations and an application coordinator to enforce one commit boundary.

## Transaction order

SuccessFinalizationService.Finalize owns one PostgreSQL transaction and performs:

1. BacktestResultRepository.StoreInTx persists the immutable result envelope and child rows. It requires the parent run's current lifecycle state to be running and verifies the result policies against the immutable manifest.
2. BacktestRunRepository.AppendStatusInTx appends the succeeded lifecycle event using the same transaction and the caller's explicit UTC finish timestamp.
3. jobs.Repository.CompleteInTx locks the queue row and verifies status=running, matching lease owner, unexpired lease, and no cancellation request before writing succeeded.
4. The application service commits only after all three operations succeed.

Any failure rolls back result rows, lifecycle event, and queue completion together. A stale or expired worker lease therefore cannot publish a successful run result. A persisted cancellation request rejects success finalization so a later cancellation path can resolve it.

## Ownership

- The application finalization service owns begin/commit/rollback.
- Every InTx repository method uses but never commits or rolls back the supplied transaction.
- The run manifest remains immutable.
- The run event stream remains append-only.
- The queue remains the lease/retry/cancellation source of truth.
- Result storage remains append-only and retains its SHA-256 output fingerprint.

## Scope

This increment handles successful finalization only. It does not yet implement failure/cancellation atomic finalization, the Go backtest job executor, or worker dispatch. Those remain in M13.7.3 subsequent increments.
