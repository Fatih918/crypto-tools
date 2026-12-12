# Local operations runbook

This runbook covers the current local-first API, PostgreSQL, and compute-worker foundation. It is intended for diagnosis and safe recovery, not production incident automation.

## Operating model

- The Go API owns HTTP requests and dependency readiness.
- PostgreSQL is the durable source of truth for compute-job state.
- The Go worker supervisor claims jobs, maintains leases, and persists results.
- Python is a bounded subprocess used for computation. It does not access PostgreSQL directly.
- API and worker metrics are separate local endpoints by default.

Do not expose metrics listeners publicly. They have no authentication layer.

## Start and verify the local stack

1. Start PostgreSQL and create/use a dedicated CIP database.
2. Set `CIP_DATABASE_URL` in the API and worker environments.
3. Apply migrations separately with `make migrate`.
4. Start the API with `go run ./apps/api`.
5. Start the worker with `go run ./apps/worker`.
6. Check API liveness and readiness:
   - `GET http://127.0.0.1:8080/healthz`
   - `GET http://127.0.0.1:8080/readyz`
7. Check metrics:
   - API: `http://127.0.0.1:8080/metrics`
   - Worker: `http://127.0.0.1:9091/metrics`

## Backtest API smoke checks

The first backtest HTTP increment exposes submission and lifecycle status only:

- `POST http://127.0.0.1:8080/api/v1/backtests` with a canonical UUID `run_id` and a complete versioned `input` object.
- `GET http://127.0.0.1:8080/api/v1/backtests/{run_id}` to inspect the immutable manifest and append-only lifecycle status.

Submission returns `202 Accepted` only after the run manifest and durable queue job commit together. A repeated run ID returns `409`; on an uncertain POST outcome, query the run ID before retrying. The API body limit is 1 MiB. Result retrieval and cancellation are not exposed in this increment. See `docs/domain/backtest-http-api.md` for request/response and error contracts.

The API defaults to `127.0.0.1:8080`; the worker metrics listener defaults to `127.0.0.1:9091`. Configure the worker metrics bind address with `CIP_WORKER_METRICS_ADDR`.

## Diagnosis by symptom

### API process is unavailable

1. Check the API process and its structured startup logs.
2. Confirm the configured bind address/port is available.
3. Request `/healthz`. A successful response indicates the HTTP process is alive; it does not prove PostgreSQL is available.
4. If startup fails after `CIP_DATABASE_URL` is configured, verify the database host, port, credentials, TLS mode, and server availability.

Do not remove the database URL as a workaround when running a workflow that requires persistence.

### API returns 503 from `/readyz`

1. Confirm `/healthz` still responds. If it does, the process is alive but a configured dependency check is failing.
2. Verify PostgreSQL is accepting connections using the same database URL and credentials as the API.
3. Check database logs, connection limits, and network reachability.
4. Recheck `/readyz` after restoring the database.

Readiness performs a bounded PostgreSQL ping when `CIP_DATABASE_URL` is configured. Its response intentionally does not expose raw database errors.

### Worker exits or does not start

1. Inspect worker stderr/structured logs for configuration or subprocess startup errors.
2. Verify `CIP_DATABASE_URL` points to the same database used by the API and that migrations have been applied.
3. Verify the configured Python executable exists and is compatible with the package requirement (Python `>=3.12,<3.15`).
4. Verify `CIP_PYTHON_WORKING_DIR` points to the Python worker package directory containing `src`.
5. Check that the worker metrics listener can bind to `CIP_WORKER_METRICS_ADDR` (default `127.0.0.1:9091`).

Relevant worker settings:

| Variable | Default | Purpose |
| --- | --- | --- |
| `CIP_PYTHON_EXECUTABLE` | `python3` (Windows: `python`) | Python executable |
| `CIP_PYTHON_WORKING_DIR` | `workers/python` | Python package working directory |
| `CIP_WORKER_ID` | hostname and process ID | Worker lease identity |
| `CIP_WORKER_LEASE_DURATION` | `30s` | Job lease duration |
| `CIP_WORKER_HEARTBEAT_INTERVAL` | `10s` | Lease heartbeat cadence |
| `CIP_WORKER_POLL_INTERVAL` | `1s` | Empty-queue polling cadence |
| `CIP_WORKER_RETRY_DELAY` | `5s` | Retry availability delay |
| `CIP_WORKER_METRICS_ADDR` | `127.0.0.1:9091` | Worker metrics bind address |
| `CIP_BACKTEST_MAX_DATASET_CANDLES` | `50000` | Maximum total candles resolved for one backtest run (hard ceiling: `500000`) |

Heartbeat interval must remain less than half the lease duration. The application validates this relationship.

For low-memory local machines, keep one worker process running and retain the default `CIP_BACKTEST_MAX_DATASET_CANDLES=50000`. The candle limit is global across every scope in a run. Raising it increases peak-memory pressure and must be validated on the target machine; it is not a direct RAM guarantee. See `docs/domain/backtest-resource-budgets.md`.

### Jobs remain queued

1. Confirm the worker process is running and connected to the expected database.
2. Inspect worker metrics:
   - `cip_worker_queue_poll_total{result="empty"}` increasing means the worker is polling but sees no eligible job.
   - `cip_worker_queue_poll_total{result="error"}` increasing indicates queue polling errors; inspect worker logs.
   - `cip_worker_jobs_claimed_total` should increase when eligible work is claimed.
3. Confirm jobs are registered for a handler supported by the current worker build. The `backtest.execute` lifecycle handler is wired, but the production strategy registry remains empty until M14; submitted strategy IDs/versions without an exact registered executor fail permanently. Indicator and pattern strategy computation handlers are not yet available. Unknown `backtest.*` job types are terminal non-retryable failures and never fall through to Python.
4. Check whether `available_at`, priority, or attempt limits make a job temporarily or permanently ineligible.

Do not repeatedly enqueue duplicates to force progress. Use an idempotency key where the producer supports one.

### Queue admission returns queue full

The default repository cap is 10,000 queued plus running jobs. Terminal jobs do not count toward this limit.

1. Check worker availability and the claimed/completed counters.
2. Restore worker capacity or resolve the underlying execution failure.
3. Let producers retry with bounded delay; do not use a tight retry loop.
4. Do not delete queued/running rows manually to bypass admission control.

An idempotent enqueue of an already-existing job returns that job even when the queue is at capacity.

### Jobs fail after a worker or database interruption

1. Restore PostgreSQL connectivity and verify API readiness.
2. Restart the worker process normally.
3. Allow the queue's lease mechanism to recover abandoned running jobs after their leases expire.
4. Verify that the replacement worker claims eligible jobs and that completion/heartbeat metrics resume.
5. Inspect the persisted typed job error for terminal failures before deciding whether a new job should be submitted.

A worker whose lease has expired or been reassigned cannot heartbeat, complete, fail, or acknowledge cancellation. Do not manually rewrite lease ownership or mark a running job successful.

### Worker metrics endpoint is unavailable

1. Confirm the worker process is running.
2. Check whether the configured metrics address is already in use.
3. Confirm the scraper is connecting to the worker listener, not the API listener.
4. Keep the listener on loopback or a trusted private interface; do not expose it directly to the public internet.

## Metrics quick reference

API metrics at `GET /metrics`:

- `cip_http_requests_total`: completed request count by bounded method, route class, and status class.
- `cip_http_request_duration_seconds`: request duration histogram.

Worker metrics at the worker metrics listener:

- `cip_worker_queue_poll_total`: queue polling outcomes.
- `cip_worker_jobs_claimed_total`: claimed jobs.
- `cip_worker_heartbeats_total`: lease heartbeat outcomes.
- `cip_worker_job_completions_total`: execution outcomes.
- `cip_worker_active_jobs`: currently executing jobs in this process.
- `cip_worker_job_execution_duration_seconds`: execution duration histogram.

Metrics are process-local and reset on restart. Use a Prometheus-compatible scraper for retention. Labels are intentionally bounded; correlate incidents using timestamps and structured logs rather than adding IDs or error text to metric labels.

## Safe recovery boundaries

- Prefer restarting the worker over editing job rows.
- Let lease expiry and normal claim logic recover abandoned work.
- Do not manually mark a job successful unless the result is independently verified and persisted through the supported application path.
- Do not delete migration ledger entries or edit applied migrations.
- Take and verify a database backup before any destructive database operation.
- Treat repeated database errors, lease loss, and queue saturation as symptoms to diagnose, not as reasons to weaken bounds.

## Current limitations

- The `backtest.execute` managed lifecycle handler is wired, but its production strategy registry remains empty until M14. Indicator computation and production pattern strategy executors are not yet available.
- Backtest worker dataset resolution defaults to 50,000 candles per run; see `docs/domain/backtest-resource-budgets.md`. This is an input bound, not a hardware RAM guarantee.
- Metrics are local in-process counters/histograms; durable retention requires an external scraper.
- Metrics endpoints are unauthenticated and must remain on trusted interfaces.
- The current readiness check covers PostgreSQL only when a database URL is configured; it is not a full end-to-end worker health check.
