# Local operations runbook

This runbook describes the current local-first Go API, PostgreSQL database, and Python compute worker foundation. It is an operator guide for the implemented foundation, not a production deployment or backup/restore specification.

## Components and default listeners

| Component | Default | Purpose |
|---|---|---|
| Go API | `127.0.0.1:8080` | HTTP health/readiness and API routes |
| Worker metrics | `127.0.0.1:9091` | Prometheus worker metrics |
| PostgreSQL | deployment-defined | Durable application state and compute queue |
| Python worker process | spawned by Go worker | Executes one bounded job subprocess at a time |

Keep the worker metrics listener on a trusted local interface. It has no authentication and must not be exposed directly to the public internet.

## Prerequisites

- Go version declared in `go.mod` (currently Go 1.24).
- PostgreSQL 16 for the tested local integration baseline.
- Python version supported by `workers/python/pyproject.toml` (Python 3.12 through 3.14).
- Python package installed in editable mode from `workers/python`.

Example PowerShell setup:

```powershell
$env:CIP_DATABASE_URL = "postgres://postgres:postgres@127.0.0.1:5432/cip?sslmode=disable"
python -m pip install -e .\workers\python
```

Use credentials and database names appropriate to the local environment; the example is not a production secret-management recommendation.

## Start and stop

Run each command from the repository root in a separate terminal.

1. Apply embedded database migrations:

```powershell
go run ./apps/migrate
```

2. Start the API:

```powershell
go run ./apps/api
```

3. Start the compute worker:

```powershell
go run ./apps/worker
```

Stop processes with Ctrl+C. The API uses its configured shutdown timeout. The worker cancels its active Python subprocess and deliberately leaves the active job lease to expire; a replacement worker can then reclaim the job. Do not interpret an interrupted job as immediately failed.

Relevant configuration:

| Variable | Default | Notes |
|---|---|---|
| `CIP_DATABASE_URL` | unset | Required by migrate and worker; optional for API bootstrap |
| `CIP_HTTP_ADDR` | `127.0.0.1:8080` | API bind address |
| `CIP_SHUTDOWN_TIMEOUT` | `10s` | API graceful-shutdown deadline |
| `CIP_DATABASE_HEALTH_TIMEOUT` | `3s` | Database startup health timeout |
| `CIP_WORKER_METRICS_ADDR` | `127.0.0.1:9091` | Worker metrics bind address |
| `CIP_PYTHON_EXECUTABLE` | platform default | `python3` or `python` |
| `CIP_PYTHON_WORKING_DIR` | `workers/python` | Python package working directory |
| `CIP_WORKER_ID` | hostname and PID | Override to identify a worker instance |
| `CIP_WORKER_LEASE_DURATION` | `30s` | Job lease |
| `CIP_WORKER_HEARTBEAT_INTERVAL` | `10s` | Must be less than half the lease |
| `CIP_WORKER_POLL_INTERVAL` | `1s` | Queue polling interval |
| `CIP_WORKER_RETRY_DELAY` | `5s` | Delay for retryable worker failures |

The worker also validates that the Python source directory exists before starting.

## Health and readiness checks

- `GET http://127.0.0.1:8080/healthz` is process liveness. A successful response means the API process can answer HTTP; it does not prove PostgreSQL is reachable.
- `GET http://127.0.0.1:8080/readyz` checks PostgreSQL with a bounded one-second ping when `CIP_DATABASE_URL` is configured. A database ping failure returns HTTP 503 with a generic `not_ready` response.
- If the API starts without `CIP_DATABASE_URL`, it logs a warning and `/readyz` has no database dependency check. For normal CIP operation, configure the database and run migrations.
- `GET http://127.0.0.1:8080/metrics` exposes API request metrics.
- `GET http://127.0.0.1:9091/metrics` exposes worker queue, heartbeat, active-job, completion, and execution-duration metrics.
- The worker currently has no dedicated `/healthz` or `/readyz` endpoint. Its process exit status/logs and local metrics endpoint are the available operational signals; an available metrics listener alone does not prove that a job can be claimed or completed.

Quick PowerShell checks:

```powershell
Invoke-WebRequest http://127.0.0.1:8080/healthz
Invoke-WebRequest http://127.0.0.1:8080/readyz
Invoke-WebRequest http://127.0.0.1:8080/metrics
Invoke-WebRequest http://127.0.0.1:9091/metrics
```

## Failure handling

### API reports not ready

1. Confirm PostgreSQL is running and reachable using the configured `CIP_DATABASE_URL`.
2. Check the API structured logs for startup or dependency failures; do not expose connection strings or credentials in shared logs.
3. Confirm migrations have been applied by running `go run ./apps/migrate`.
4. Recheck `/readyz`. Do not treat `/healthz` alone as database readiness.

### Worker exits while claiming a job

The supervisor treats a claim/database error as a fatal run error rather than polling in a tight loop.

1. Check PostgreSQL availability and worker logs.
2. Restore database connectivity.
3. Restart the worker process.
4. Inspect worker metrics after restart. Do not manually change job lease columns to force recovery.

### Database interruption during active execution

If a heartbeat fails because the database is unavailable, the supervisor cancels the Python subprocess and does not persist a success or failure without a confirmed lease operation.

1. Restore PostgreSQL connectivity.
2. Restart the worker if it exited.
3. Allow the lease to expire; a worker can reclaim the job while attempts remain.
4. If the attempt limit is exhausted, the queue marks the expired job failed during a subsequent claim cycle. Inspect the job state through the owning application/repository workflow when available.

### Worker process termination or host restart

An abrupt stop may leave a job in `running` until its lease expires. A replacement worker reclaims it when eligible. Stale workers cannot heartbeat or persist results after lease ownership is lost. Avoid starting multiple processes with the same explicit worker ID; use unique worker IDs for concurrently running instances.

### Queue full or oversized job

- `ErrQueueFull` means the configured pending-job capacity (default 10,000 queued plus running jobs) has been reached. Producers should apply bounded delay/backoff before retrying; do not busy-loop.
- JSON payloads and persisted results are each limited to 1 MiB. Reduce the request/result size or store large artifacts through a future artifact-storage capability; do not raise limits without reviewing memory and transport bounds.
- An oversized successful result is converted by the supervisor into a terminal, non-retryable `RESULT_TOO_LARGE` job failure. Retrying the same result will not fix it.

## Metrics interpretation

Worker metric labels are fixed allowlists. Job IDs, worker IDs, correlation IDs, job types, payloads, and error messages are intentionally excluded. Counters and histograms reset on process restart; use a Prometheus scraper for historical retention.

Useful signals:

- Rising `cip_worker_queue_poll_total{result="error"}`: queue/database claim errors.
- Rising `cip_worker_heartbeats_total{result="error"}`: heartbeat/database errors.
- `cip_worker_active_jobs`: active execution count in this process (currently bounded to one per supervisor).
- `cip_worker_job_completions_total{outcome="lease_lost"}`: work stopped after lease ownership was lost.
- `cip_worker_job_execution_duration_seconds`: execution duration distribution.

Metrics are diagnostic signals, not a substitute for application-level job inspection.

## Recovery verification

Run the automated checks from the repository root:

```powershell
go test ./...
go test -race ./...
go vet ./...
python -m pytest workers/python/tests
```

PostgreSQL integration tests are enabled by `CIP_TEST_DATABASE_URL`; without it, those tests are skipped. Use an isolated test database, never a development or production database, for integration tests.

The current tests cover queue lifecycle and lease recovery, stale-worker rejection, worker shutdown, claim-time database failure, and heartbeat-time database interruption. These tests verify expected control flow; they are not a substitute for a production disaster-recovery drill.

## Known operational gaps

- No dedicated worker liveness/readiness HTTP endpoint yet.
- No job-inspection API or operator CLI yet.
- No automated backup/restore workflow or retention policy yet.
- No distributed tracing or persistent metrics storage included in the application.
- No automatic database reconnect loop in the supervisor after a claim failure; restart the worker after restoring connectivity.
