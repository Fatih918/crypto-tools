# Go-managed Python worker supervisor

## Ownership

The supervisor is part of the Go control plane. It claims jobs from the PostgreSQL repository, creates the versioned job envelope, invokes the bounded subprocess executor, and persists the validated result. Python remains unaware of PostgreSQL and cannot update durable job state.

## Polling and execution

A supervisor instance processes one job at a time. Multiple instances can run concurrently because queue claims use PostgreSQL row locking with `SKIP LOCKED`. An empty queue is not an error; the supervisor waits for the configured poll interval before claiming again.

The worker identity is stable for the lifetime of the process. Every claim uses a bounded lease. The heartbeat interval must be less than half the lease duration to leave room for scheduling delays and transient database latency.

## Lease safety

While a subprocess executes, the supervisor renews its lease. If the heartbeat reports a lost lease, the subprocess is cancelled and the supervisor does not attempt to persist a result. The new lease owner is authoritative.

A non-lease heartbeat error also cancels execution and returns an error to the application. The job remains running until lease expiry and can then be reclaimed. This avoids executing without a known lease owner.

## Cancellation and shutdown

A persisted queue cancellation request is observed through heartbeat. The supervisor cancels the subprocess and acknowledges cancellation using the current lease owner.

Application shutdown cancels the subprocess but deliberately does not mark the job failed or cancelled. Its lease expires naturally, allowing another process to retry the job after restart. This provides at-least-once execution; computation handlers must therefore be deterministic or otherwise safe to execute again.

## Result and retry mapping

- A successful worker result is stored through the queue's lease-guarded `Complete` operation.
- A typed failed result preserves its error code, message, and retryability classification through `Fail`.
- A process/protocol failure is recorded as a generic retryable worker-process failure without persisting stderr or internal exception details into the job record.
- Retry delay is persisted as `available_at`; the worker does not sleep while holding a lease.
- A worker-reported cancellation without a persisted queue cancellation request is treated as an unexpected retryable termination.

## Limits

This increment provides a reusable supervisor service and lifecycle tests. A standalone worker application, environment configuration, process pool concurrency, metrics, and restart/failure-injection integration tests are subsequent work. One supervisor instance has one active subprocess; horizontal concurrency is achieved by running multiple instances.
