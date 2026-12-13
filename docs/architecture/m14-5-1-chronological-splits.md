# M14.5.1 — Chronological dataset split contract

## Purpose

Create a deterministic temporal partition of one immutable dataset into train, validation, and test ranges. This is the first building block for M14.5; it does not by itself make a research result leakage-safe.

## Contract

- The split is bound to a 64-character dataset SHA-256 fingerprint, one UTC evaluation range, and one or more exact instrument scopes.
- Ranges are half-open: `[start, end)`. Train ends exactly where validation begins; validation ends exactly where test begins. There are no gaps or overlaps.
- Ratios are caller-configurable integer basis points and must be positive and sum to 10,000. The default is 70% train, 15% validation, and 15% test.
- Boundaries are aligned to the least common multiple of all declared scope intervals. A boundary therefore cannot divide a candle for any scope. Weekly candles retain the existing dataset convention: UTC Monday at 00:00.
- Train and validation interval counts use deterministic floor allocation. The remaining intervals are assigned to test so the three partitions exactly cover the source range.
- Every partition records total expected candle count and expected count per scope. The split fingerprint hashes the schema version, dataset identity, normalized range/scopes, ratios, and all partition ranges/counts.
- Scope ordering is canonicalized before counting and fingerprinting. Duplicate scopes, invalid ratios, invalid dataset fingerprints, unaligned ranges, unsupported timeframes, overflow, and ranges too short to produce three non-empty partitions are rejected.

## Implementation

The pure domain contract is implemented in `internal/experiment/split.go`:

- `BuildChronologicalSplit` builds the immutable split descriptor without loading candle rows, persisting records, or running backtests.
- `DefaultSplitRatios` provides the 70/15/15 starting point; callers can supply another valid ratio.
- `ChronologicalSplit.Fingerprint` is deterministic for equivalent dataset identity, range, scope set, and ratio inputs.

## Explicit limitations

- The builder validates the declared dataset identity/range/scopes and calculates expected candle counts. It does not independently query or verify stored candle rows; the existing dataset snapshot/resolver remains responsible for completeness, finality, quality, and dataset fingerprint integrity.
- These are chronological, disjoint ranges only. Signals or trades whose outcome horizons cross a partition boundary can still contaminate evaluation. Purge and embargo rules are a separate M14.5 increment and must be applied before claiming leakage-safe OOS results.
- This increment does not persist split records, execute train/validation/test runs, select parameters, implement rolling walk-forward windows, or publish performance claims.
