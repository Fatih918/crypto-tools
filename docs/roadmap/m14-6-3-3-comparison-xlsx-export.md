# M14.6.3.3 — Comparison XLSX export addendum

This addendum records the M14.6.3.3 exit contract alongside the controlled implementation roadmap.

- [x] Add a read-only XLSX route backed by the integrity-verifying comparison report repository.
- [x] Generate a deterministic four-sheet OOXML workbook from persisted comparison artifact values.
- [x] Preserve exact decimal values as text; never convert them through binary floating point.
- [x] Encode all cells as inline strings to prevent formula injection from untrusted identifiers.
- [x] Enforce a 5,000-source export bound and validate canonical cohort/observation ordering.
- [x] Cover workbook structure, exact values, formula-safe text, HTTP errors, and route dispatch with tests.

Route: `GET /api/v1/experiments/{experiment_id}/comparisons/{cohort_fingerprint}/report.xlsx`.

The export does not recalculate metrics, rerun M13, read market data, rank strategies, or mutate persisted artifacts. It shares the same immutable artifact and repository integrity boundary as M14.6.3.2. The synchronous bounded implementation deliberately avoids introducing a second queue/storage lifecycle; materially larger exports require a separately designed asynchronous lifecycle.
