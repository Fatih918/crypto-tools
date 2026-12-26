# M14.5 final-test evidence report API

## Purpose

Expose a completed final-test execution as a read-only, machine-readable report sourced exclusively from its immutable evidence artifact. The endpoint must not rerun M13, resolve candles, recompute metrics, or infer missing values.

## Resource

`GET /api/v1/experiments/{experiment_id}/test-partitions/{execution_id}/report`

- `experiment_id` is a canonical lowercase UUID.
- `execution_id` is the canonical lowercase 64-character SHA-256-derived test execution identity.
- Query parameters are rejected; this first contract has one representation and no unbounded filters.
- A successful response contains the experiment/execution/run identities, frozen artifact and input fingerprints, result fingerprint, evidence schema version, evidence payload SHA-256, UTC creation timestamp, and the persisted versioned report payload.
- The database repository verifies the evidence payload digest before the handler can return it.
- The handler compares the requested experiment ID with the persisted evidence identity; cross-experiment lookups return 404.
- Missing evidence returns 404; unsupported methods return 405; integrity/read failures fail closed with 500; unavailable repository wiring returns 503.
- Responses use `Cache-Control: private, no-store`. Storage internals are never exposed.

## Source-of-truth boundary

The report is a presentation of the persisted M14.5 final-test evidence manifest. It contains the already-persisted performance metrics and result-ledger counts, and is explicitly not a replacement for the canonical M13 result ledger. It does not claim metrics that are absent from the evidence schema. Rich comparison, multi-window aggregation, and downloadable XLSX report artifacts are separate increments under M14.5.5/M14.6.

## Acceptance

- API contract tests cover successful response, missing evidence, cross-experiment isolation, invalid IDs, query rejection, method rejection, and repository failure.
- HTTP server tests prove the route is registered.
- Existing backtest routes remain unchanged.
