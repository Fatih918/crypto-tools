# M14.5.3 — Sample-level leakage enforcement

## Purpose

Validate every candidate observation against the actual information-availability and outcome intervals, after the fixed-duration M14.5.2 purge/embargo transformation.

## Sample contract

Each sample declares:

- a unique stable sample ID;
- exactly one target partition (`train`, `validation`, or `test`);
- a half-open UTC feature interval `[feature_start, feature_end)`;
- `available_at`, the earliest timestamp at which all declared features are known and the decision can be made;
- a half-open UTC outcome interval `[outcome_start, outcome_end)`.

A sample is accepted only if its complete feature interval is contained in that partition's usable range, `feature_end <= available_at`, its decision timestamp lies inside the usable range, `outcome_start >= available_at`, and its complete outcome interval is contained in the same usable range. The half-open partition end is exclusive, so a decision at the end boundary is rejected while an outcome ending exactly at the boundary is allowed.

Malformed batches fail closed: empty or oversized batches, blank/duplicate sample IDs, and unknown partition names are errors. Individual temporal violations are returned as explicit rejections with stable reasons; they are never silently dropped. Input is sorted by sample ID before output and fingerprinting, so caller ordering does not affect the result.

## Identity and boundedness

`SampleWindowValidation` binds the source dataset fingerprint and M14.5.2 leakage-safe split fingerprint. Its SHA-256 fingerprint covers schema version, accepted samples, rejected sample IDs/reasons, and per-partition accepted/rejected counts. Maximum batch size is 100,000 samples.

## Limitations

This contract validates caller-supplied feature and outcome intervals; it does not derive those intervals from raw feature pipelines or M13 backtest artifacts. The production OOS execution path must construct windows from authoritative signal/feature provenance and the actual M13 evaluation horizon, then require this validation result before admitting samples into parameter selection or final test evaluation. This PR does not add persistence, OOS run orchestration, or walk-forward scheduling.
