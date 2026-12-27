# M14.5.5.5 — Walk-forward window evidence report API

## Purpose

Expose one completed walk-forward window test execution as a read-only API resource backed exclusively by its immutable PostgreSQL evidence manifest. This endpoint is a per-window evidence view, not a cross-window aggregate.

## Resource

`GET /api/v1/experiments/{experiment_id}/walk-forward-windows/{schedule_fingerprint}/{execution_id}/report`

- `experiment_id` is a canonical lowercase UUID.
- `schedule_fingerprint` and `execution_id` are lowercase 64-character SHA-256 identities.
- Query parameters are rejected; the first version has one bounded representation.
- The response includes experiment, schedule, execution, window, selection, M13 run, input/result fingerprints, evidence schema version, evidence SHA-256, and the persisted versioned report payload.
- The repository verifies the canonical JSONB digest and normalized manifest columns before the handler can return the payload.
- The handler compares the requested experiment, schedule, and execution identities with the persisted evidence identity. Cross-experiment or cross-schedule lookups return 404.
- Missing evidence returns 404; unsupported methods return 405; invalid paths return 404; query parameters return 400; integrity/read failures fail closed with 500; unavailable wiring returns 503.
- Responses use `Cache-Control: private, no-store`.

## Source-of-truth boundary

The handler reads the immutable per-window evidence repository only. It does not resolve candles, rerun M13, recalculate metrics, infer missing values, or merge results from other windows. The evidence manifest remains authoritative; the M13 result ledger remains the canonical trade/equity source.

This endpoint does not claim that a complete walk-forward schedule has finished. Skipped, queued, running, failed, and cancelled windows are not synthesized into a successful report. A schedule-level report that reconciles every window and skipped-window outcome, comparative metrics, and XLSX export remains separate work under M14.5.5/M14.6.

## Acceptance

- Handler tests cover successful evidence readback, missing evidence, cross-experiment and cross-schedule isolation, invalid IDs, query rejection, method rejection, and repository failure.
- API wiring dispatches final-test and walk-forward report paths to separate handlers.
- HTTP server route tests and the full CI suite pass.
