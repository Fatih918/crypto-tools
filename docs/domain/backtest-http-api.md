# Backtest HTTP API — submission, status, results, and cancellation

## Scope

The API exposes bounded run submission, lifecycle reads, persisted result reads, and cooperative cancellation. Handlers never load candle histories or execute simulations.

## Submit a run

`POST /api/v1/backtests`

Content type: `application/json`

Maximum request body: 1 MiB.

Request:

```json
{
  "run_id": "54000000-0000-4000-8000-000000000001",
  "input": {
    "strategy": {},
    "dataset": {},
    "scopes": [],
    "range": {},
    "universe_policy": "fixed-universe-v1",
    "execution": {},
    "portfolio": {},
    "trading_costs": {},
    "carry_costs": {},
    "engine_version": "cip-backtest-engine-v1",
    "performance": {}
  }
}
```

The abbreviated nested objects above are illustrative only; every field required by the versioned domain contracts must be supplied. The server rejects unknown JSON fields, trailing JSON values, non-canonical UUID run IDs, invalid reproducibility inputs, unsupported engine versions, and oversized bodies. `input.engine_version` must equal `cip-backtest-engine-v1`; otherwise the API returns `400 unsupported_backtest_engine_version` before queue admission.

The client supplies a unique canonical UUID `run_id` for each new run. The server uses it as the queue correlation identity and computes the canonical SHA-256 input fingerprint; clients cannot submit or override the fingerprint. The server creates the immutable queued manifest and queue job in one database transaction. Queue payloads contain references only. Repeating a submission with an existing run ID returns `409`; after an uncertain network outcome, clients should first read the run by ID rather than assume POST replay is idempotent.

Success: `202 Accepted`

```json
{
  "data": {
    "run_id": "54000000-0000-4000-8000-000000000001",
    "job_id": "queue-job-uuid",
    "status": "queued",
    "job_status": "queued",
    "input_fingerprint": "sha256-hex",
    "created_at": "2026-12-10T12:00:00Z"
  }
}
```

The response includes a `Location` header pointing to `/api/v1/backtests/{run_id}`.

Error mapping:
- `400 invalid_backtest_run_id`, `invalid_backtest_input`, or `unsupported_backtest_engine_version`: request validation failed.
- `409 backtest_run_already_exists`: the run identity already exists.
- `413 request_body_too_large`: request exceeds 1 MiB.
- `415 content_type_must_be_application_json`: unsupported content type.
- `503 backtest_queue_full`: durable queue admission is at capacity.
- `503 backtest_submission_unavailable`: database-backed submission is not configured.

## Read run status

`GET /api/v1/backtests/{run_id}`

The response returns the validated immutable manifest plus lifecycle status and timestamps reconstructed from the append-only run event stream. It does not include candle history, simulation results, or worker internals.

- `200`: run manifest and current lifecycle.
- `400 invalid_backtest_run_id`: path ID is not a canonical UUID.
- `404 backtest_run_not_found`: no run exists for that ID.
- `503 backtest_read_unavailable`: database-backed read is not configured.

## Cancel a run

`DELETE /api/v1/backtests/{run_id}`

The endpoint accepts no request body. The server validates the canonical UUID and atomically coordinates the matching `backtest.execute` queue row with the run lifecycle.

For a queued job, the queue row becomes `cancelled` and the append-only run event stream receives `queued → cancelled` in the same PostgreSQL transaction. The run remains without `started_at`; cancellation does not fabricate a worker start.

For a running job, the API persists `cancel_requested_at` on the queue row and returns `202 Accepted` with `state: cancellation_requested`. The run and queue job remain running until the worker observes the request and acknowledges it through the existing lease-guarded cancellation finalizer. A 202 response is not proof that computation has stopped.

Response when queued cancellation completes immediately: `200 OK`

```json
{
  "data": {
    "run_id": "54000000-0000-4000-8000-000000000001",
    "state": "cancelled"
  }
}
```

Response when a running cancellation is requested: `202 Accepted`

```json
{
  "data": {
    "run_id": "54000000-0000-4000-8000-000000000001",
    "state": "cancellation_requested"
  }
}
```

Repeating a cancellation request is safe: an already-cancelled run returns `200`, and an already-requested running cancellation remains `202`. If a worker lease expires after a cancellation request and queue recovery terminalizes the queue row before the worker can acknowledge it, repeating `DELETE` reconciles the run event stream to `cancelled` in the same transaction. This retry is idempotent and does not add a synthetic start.

Error mapping:
- `400 invalid_backtest_run_id`: path ID is not a canonical UUID.
- `404 backtest_run_not_found`: no matching run/queue job exists.
- `409 backtest_run_terminal`: the run already succeeded or failed and cannot be cancelled.
- `503 backtest_cancellation_unavailable`: database-backed cancellation is not configured.

## Resource and execution boundaries

HTTP handlers perform bounded JSON decoding, domain validation, submission/read service calls, and response mapping only. They never resolve candles, load result ledgers, or execute simulation. The worker owns computation.

The 1 MiB body limit bounds request parsing; the worker's 50,000-candle default dataset budget independently bounds the input snapshot. Neither is a claim about exact process RAM.

## Deferred API capabilities

- Result API: expose a result summary plus keyset-paginated trades, equity, carry, and rejection ledgers. The page size defaults to 50 and is capped at 100. Opaque cursors are bound to run ID and ledger; SQL fetches at most limit + 1 rows. The HTTP API does not use the legacy full-result `Get` reconstruction method. The summary exposes the stored result fingerprint but does not recompute the whole digest for each page; full digest verification remains on the internal complete-read path.
- Cancellation endpoint: first make queued cancellation a valid run lifecycle transition and commit queue/run state atomically. A running cancellation remains cooperative and is not an immediate assertion that execution has stopped.
