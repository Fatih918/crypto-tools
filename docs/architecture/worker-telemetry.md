# Worker telemetry

The standalone compute worker exposes a local Prometheus text endpoint at
`http://127.0.0.1:9091/metrics` by default. Override the bind address with
`CIP_WORKER_METRICS_ADDR`. Keep this endpoint on a trusted interface; it has
no authentication layer and should not be exposed directly to the public internet.

## Metrics

- `cip_worker_queue_poll_total{result}`: queue poll outcomes (`empty`, `claimed`, `error`).
- `cip_worker_jobs_claimed_total`: jobs claimed by this process.
- `cip_worker_heartbeats_total{result}`: lease heartbeat outcomes (`renewed`,
  `cancellation_requested`, `lease_lost`, `error`).
- `cip_worker_job_completions_total{outcome}`: execution outcomes
  (`succeeded`, `failed`, `cancelled`, `shutdown`, `lease_lost`, `error`).
- `cip_worker_active_jobs`: jobs currently executing in this process.
- `cip_worker_job_execution_duration_seconds`: execution duration histogram.

All labels use fixed allowlists. Job IDs, worker IDs, correlation IDs, job types,
payloads, results, and error messages are never metric labels or metric values.
Counters and histograms are process-local and reset when the worker restarts;
Prometheus is responsible for scraping and retaining historical samples.

The supervisor emits telemetry through an optional observer interface, keeping
the queue lifecycle independent from the exposition implementation. The worker
application wires the observer to the metrics recorder and serves it over a
separate HTTP listener.
