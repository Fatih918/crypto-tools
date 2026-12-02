# Durable compute job queue

## Ownership

Go owns durable job state and lifecycle in PostgreSQL. Python workers are execution processes only; they do not connect to the platform database or mutate job rows directly.

## Job record

The `cip.compute_jobs` table stores:
- versioned job type and JSON object payload;
- queued/running/succeeded/failed/cancelled state;
- priority, availability time, attempts, and maximum attempts;
- worker lease owner, expiry, and heartbeat timestamp;
- correlation ID and optional idempotency key;
- JSON result or typed error;
- cooperative cancellation request and lifecycle timestamps.

An idempotency key is unique within a job type. Re-enqueueing the same key returns the existing job rather than creating a duplicate.

## Claim and lease semantics

Workers claim one eligible job in a short transaction using `FOR UPDATE SKIP LOCKED`. Claims are ordered by descending priority, then availability and creation time. The claim increments attempts and assigns a bounded lease.

An expired lease can be reclaimed while attempts remain. Once the attempt limit is exhausted, the next claim operation marks the job failed with `LEASE_EXPIRED`. A stale worker cannot heartbeat, complete, fail, or acknowledge cancellation after its lease has expired or ownership has changed.

Heartbeats extend the lease and report whether cancellation was requested. Running cancellation is cooperative: the worker observes the request on heartbeat and acknowledges it. Queued jobs can be cancelled immediately.

## Retry and result semantics

A worker failure is retried only when marked retryable and attempts remain. The retry delay controls `available_at`; no worker-side sleep is required. Non-retryable and exhausted failures become terminal.

Successful results are persisted only by the current lease owner. Repeating the same successful result is idempotent; attempting to persist a different result for an already successful job returns a conflict. Result payloads must be JSON objects.

## Boundaries and next increments

This increment provides PostgreSQL schema and repository lifecycle primitives. It does not start worker processes, poll the queue, define process supervision, or execute numerical algorithms. The next increment adds a transport/client protocol and a Python worker loop, then restart and failure-injection coverage.
