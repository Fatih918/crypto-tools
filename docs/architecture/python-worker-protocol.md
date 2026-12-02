# Python worker process protocol

## Transport

The first local worker transport is newline-delimited JSON (JSONL) over a subprocess' standard input and standard output. It avoids a network listener, extra runtime dependency, and database credentials in the Python process.

- One `cip.job.v1` JSON object per input line.
- One `cip.result.v1` JSON object per output line.
- A process may handle multiple sequential jobs before EOF.
- Standard output is reserved exclusively for protocol frames. Diagnostics belong on standard error.
- Input lines are bounded to 8 MiB by default. An invalid or oversized input frame is a process-level protocol failure (exit code 2), not a job result.
- Unknown optional envelope fields remain forward-compatible; unsupported schema versions fail validation.

## Execution semantics

The worker runtime dispatches by the versioned `job_type` and accepts handlers from the embedding application. No numerical job types are registered in this foundation increment.

A handler returns a JSON object. Typed `ComputationError` exceptions become failed results preserving code, message, and retryability. Unexpected handler exceptions become a generic retryable `WORKER_EXECUTION_FAILED`; internal exception details are not exposed in the result. Unknown job types return a non-retryable `UNKNOWN_JOB_TYPE` result.

Each result binds to the input job UUID, includes UTC start/completion timestamps and worker version, and follows `cip.result.v1`. The Go side validates the returned job ID before accepting a result.

## Lifecycle and security boundary

Go remains responsible for starting/stopping processes, job claims, PostgreSQL leases, heartbeats, retries, cancellation, and durable result persistence. Python has no database connection or provider credentials. A process can be terminated by its supervisor when its execution context is cancelled; explicit cooperative cancellation messages and worker-pool supervision are subsequent increments.

The Go protocol package validates job frames before dispatch and validates result frames after execution. It deliberately ignores unknown JSON fields while rejecting unsupported schema versions and malformed lifecycle results.

## Limits

The 8 MiB frame limit bounds memory exposure but is not a substitute for per-job payload schemas. Handlers must independently validate their domain payloads and bound computation resources.
