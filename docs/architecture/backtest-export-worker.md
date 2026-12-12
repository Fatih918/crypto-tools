# Bounded persisted-result reader for XLSX exports

The export worker must not call the full backtest result reconstruction API: that API materializes all trades, equity points, carry records and rejections in memory to verify the complete result fingerprint. XLSX generation has a separate bounded-read path.

The application export source reads the persisted result summary, validates aggregate trade/equity row counts against the configured total row ceiling, then streams each required ledger using the existing keyset-paginated result repository. It retains at most one page (maximum 100 rows), validates each row as JSON, preserves repository order, propagates cancellation and writer errors, and rejects pagination cursor stalls. It does not rerun a strategy or read market candles.

This increment is a data-source primitive only. It does not start or finalize queue jobs, spawn Python, publish artifacts, or expose download routes. The next increment will connect this bounded source to a dedicated streaming Python export process and the lease-guarded export lifecycle.


## Dedicated Python streaming process (M13.8.6.2)

The dedicated `cip-xlsx-export` command consumes a versioned NDJSON stream on stdin and writes the completed workbook to a caller-selected private output path. It is deliberately separate from the generic compute worker's 8 MiB job/result frame: the workbook bytes never travel through JSON or stdout.

The stream begins with exactly four object records, in order: `metadata`, `metrics`, `configuration`, and `provenance`. They are followed by zero or more `row` records for the `trades` ledger, then zero or more `row` records for `equity`, and one terminal `end` record. Every record is one newline-terminated JSON object. Trade rows after the first equity row, missing/duplicate headers, malformed JSON, oversized lines, rows beyond the configured aggregate ceiling, and trailing records are rejected.

The process spools each ledger to a private temporary JSONL file and passes file-backed iterators to the existing openpyxl write-only generator. This bounds Python row memory independently of total trade/equity count. Defaults cap each line at 1 MiB, the aggregate input stream at 512 MiB, and combined ledger rows at 500,000; all three limits are configurable and enforced before workbook publication. Diagnostics go to stderr; stdout contains only a small success envelope. The process accepts no database credentials, candles, or strategy instructions.

This increment supplies and tests the Python-side stream consumer and command entry point. Go-side process invocation/stream production, managed worker registration, artifact publication, and atomic queue/export finalization remain separate work; M13.8.6 is not complete until those are integrated.



## Go-side NDJSON producer and dedicated process invocation (M13.8.6.3)

The Go export application validates the persisted result summary before opening either ledger. Aggregate trade/equity counts must fit the configured combined row ceiling, the metadata header must match the immutable run ID/result fingerprint/result schema, and the metrics header must match the persisted metrics payload.

The producer writes the four required object headers in protocol order, then streams trades and equity through the bounded keyset reader, followed by one terminal end record. Each encoded line is checked against the configured line ceiling before it is written. The Python process is launched directly with an argument vector (never through a shell), receives NDJSON only on stdin, writes the workbook to a private caller-selected staging path, and returns a small JSON success envelope on stdout. Stderr and stdout are bounded; workbook bytes never pass through stdout or the generic compute-worker frame.

A non-zero process exit, stream/database error, invalid success envelope, missing/empty/non-regular output, or context cancellation is treated as failure and the staging output is removed. This increment does not publish to the durable artifact store, calculate/persist final artifact metadata, register the export job with the worker supervisor, or finalize the queue/export transaction. Those remain later M13.8.6 work.


## Managed XLSX export worker and atomic publication (M13.8.6.4)

The worker registers `backtest.export.xlsx` as a managed job type. Its payload is reference-only and must contain exactly `export_id` and `export_schema_version`; the handler reloads the export metadata, succeeded source manifest, and persisted result summary from PostgreSQL. Configuration and provenance workbook headers are derived from the immutable run manifest, while metrics are read from the persisted result summary.

The handler owns export lifecycle transitions through caller-owned PostgreSQL transactions. Start verifies the active queue lease before marking the export running. Retry/permanent failure updates the queue row first and then the export lifecycle in the same transaction; cooperative cancellation is represented as a terminal failed export with the stable `EXPORT_CANCELLED` failure code because the export status schema intentionally has no separate cancelled state.

On success, the generated staging file is streamed into the opaque-key local artifact store, which enforces the configured byte ceiling and calculates SHA-256 over the exact stored bytes. The handler then publishes export metadata as available and completes the queue job in one PostgreSQL transaction, preserving queue-first lock ordering. If the transaction fails, the newly stored artifact is deleted best-effort and is never referenced as available in the database. A future reconciliation task remains responsible for detecting any orphan artifact if filesystem deletion itself fails.

Worker configuration:
- `CIP_EXPORT_STAGING_DIR`: private temporary workbook staging directory.
- `CIP_EXPORT_STORAGE_DIR`: durable local artifact root.
- `CIP_EXPORT_MAX_ARTIFACT_BYTES`: maximum workbook bytes (default 128 MiB).
- The combined trade/equity row ceiling remains 500,000 by default and cannot be raised above that hard cap by this handler.

This increment registers and executes the managed lifecycle. Download API, stale staging/orphan reconciliation, operational retention, and end-to-end PostgreSQL acceptance of the export worker remain separate work; M13.8.6 is not complete until those are verified.


## PostgreSQL end-to-end export-worker acceptance (M13.8.6.7)

The dedicated PostgreSQL acceptance test extends the existing deterministic backtest worker fixture. It first produces a succeeded run and persisted result through the actual Go backtest worker. It then submits an XLSX export through the application submission service and processes the durable queue entry through a real supervisor and managed export handler.

The export handler invokes the dedicated Python NDJSON streaming process, writes the workbook to a private staging directory, publishes it through the local opaque-key artifact store, and commits the available export metadata together with queue completion. Acceptance verifies the queue is succeeded, export metadata is available, the stored bytes pass the persisted SHA-256 and byte-count verification, the OOXML package reopens with all seven required worksheets, and the staging directory is empty after success.

The integration test requires CIP_TEST_DATABASE_URL and the pinned Python worker package (openpyxl 3.1.5). CI installs that package before running Go tests. It uses the dedicated CI PostgreSQL database and temporary artifact directories; it does not mutate developer or production data.

This acceptance proves the successful end-to-end path. Failure-injection for ambiguous commit recovery, orphan reconciliation, stale staging cleanup, and retention remain separate operational-hardening work.
