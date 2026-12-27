# M14.5.5.4 — Walk-forward window execution lifecycle

## Purpose

Execute the untouched test partition once for each executable walk-forward window, using only the immutable selection produced for that exact window. Each window is an independent experiment. The workflow must be reproducible, lease-fenced, retry-safe, and isolated from other windows.

## Authority chain

Every execution is authorized by this exact chain:

1. Parent immutable M14.4 experiment plan.
2. Persisted canonical walk-forward schedule and one exact executable window.
3. Persisted M14.5.5.3 selection artifact keyed by schedule fingerprint + window ID.
4. Deterministic per-window test execution identity derived from the above records.
5. Reference-only durable queue job.
6. Lease-guarded M13 run and atomic terminal finalization.

A caller-supplied in-memory schedule, selection, plan, range, or M13 input is never execution authority. Repository reads must independently reconstruct and verify the authority chain.

## Identity contract

The execution identity is immutable and unique to `(experiment_id, schedule_fingerprint, window_id)`. Its canonical fingerprint must bind:

- schema version and parent experiment ID;
- complete schedule fingerprint, canonical window ID/index/range;
- window-selection artifact fingerprint and selected trial ID;
- parent plan fingerprint and window-specific M13 input fingerprint;
- dataset fingerprint, strategy/implementation identity, engine version, metric version, and execution-cost fingerprint;
- chronological split and leakage-safe split fingerprints;
- exact leakage-safe test usable range and candle count.

The builder must load the selected trial from the immutable plan and reconstruct its M13 input over only the canonical window's test usable range. It must reject missing/no-selection artifacts, mismatched schedule/window/selection, non-successful or incomplete train/validation evidence, test evidence in selection, identity drift, invalid ranges, and non-canonical fingerprints. The execution identity is not a place to copy arbitrary parameters or candles.

## Persistence

Use dedicated append-only PostgreSQL identity and event tables; do not overload `experiment_test_partition_executions`, which is tied to the single frozen M14.5.4 selection artifact.

The identity row must have foreign keys to the parent experiment, exact persisted schedule, exact canonical window, and exact per-window selection. Store JSONB payload plus normalized lookup columns. On both Store and Get, compare normalized columns with the payload and rebuild the expected identity from canonical persisted records. Identical Store replay is idempotent; conflicting identity is rejected. Database triggers reject UPDATE/DELETE.

The event ledger is append-only and starts with one queued event created in the same transaction as the identity. Every append locks the identity row and validates the complete previous-event chain; latest-event-only validation is insufficient if historical rows may be corrupted. Enforce unique attempt/event constraints where possible and cross-check the event chain on read.

## Lifecycle state machine

```text
queued -> running(logical attempt 1)
running -> succeeded | failed | cancelled
failed -> running(logical attempt N+1), only under an explicit restart policy
```

Rules:
- queued is unique, attempt 0, and has no M13 run, error, or result fingerprint;
- running has a positive logical attempt and exactly one bound M13 run ID;
- retryable infrastructure failure requeues the compute job but preserves the running lifecycle event, logical attempt, and M13 run;
- process shutdown and lease reclaim follow the same rule: queue delivery attempts may increase while the logical attempt and M13 run remain unchanged;
- a new logical attempt after terminal failure requires an explicit restart policy and a new M13 run identity; it is not an ordinary queue retry;
- succeeded requires the verified result fingerprint;
- failed requires a structured error code and no result fingerprint;
- cancelled requires a bound run and no result fingerprint;
- timestamps are explicit UTC and never regress;
- terminal events cannot be followed by another transition.

Queue delivery attempts and lifecycle logical attempts are separate counters. They must be correlated with the same immutable execution and M13 run, but must not be forced to increment together. Permanent failure and cancellation must terminalize queue, lifecycle, and M13 run atomically.

## Dispatch

Dispatch is a caller-transaction operation. It integrity-reads the canonical schedule, enumerates only complete executable windows (never skipped trailing windows), and for each window integrity-reads that window's selection artifact before building/storing its execution identity. It then enqueues exactly one idempotent job per identity in the same transaction.

Queue payload is reference-only: experiment ID, schedule fingerprint, and window execution ID. It must not contain candles, M13 input, selected parameters, or serialized selection artifacts. Idempotency keys bind all three references and the exact payload. A repeated identical dispatch returns the same jobs; a conflicting payload or partial dispatch is rejected. Queue capacity failure rolls back all identities, queued events, and sibling jobs.

## Start and M13 execution

The managed handler parses the strict reference-only envelope and integrity-reads the persisted execution identity. Start then:

1. verifies the current queue lease in the transaction;
2. reloads the immutable plan, canonical schedule/window, exact selection artifact, and execution identity;
3. rebuilds the expected identity and M13 input and compares every field/fingerprint;
4. validates engine and resource bounds;
5. locks the queue lease, execution lifecycle, and M13 run in the documented global lock order;
6. creates the M13 run and running event atomically, or reuses the exact running run on lease retry;
7. returns only the bound run ID to the shared Go M13 execution pipeline.

The dataset resolver may read only the test usable range from that identity. It must not resolve full-window, train, validation, later-window, or skipped-window candles. The generic Python executor must never receive this job.

## Finalization and failure semantics

Success finalization is one transaction: verify active lease and running identity; verify M13 input/run binding; persist result rows and deterministic result fingerprint; persist a versioned per-window evidence manifest; mark M13 run succeeded; append window succeeded event; complete queue job with a result containing the immutable execution/evidence references.

Failure finalization is also one transaction. Retryable failure leaves the logical window attempt and M13 run running, then requeues the queue job with bounded retry delay. Permanent failure appends failed, marks M13 run failed, and terminalizes queue. Cancellation appends cancelled, marks M13 run cancelled, and terminalizes queue. Stale lease owners must fail before any write. Any failure midway rolls back all state changes.

Evidence must bind schedule/window/selection/execution identity, M13 run/input/result fingerprints, completion timestamp, dataset identity, result-ledger counts, and persisted metrics. Do not recompute or silently alter M13 results during reporting.

## Production integration and shutdown

Register the dedicated managed handler in `apps/worker` through the existing shared managed-handler map. Confirm the exact job type is routed to this handler and never to the generic Python executor. Preserve supervisor semantics: process shutdown cancels in-flight execution but does not falsely finalize failure/cancellation or release a lease it no longer owns. A later worker reclaims after expiry, revalidates the immutable chain, and resumes safely without duplicate results.

## Required PostgreSQL acceptance

- valid dispatch for all executable windows and exact job references;
- identical dispatch replay and conflict rejection;
- queue-capacity failure rolls back the whole schedule dispatch;
- foreign schedule/window/selection, skipped window, tampered artifact, future/test evidence, and M13 run from another window all fail before resolver/executor;
- successful execution persists one result and consistent queue/M13/window terminal states;
- transient resolver/execution failure retries and preserves the correct run identity;
- permanent failure and cancellation terminalize all three ledgers atomically;
- lease loss and stale finalizers perform no writes;
- shutdown leaves the active lease intact; a second supervisor reclaims and finishes exactly once;
- injected transaction failures leave no partial result, evidence, lifecycle, or queue finalization.

## Explicit non-goals

- Cross-window aggregation, pooled ranking, or comparative reports.
- Adaptive search, warm starts, online learning, or cross-window parameter carry-forward.
- XLSX or user-facing report API.
- Live trading or order placement.

## Implementation progress

The current PR branch implements the deterministic execution identity, domain lifecycle transition validator, append-only PostgreSQL identity/event/evidence migrations, canonical identity repository, transaction-scoped persistence, atomic reference-only schedule dispatch, lease-guarded start, M13 result/evidence finalization, managed handler, and production worker registration.

PostgreSQL acceptance now covers three-window dispatch, exact reference-only payloads, identical replay, conflicting idempotency payload rejection, and queue-capacity rollback with zero partial identity/event/job rows. Finalization acceptance covers successful M13 result/evidence persistence, dataset-fingerprint mismatch rejection, stale-lease rejection, injected evidence-insert failure with rollback across result/evidence/run/lifecycle/queue state, transient retry, permanent failure, and cancellation. The production managed-handler supervisor acceptance covers a transient resolver retry with one M13 run and one final result, plus process shutdown followed by lease expiry, second-worker reclaim, and exactly-once result/evidence persistence.

Per-window selection derives a deterministic window-specific plan from the immutable parent plan, recomputing each trial input fingerprint for its exact window while retaining the parent-plan binding. Selection schema v2 binds both plan fingerprints. Window-specific trial IDs remain scoped to derived plans; execution identity maps the selected ordinal back to the parent experiment trial ID to preserve the existing foreign key.

Implementation and PostgreSQL acceptance are complete on PR #239. GitHub Actions run #1096 passed formatting, Go tests, race detector, vet, frontend lint/TypeScript/API tests/build, and Python contract tests. This final documentation-only status update is being revalidated by CI; the PR remains unmerged pending review and explicit merge approval.
