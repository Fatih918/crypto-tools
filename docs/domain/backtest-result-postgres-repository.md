# Backtest result repository

M13.6.3.2 persists a complete simulation and performance-metric snapshot for an already successful backtest run.

## Contract

- A result can be stored only after the latest lifecycle event is `succeeded`.
- Simulation validation and metric policy validation run before the database transaction.
- Result envelope, trades, equity observations, carry ledger, order rejections, and metrics are inserted in one PostgreSQL transaction.
- The run ID is the immutable parent identity. A second result write for that run returns `ErrBacktestResultConflict`.
- Any child insert or commit failure rolls back the entire result; no partial result is visible.
- Monetary values remain canonical decimal strings. Complete trade/carry objects and metric snapshots are preserved as JSONB while query-critical fields remain relational columns.
- Result fingerprint is SHA-256 over the typed snapshot. Trade and carry ledgers are normalized by stable IDs before hashing; equity point order and rejection order are retained because they are semantically significant.
- Reads reconstruct typed domain values, validate the simulation and metric policy, then recompute and compare the fingerprint.

## API

- `NewBacktestResultRepository(db)`
- `Store(ctx, simulation, metrics)`
- `Get(ctx, runID)`

## Boundaries

This increment does not add a worker, queue, API endpoint, retention policy, partial results, or result mutation. The repository accepts a pgx-compatible database interface. SQL append-only triggers remain integrity controls against ordinary application writes, not database owners/superusers.
