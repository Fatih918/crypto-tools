# Backtest run PostgreSQL persistence

## M13.6.2 — Immutable manifest and lifecycle repository

Migration `000006_create_backtest_run_records` introduces two tables:

- `cip.backtest_runs` stores one immutable JSONB manifest per run, its schema version, the SHA-256 reproducibility input fingerprint, and creation time.
- `cip.backtest_run_events` stores the append-only lifecycle history (`queued`, `running`, and one terminal state).

Both tables reject UPDATE and DELETE through database triggers. The run manifest is inserted once in the queued state. Lifecycle changes never rewrite that manifest; they append an event instead. `Get` reconstructs `StartedAt`, `FinishedAt`, and current status from the event history, then validates the resulting domain manifest.

## Repository behavior

`BacktestRunRepository.Create` validates the manifest and inserts the manifest plus initial queued event in one transaction. Duplicate run IDs map to `ErrBacktestRunConflict`.

`AppendStatus` locks the manifest row in a transaction before reading the latest event and appending the next transition. Legal transitions are:

- queued → running
- running → succeeded
- running → failed
- running → cancelled

Terminal states cannot transition again. Event timestamps must be explicit UTC and cannot precede creation or the previous event. Row locking serializes concurrent transition attempts.

`Get` verifies that the indexed fingerprint matches the manifest, strictly decodes the versioned JSON document, replays the event stream, and validates the reconstructed manifest. Missing IDs return `ErrBacktestRunNotFound`.

## Boundaries and guarantees

This increment persists only run provenance and lifecycle. It does not persist trade rows, equity observations, performance metrics, worker leases, queue jobs, or API resources. Those require separate schema/repository/application increments.

The append-only triggers protect against ordinary UPDATE/DELETE statements, not privileged database owners or superusers who can alter schema/triggers. SHA-256 input fingerprint identifies reproducibility inputs; it is not an authentication signature or a tamper-proof audit system.

PostgreSQL integration tests use `CIP_TEST_DATABASE_URL` and a rollback-scoped fixture transaction. CI's configured PostgreSQL service is the authoritative validation environment.
