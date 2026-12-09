# Backtest result persistence schema

M13.6.3.1 introduces the PostgreSQL storage boundary for immutable backtest outputs. It does not add a repository, worker integration, or HTTP endpoint.

## Storage model

- `cip.backtest_run_results` is the one-per-run result envelope. It records a result schema version, SHA-256 result fingerprint, and the exact trading/carry policy snapshots used by the simulation.
- `cip.backtest_trade_records` stores one row per completed trade, keyed by `(run_id, trade_id)`. Indexed identity, side, timestamps, and PnL columns support query paths; the JSONB payload preserves the complete validated trade contract.
- `cip.backtest_equity_points` stores ordered equity observations as rows keyed by `(run_id, point_index)`, with a unique timestamp per run. This avoids putting a potentially large equity curve into one JSON document.
- `cip.backtest_carry_records` stores source-attributed funding/borrow ledger entries and references the corresponding trade through a composite foreign key.
- `cip.backtest_order_rejections` preserves deterministic rejection order and reason.
- `cip.backtest_performance_metrics` stores one versioned metric snapshot per run. The JSONB payload retains explicit availability/undefined states rather than converting missing metrics to numeric defaults.

## Integrity rules

- All result tables reference the immutable run manifest through `run_id`, directly or through the result envelope.
- Trade, equity, carry, rejection, metric, and result-envelope rows reject UPDATE and DELETE through database triggers.
- Composite keys prevent duplicate trade/carry identities and duplicate equity timestamps within a run.
- The migration deliberately stores exact decimal values as canonical text in ledger columns/payloads; it does not coerce domain decimal strings through PostgreSQL floating-point types.
- The result fingerprint is supplied and verified by the future repository layer; this migration only constrains its SHA-256 representation.

## Transaction boundary for the next increment

The repository implementation must insert the result envelope and every child record in one transaction. It must validate the complete simulation result before opening the transaction, verify that the manifest exists and is in the running state, compute a deterministic fingerprint over canonical output data, and reject a second result write for the same run. Reads must reconstruct typed domain values and verify the fingerprint before returning them.

## Scope exclusions

No queue/worker orchestration, lifecycle transition, API, retention policy, partial result writes, or result mutation is introduced here. A failed transaction must leave no partial result rows. Append-only triggers are application integrity controls, not a defense against database owners or superusers who can alter schema objects.
