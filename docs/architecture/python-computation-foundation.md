# Python computation foundation

## Responsibility boundary

Go remains the control plane: HTTP/API, provider integrations, PostgreSQL persistence, job ownership, scheduling, leases, retries, cancellation, and durable result storage. Python workers are isolated execution processes for CPU/memory-bounded quantitative computation.

Python must not own provider credentials, database migrations, or direct writes to core platform tables. The worker receives a versioned job envelope and returns a versioned result envelope through the worker process protocol.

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

## Process transport

The initial local transport is newline-delimited JSON over subprocess stdin/stdout. Each input line is one job envelope and each output line is one result envelope. Stdout is protocol-only; diagnostics are sent to stderr. Frames are bounded to 8 MiB by default. The Go protocol package validates outgoing job envelopes and verifies result schema, lifecycle timestamps, and job identity.

The worker dispatches to handlers registered by job type. This increment does not register quantitative algorithms.

## Ownership and non-goals

Go owns process supervision, queue polling, leases, heartbeats, cancellation, retries, and persistence. Python does not connect to PostgreSQL and does not poll the queue. This increment defines the transport and worker execution boundary only; a managed worker pool, heartbeat integration, graceful cancellation protocol, and restart/failure-injection coverage remain subsequent work.
