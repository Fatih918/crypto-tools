# HTTP telemetry baseline

The API exposes a Prometheus text-format scrape endpoint at `GET /metrics`.

## Metrics

- `cip_http_requests_total`: completed HTTP requests, partitioned by normalized method, route class, and status class.
- `cip_http_request_duration_seconds`: request duration histogram in seconds, with fixed buckets from 5 ms through 10 s.

## Cardinality and privacy

Labels are deliberately bounded:
- Methods are allowlisted; unknown methods become `OTHER`.
- Routes are classified as `health`, `readiness`, or `other`.
- Status codes are grouped into HTTP classes (`2xx`–`5xx`).
- Raw URL paths, query strings, request IDs, user data, and error messages are never metric labels.
- Scrapes of `/metrics` are excluded from request instrumentation.

The implementation uses only the Go standard library and keeps in-process counters. A process restart resets these counters; a Prometheus-compatible scraper is responsible for collection and retention.

## Operational notes

- `/healthz` remains a process liveness endpoint.
- `/readyz` remains the dependency readiness endpoint and returns a generic response without leaking dependency errors.
- `/metrics` is an operational endpoint. Deployments should restrict network access to it at the network or reverse-proxy layer; it is not an authenticated user-facing API.
- The current histogram records request durations after the handler completes. It does not include streaming response support or distributed tracing.

## Validation

Unit tests verify counter and histogram exposition, normalized route labels, and that raw paths are not exposed.
