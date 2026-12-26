# M14.5.5.2 — durable walk-forward schedule persistence

## Scope

This increment persists a previously built deterministic walk-forward schedule and its complete windows. It does not choose parameters, dispatch queue jobs, execute M13, or advance window lifecycle state.

## Storage model

Migration `000021_create_experiment_walk_forward_schedules` adds:

- `cip.experiment_walk_forward_schedules`: one immutable JSONB schedule envelope per experiment and schedule fingerprint, including dataset identity and complete/skipped window counts.
- `cip.experiment_walk_forward_windows`: one immutable JSONB row per complete window, with stable window ID/index, full range, and leakage-safe test range.

Both tables have append-only mutation triggers. Foreign keys bind every schedule to an existing experiment and every window to its schedule. The repository additionally verifies that the schedule dataset fingerprint equals the parent experiment dataset fingerprint.

## Repository contract

`ExperimentWalkForwardScheduleRepository.Store`:

1. Rebuilds and validates the supplied schedule from its immutable inputs.
2. Requires an explicit UTC creation timestamp and canonical parent experiment ID.
3. Opens one transaction and locks/reads the parent experiment.
4. Persists the parent schedule and every complete window atomically.
5. Treats an identical schedule fingerprint/payload as an idempotent replay.
6. Rejects invalid or conflicting payloads without modifying prior records.

`Get` reads the schedule and its child windows in one transaction, rebuilds the canonical schedule, verifies its SHA-256 fingerprint, and compares every normalized window row with the canonical window identity and payload. It does not trust JSONB or row counts alone.

Skipped trailing windows remain in the immutable schedule payload and are intentionally not represented as executable window rows.

## Acceptance

PostgreSQL integration coverage verifies first insert, idempotent replay, integrity-checked readback, invalid payload rejection, parent dataset isolation, missing schedule behavior, and append-only database enforcement. A domain unit test proves that changing a nested window field without changing the schedule fingerprint is rejected.

## Deferred

- Per-window train/validation selection artifacts and selection isolation.
- Window execution identities, lifecycle events, queue dispatch, retries, and lease recovery.
- Aggregation of persisted window evidence and downloadable report/XLSX output.
