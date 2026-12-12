# M13.6 reproducible run records

## M13.6.1 — Run manifest and reproducibility input

A backtest run manifest is the provenance envelope for one execution. Its immutable computation input captures:

- Versioned strategy identity and canonical JSON-object parameters.
- Dataset identity, provider, and SHA-256 dataset fingerprint.
- The complete instrument/venue/market/timeframe scope set.
- Explicit UTC evaluation range and universe policy.
- Versioned execution policy, portfolio sizing/cash configuration, trading-cost policy, and funding/borrow carry policy.
- Backtest engine version and performance-metric policy version.

For the current production execution implementation, the only accepted engine identifier is `cip-backtest-engine-v1` (`domain.BacktestEngineVersionV1`). The HTTP boundary and atomic submission service reject any other engine version before queue admission. The worker pipeline independently checks the stored version before resolving a strategy or dataset, so a manually inserted or legacy queued manifest cannot silently execute on a different engine. Historical manifests may retain older identifiers for audit/read purposes; they are not executable unless a compatible engine implementation is explicitly added.

The input fingerprint is SHA-256 over canonical JSON for these fields. Object keys in strategy parameters and instrument scopes are normalized to deterministic order. Run ID, lifecycle timestamps, status, warnings, missing-data observations, and outputs are excluded from the input fingerprint: they describe a particular execution and must not make identical computation inputs appear different.

The fingerprint is not a substitute for the dataset fingerprint. The dataset fingerprint identifies the exact canonical market-data bytes; the run input fingerprint identifies the full configuration and algorithm versions applied to that dataset.

## Lifecycle and provenance

The manifest lifecycle supports queued, running, succeeded, failed, and cancelled states:

- Queued: created timestamp only.
- Running: created and started timestamps.
- Terminal: created, started, and finished timestamps.
- All timestamps must be explicit UTC values and ordered monotonically.

Warnings are non-empty descriptive strings. Missing-data records must identify a declared instrument/timeframe scope, have a valid interval fully inside the evaluation window, and carry a reason. They are observations, not instructions to interpolate, repair, or skip data.

Manifest schema version is explicit. Future incompatible changes require a new schema version. The manifest is an append-only historical record; lifecycle transitions will be represented by repository operations and immutable event/history records in the persistence increments rather than by silently rewriting prior snapshots.

## Boundaries

M13.6.1 defines pure domain contracts and deterministic input fingerprinting only. It does not add PostgreSQL tables, persistence, queue integration, simulation-result storage, metrics storage, HTTP endpoints, or worker orchestration. Those remain separate increments.

The input fingerprint algorithm is based on Go encoding/json canonical object-key ordering and the explicit scope ordering in this version. Any future canonicalization change must be versioned rather than silently changing fingerprints for existing runs.
