# Standalone Python worker application

The `apps/worker` executable is the deployable Go entry point for the compute worker. It composes the existing PostgreSQL job repository, bounded Python subprocess executor, and queue supervisor. It does not introduce a second queue or a separate service protocol.

## Startup and lifecycle

1. Load shared platform configuration and worker-specific environment settings.
2. Require `CIP_DATABASE_URL` and establish a bounded PostgreSQL pool.
3. Construct the durable compute-job repository.
4. Start the Python JSONL module as a bounded subprocess for each claimed job.
5. Poll and claim one job at a time; renew its lease while computation runs.
6. Persist successful output or typed failure through the repository.
7. On SIGINT/SIGTERM, cancel the active subprocess and leave its lease to expire. Another instance can reclaim the job after lease expiry.

The worker does not apply database migrations. Run `go run ./apps/migrate` as a separate deployment step before starting API or workers.

## Configuration

| Variable | Default | Description |
|---|---:|---|
| `CIP_DATABASE_URL` | required | PostgreSQL connection URL |
| `CIP_DATABASE_MAX_CONNS` | `10` | Maximum pool connections |
| `CIP_DATABASE_MIN_CONNS` | `1` | Minimum pool connections |
| `CIP_DATABASE_HEALTH_TIMEOUT` | `3s` | Startup ping timeout |
| `CIP_PYTHON_EXECUTABLE` | `python3` (Windows: `python`) | Python interpreter executable |
| `CIP_PYTHON_WORKING_DIR` | `workers/python` | Python package root containing `src/cip_compute` |
| `CIP_WORKER_ID` | hostname and process ID | Stable identity for this worker process |
| `CIP_WORKER_LEASE_DURATION` | `30s` | Queue lease duration (3s–24h) |
| `CIP_WORKER_HEARTBEAT_INTERVAL` | `10s` | Must be less than half the lease duration |
| `CIP_WORKER_POLL_INTERVAL` | `1s` | Delay when no job is available |
| `CIP_WORKER_RETRY_DELAY` | `5s` | Delay before retrying retryable failures |

The Python source directory is added to `PYTHONPATH`; an editable package installation is not required for local execution.

## Current execution scope

The JSONL runtime currently has no built-in computation handlers. A job with an unregistered `job_type` is returned as a typed, non-retryable `UNKNOWN_JOB_TYPE` failure. This application milestone validates process wiring and queue lifecycle; it does not claim that indicators or backtests are implemented. Computation handlers will be introduced with their respective intelligence milestones.

Each worker instance executes one job at a time. Horizontal throughput can be increased by running multiple instances; per-process concurrency is intentionally deferred until resource and database limits are measured.
