# M14.5.5 — deterministic walk-forward schedule

## Scope of this increment

This increment defines a pure, deterministic schedule contract. It does not persist schedules, enqueue window jobs, select parameters, execute M13, aggregate metrics, or produce XLSX. Those remain separate implementation gates.

## Window modes

- **Rolling:** each fixed-duration window advances its start and end by the configured step.
- **Anchored:** the source start remains fixed and each subsequent window extends the end by one configured step.

Each complete window independently builds the existing chronological train/validation/test split and applies the existing purge/embargo policy. Boundaries, window duration, step, purge, and embargo must align to the least common multiple of the declared timeframes.

## Immutable identity

The schedule binds:
- dataset SHA-256 fingerprint;
- strategy/parameter fingerprint;
- engine version;
- metric version;
- execution-cost assumptions SHA-256 fingerprint;
- normalized UTC source and per-window boundaries;
- ordered instrument/timeframe scopes;
- split ratios and purge/embargo policy.

Each window receives a deterministic ID derived from those inputs and its split fingerprints. The complete schedule has its own SHA-256 fingerprint. Changing any bound identity or schedule parameter produces a different identity.

## Leakage and test-window policy

Train, validation, and test ranges are created independently for every window using the existing chronological split and leakage-safe split implementation. Test ranges must be disjoint and strictly chronological. A schedule that would count the same test interval twice is rejected; callers must increase the step duration.

Earlier completed windows may become historical data for later windows. This is a forward-only progression: a later window cannot influence an earlier window. Parameter-selection policy, frozen per-window selection artifacts, and execution isolation are not implemented by this pure scheduling contract.

Incomplete trailing windows are retained in `skipped_windows` with an explicit index, available range, and reason. The schedule is bounded to 1,000 candidate windows.

## Acceptance

Unit tests cover rolling and anchored progression, deterministic identity under scope reordering, explicit insufficient-history records, disjoint test ranges, overlap rejection, timeframe alignment, and identity changes when metric versions change.

## Remaining work

- Persist immutable schedules and window lifecycle records.
- Define per-window selection policy and prove that only that window's train/validation data informs selection.
- Execute each untouched window test through the dedicated final-test worker and bind evidence to the exact schedule/window identity.
- Add PostgreSQL acceptance for retry, partial completion, idempotent replay, and failure isolation.
- Aggregate all windows and create a user-facing report/XLSX artifact from persisted evidence.
