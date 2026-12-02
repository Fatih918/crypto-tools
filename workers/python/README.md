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

The Go control plane remains responsible for job ownership, persistence, scheduling, leases, retries, cancellation, and result idempotency. This package does not connect to PostgreSQL or poll jobs.

## Local verification

From this directory:

```sh
PYTHONPATH=src python -m unittest discover -s tests -v
```
