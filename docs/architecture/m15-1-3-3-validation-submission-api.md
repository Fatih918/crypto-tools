# M15.1.3.3 — Validation protocol and evaluation submission API

## Routes

### Create or replay an immutable validation protocol

`POST /api/v1/experiments/{experiment_id}/validation-protocols`

The strict request DTO accepts only:
- `development`
- `validation`
- `walk_forward`
- `final_test`

The caller cannot supply `base_input`, dataset identity, strategy parameters, trading costs, carry costs, engine version, metrics, or run manifests. The application reads the immutable experiment plan and uses its persisted M13 reproducibility input as the sole protocol base. The domain builder validates all windows and computes the protocol fingerprint. Identical protocol writes replay the existing immutable record; a conflicting identity fails closed.

The response contains protocol identity, base-input fingerprint, and declared windows, but omits the full M13 base input.

### Derive and submit one evaluation

`POST /api/v1/experiments/{experiment_id}/validation-protocols/{protocol_fingerprint}/evaluations`

The strict request DTO accepts only:
- `role`
- `window_id`
- optional bounded `max_attempts`

The application integrity-reads the persisted protocol, derives the evaluation manifest from the declared role/window, persists that immutable manifest, and calls the M15.1.3.1 dispatch service. Queue admission remains reference-only and atomic with its accepted attempt record. Admission timestamps are canonicalized to PostgreSQL microsecond precision before the immutable attempt payload and normalized timestamp column are written. The API never accepts or constructs a client-supplied M13 input, range, run ID, metrics, or queue payload.

A manifest is persisted before queue admission. This is intentionally retry-safe rather than one large transaction: if queue admission fails, the immutable manifest remains available and the dispatch service records the failed admission attempt. Retrying the same endpoint derives the same evaluation identity and may create the next explicit queue-admission attempt; an already accepted evaluation replays its original queue job.

## Trust boundaries and validation

- Experiment IDs and protocol fingerprints must be canonical.
- Unknown JSON fields, trailing JSON values, query parameters, and oversized bodies are rejected (protocol bodies are capped at 512 KiB; evaluation bodies at 8 KiB).
- Protocol creation derives all M13 assumptions from the immutable parent experiment plan.
- Evaluation submission reads the protocol through the repository's digest, normalized-column, domain-fingerprint, and parent-plan integrity checks.
- The manifest builder selects only a protocol-declared role/window and narrows only the evaluation range.
- The worker continues to re-resolve the manifest at lease time; HTTP responses never become worker authority.
- Responses use `Cache-Control: private, no-store` and expose fingerprints/references, not M13 input or result data.

## Response semantics

- Protocol creation: `201 Created`; identical replay: `200 OK`.
- New evaluation admission: `202 Accepted`; accepted replay: `200 OK`.
- Invalid JSON/unknown fields/query parameters: `400 Bad Request`.
- Unknown experiment/protocol: `404 Not Found`.
- Invalid temporal protocol or role/window: `422 Unprocessable Entity`.
- Queue capacity rejection: `429 Too Many Requests`.
- Persistence/dispatch dependency failures: `500` or `503` according to the failure boundary.

The API is registered only when PostgreSQL is configured. Without a database, the route returns an explicit unavailable response rather than pretending to accept work.
