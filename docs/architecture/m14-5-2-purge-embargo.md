# M14.5.2 — Purge and embargo policy

## Purpose

Apply explicit, deterministic boundary exclusions to chronological train/validation/test partitions. The policy reduces leakage caused by observations whose feature or outcome windows can reach across a partition boundary.

## Contract

- Input must be a complete M14.5.1 `ChronologicalSplit` with a valid source fingerprint. The resulting descriptor remains bound to the same immutable dataset fingerprint and source split fingerprint.
- Purge and embargo are non-negative fixed durations. Both must align to the least common multiple of all declared timeframe intervals.
- The policy is conservative and deterministic:
  - Train: remove a purge interval from its tail.
  - Validation: remove an embargo interval from its head and a purge interval from its tail.
  - Test: remove an embargo interval from its head.
- All usable ranges remain half-open UTC intervals. Empty partitions are rejected rather than silently retained.
- The descriptor records each source range, usable range, exact purged/embargoed interval, and recalculated expected candle counts per scope.
- The leakage-safe fingerprint includes schema version, dataset fingerprint, source split fingerprint, policy durations, usable ranges, exclusions, and counts.
- Zero durations are permitted as an explicit no-exclusion policy. Negative or timeframe-unaligned durations are rejected.

## Implementation

`internal/experiment/purge_embargo.go` exposes `ApplyPurgeEmbargo`. It is a pure domain transformation: it does not read candles, infer sample horizons, persist split metadata, or execute a backtest.

## Important limitation

This fixed-duration boundary policy is a conservative temporal guard, not a complete sample-specific purging algorithm. A later evaluation layer must still verify each signal/label interval against the selected usable range and reject any observation whose actual outcome horizon crosses a boundary. A split passing this contract must not be described as fully leakage-proof until that sample-level check is enforced by the execution workflow.
