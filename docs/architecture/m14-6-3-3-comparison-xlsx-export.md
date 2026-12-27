# M14.6.3.3 — Immutable comparison XLSX export

## Route

`GET /api/v1/experiments/{experiment_id}/comparisons/{cohort_fingerprint}/report.xlsx`

The route accepts only a canonical experiment UUID and lowercase SHA-256 cohort fingerprint. Query parameters are rejected and non-GET methods return 405.

## Source and trust boundary

The handler reads the same `ExperimentResearchComparisonReportRepository.Get` artifact used by the JSON report API. Repository integrity verification is mandatory before workbook generation. The handler also checks that the returned cohort fingerprint matches the requested path.

The workbook serializer is a presentation layer only. It does not call `BuildResearchComparisonMetrics`, rerun M13, read market data, rank strategies, or mutate persistence. It performs structural checks on the already-derived report to ensure cohort/observation ordering and row counts are consistent.

## Workbook contract

The workbook contains four sheets:

- **Summary** — experiment, artifact/cohort/identity fingerprints, schema and metric policy versions, strategy and compatibility identity.
- **Cohort** — canonical source IDs and identity/input/result/evidence fingerprints.
- **Metrics** — per-metric status, sample/availability counts, and persisted mean/median/minimum/maximum.
- **Observations** — each persisted metric value/status bound to its canonical source ID.

All values are serialized as OOXML inline strings. This preserves exact decimal text and prevents untrusted source IDs or labels from being interpreted as spreadsheet formulas. No floating-point conversion is performed.

## Resource and response behavior

The synchronous export is intentionally limited to 5,000 cohort sources. The workbook has a fixed four-sheet schema and at most nine metric series from the comparison report. Oversized or structurally inconsistent artifacts fail closed before response headers are written.

Successful responses use the XLSX MIME type, a deterministic filename derived from the validated path identifiers, the persisted artifact fingerprint in `ETag` and `X-Artifact-SHA256`, `X-Content-Type-Options: nosniff`, and `Cache-Control: private, no-store`.

Missing artifacts return 404; integrity failures return 500; repository unavailability returns 503. Invalid paths return 404, query parameters return 400, and non-GET methods return 405.

## Non-goals

This increment does not create a second export queue, storage lifecycle, or export database table. The comparison artifact is small and bounded independently of raw trade/equity ledgers. If cohort limits or workbook size grow materially, asynchronous export should be introduced as a separate lifecycle rather than silently removing these bounds.
