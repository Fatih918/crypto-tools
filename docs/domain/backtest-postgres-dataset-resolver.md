# PostgreSQL backtest dataset resolver

## Responsibility

`PostgresDatasetResolver` loads the exact finalized market observations required by an immutable `BacktestRunManifest`. It is an application-layer read component and accepts either a pgx pool or a caller-owned pgx transaction.

The resolver does not:
- repair, interpolate, forward-fill, or skip missing candles;
- choose a different provider, venue, market type, instrument, or timeframe;
- update the manifest or dataset fingerprint;
- execute a strategy or run the portfolio simulator.

## Resolution contract

For every manifest scope, the resolver:

1. Validates the complete manifest and its immutable input fingerprint.
2. Verifies the canonical instrument exists with the exact instrument ID, venue ID, and market type.
3. Queries only the manifest provider, instrument, timeframe, and half-open evaluation range `[start, end)`.
4. Orders observations by candle open time and enforces the configured global candle budget. The default resolver budget is 50,000; the absolute implementation ceiling is 500,000.
5. Reads exact PostgreSQL numeric text, optional quote volume/trade count, finality, quality, and source payload hash.
6. Passes the complete observations to `BuildDatasetSnapshot`, which rejects non-final or non-valid data, duplicates, gaps, range misalignment, and invalid OHLCV values.
7. Recomputes the `market-candle-dataset-v1` SHA-256 fingerprint and compares it with `manifest.Input.Dataset.Fingerprint`.

A mismatch returns `ErrDatasetFingerprintMismatch`. Canonical instrument identity mismatch returns `ErrDatasetScopeMismatch`. Both fail closed; no strategy should execute after either error.

## Decimal canonicalization

PostgreSQL `NUMERIC(38,18)` text output can contain scale padding (for example `10.000000000000000000`) while an upstream provider may have supplied `10`. The canonical snapshot normalizes plain base-10 decimal strings by removing redundant leading integer zeroes and trailing fractional zeroes without converting through floating point. Thus equivalent decimal values have the same fingerprint.

The database remains authoritative: if PostgreSQL precision constraints rounded an input before persistence, the resolver fingerprints the persisted value. A manifest fingerprint created from a different pre-persistence value correctly fails verification.

Scientific notation and rational-string syntax are rejected for canonical market values. A canonicalization behavior change requires a new dataset canonicalization version.

## Transaction consistency

The resolver accepts a caller-owned transaction so a worker can resolve the dataset under a database snapshot selected by its orchestration boundary. For a multi-scope dataset, callers should use a transaction isolation level that provides one consistent snapshot (for example, PostgreSQL `REPEATABLE READ`) if concurrent ingestion may update candles while resolution is in progress.

When constructed with a pgx pool, the resolver starts and commits a read-only `REPEATABLE READ` transaction around all canonical-instrument and candle queries. This guarantees that every scope in a multi-instrument dataset is read from one PostgreSQL MVCC snapshot, even while ingestion or correction writes are occurring.

When constructed with a caller-owned transaction, the resolver does not change its isolation level or transaction lifetime. The caller must begin that transaction at `REPEATABLE READ` (or stronger snapshot semantics) before calling `Resolve`. A default `READ COMMITTED` transaction is not sufficient because each statement may observe a different committed snapshot.

## Integration coverage

The PostgreSQL integration test inserts canonical asset, venue, instrument, and candle fixtures in a rollback-only transaction. It verifies:
- persisted observations reconstruct the expected fingerprint;
- optional quote volume and trade count survive resolution;
- changing a stored candle after manifest creation causes a fingerprint mismatch;
- a venue/market identity mismatch is rejected before candle execution.

The CI PostgreSQL service executes this integration test through `CIP_TEST_DATABASE_URL`. The integration test also verifies that a resolver configured below the persisted candle count returns `ErrDatasetTooLarge` without returning a partial snapshot.

See `docs/domain/backtest-resource-budgets.md` for the local-worker default, explicit override, concurrency behavior, and hardware-validation limitations.

## Dataset identity note

The current `DatasetIdentity.ID` is a manifest-level logical identifier; this increment does not introduce a separate persisted dataset catalog table. Provider ID, instrument scopes, exact time range, and recomputed content fingerprint are the verifiable resolution identity. A durable dataset catalog can be introduced later if product workflows need named reusable snapshots.
