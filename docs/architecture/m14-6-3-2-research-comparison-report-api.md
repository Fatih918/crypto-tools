# M14.6.3.2 — Read-only research comparison report API

## Route

`GET /api/v1/experiments/{experiment_id}/comparisons/{cohort_fingerprint}/report`

The experiment ID must be a canonical lowercase UUID and the cohort fingerprint a lowercase SHA-256 digest. Query parameters are rejected. Other methods return 405 with `Allow: GET`.

## Read and trust boundary

The handler calls only `ExperimentResearchComparisonReportRepository.Get`. That repository verifies the persisted JSONB digest, artifact fingerprint, cohort/source binding, derived metric report, and normalized database metadata before returning the artifact. The HTTP layer additionally binds the returned cohort fingerprint to the requested path.

The response exposes the artifact schema version and fingerprint, compatibility identity, canonical cohort references, and the descriptive metric report. It does not expose the raw persisted source-metric payload separately.

## Failure behavior

- 404 for malformed route identity, missing artifact, or an artifact belonging to another cohort.
- 400 when query parameters are supplied.
- 405 for non-GET methods.
- 500 when the repository reports an integrity failure.
- 503 when the repository is unavailable or the database read fails.

Responses use `Cache-Control: private, no-store`.

## Non-goals

The endpoint does not accept metric values, write artifacts, rerun M13, resolve market data, recalculate metrics, rank strategies, or generate XLSX files. XLSX export remains M14.6.3.3 and must consume the same verified persisted artifact.
