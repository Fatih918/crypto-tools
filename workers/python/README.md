# Python computation worker foundation

This package establishes the language boundary between the Go control plane and isolated Python computation workers.

## Runtime policy

- Supported runtime: Python 3.12 through 3.14.
- Runtime dependencies: Python standard library only.
- Build backend: setuptools, pinned in pyproject.toml.
- Do not add NumPy, pandas, or numerical libraries until a computation milestone requires them and their memory/runtime cost is measured.

## Versioned message contracts

- Job envelope: cip.job.v1.
- Result envelope: cip.result.v1.
- Identifiers are UUIDs and timestamps must include a timezone; serialized timestamps are normalized to UTC.
- Payload and output are JSON objects. Non-finite numbers and non-JSON values are rejected.
- Unknown envelope fields are ignored for forward-compatible optional metadata. A schema version this worker does not support is rejected.
- Failed results require a typed error code/message and an explicit retryable flag.
- Results include the originating job ID and worker version.

## Process protocol

The worker reads one JSON object per line from stdin and writes one result JSON object per line to stdout. Standard output is reserved for protocol messages; diagnostics go to stderr. Input lines are bounded to 8 MiB by default. The process handles sequential jobs until EOF.

Install the package and run `cip-compute-worker`, or run it from source:

```sh
PYTHONPATH=src python -m cip_compute.worker
```

The executable has no built-in computation handlers. The embedding application registers handlers by job type; unknown job types receive a typed, non-retryable failure result.

The Go control plane remains responsible for process lifecycle, job ownership, persistence, scheduling, leases, retries, cancellation, and result idempotency. Python does not connect to PostgreSQL or poll jobs directly.

## Local verification

From this directory:

```sh
PYTHONPATH=src python -m unittest discover -s tests -v
```


## XLSX export generator

The export generator is in `cip_compute.xlsx_export` and uses the pinned `openpyxl` dependency. It writes a versioned seven-sheet workbook in write-only mode from caller-supplied persisted report data. It does not access PostgreSQL, market data, or the strategy engine.

The report mapping contains:
- `metadata`: `run_id`, `generated_at`, `result_fingerprint`, `result_schema_version`, `export_schema_version`, and `initial_equity`.
- `metrics`, `configuration`, and `provenance`: JSON-compatible mappings.
- `trades`: iterable of persisted trade objects using the Go `TradeRecord` JSON field names.
- `equity`: chronological iterable of persisted equity points (`at`, `cash`, `equity`, `open_positions`).

The generator rejects row-limit overflow rather than truncating. Excel numeric cells are limited to 15 significant decimal digits; values with greater precision remain exact decimal text. UTC timestamps are stored as timezone-naive Excel datetimes representing UTC. The generator validates OOXML and reopens the workbook before returning.
