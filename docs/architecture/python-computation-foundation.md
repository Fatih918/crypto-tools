# Python computation foundation

## Responsibility boundary

Go remains the control plane: HTTP/API, provider integrations, PostgreSQL persistence, job ownership, scheduling, leases, retries, cancellation, and durable result storage. Python workers are isolated execution processes for CPU/memory-bounded quantitative computation.

Python must not own provider credentials, database migrations, or direct writes to core platform tables. The worker receives a versioned job envelope and returns a versioned result envelope through the future worker transport contract.

## Runtime baseline

The initial package supports Python 3.12–3.14 and uses only the standard library. The build backend is pinned. Numerical dependencies are intentionally deferred until a measured computation use case establishes acceptable memory and runtime costs.

## Cross-language contracts

- Job messages use cip.job.v1.
- Result messages use cip.result.v1.
- Job and correlation identifiers are UUIDs.
- Timestamps require explicit timezone information and serialize as UTC RFC 3339 values.
- Payload/output values are JSON objects; NaN, infinity, and non-JSON values are rejected.
- Unknown optional envelope fields are ignored for forward compatibility. Unknown schema versions are rejected.
- Failed results carry a stable error code, human-readable message, and retryability classification.
- Every result references the originating job and the worker version.

The contract is transport-neutral. The next increment will define durable job persistence, claim/lease semantics, heartbeats, and cancellation before choosing the polling implementation.

## Non-goals in this increment

No worker loop, database connection, queue polling, numerical engine, provider access, or computation-specific third-party dependency is introduced.
