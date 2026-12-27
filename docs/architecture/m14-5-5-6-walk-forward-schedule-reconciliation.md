# M14.5.5.6 — Walk-forward schedule reconciliation contract

## Purpose

Define the schedule-level read model that reconciles every canonical schedule window with its persisted selection, immutable test execution, lifecycle, and evidence. The result must describe the full schedule without treating missing or incomplete work as success.

This is a reconciliation contract only. It does not implement aggregation, ranking, profitability claims, XLSX generation, or a new execution path.

## Canonical inputs

The reconciliation boundary is keyed by the exact pair `(experiment_id, schedule_fingerprint)` and must load:

1. The integrity-verified immutable schedule, including all executable windows and explicitly skipped windows.
2. The immutable selection artifact for each executable window, when one exists.
3. The immutable window-test execution identity and complete append-only lifecycle event sequence, when one exists.
4. The immutable evidence manifest for successful executions, when one exists.

Every repository read must verify its existing digest, normalized-column, foreign-key, and identity checks before data enters the read model. The reconciler must not bypass repositories with ad hoc, partially validated JSONB reads.

## Window states

Each executable schedule window is represented exactly once and classified as one of:

- `selection_pending`: no persisted selection exists.
- `execution_not_dispatched`: selection exists, but no execution identity exists.
- `queued`: execution exists and its latest valid lifecycle event is queued.
- `running`: execution exists and its latest valid lifecycle event is running.
- `succeeded`: lifecycle is terminal-success and a matching integrity-verified evidence manifest exists.
- `failed`: lifecycle is terminal-failure.
- `cancelled`: lifecycle is terminal-cancelled.
- `integrity_error`: a required artifact is missing, contradictory, corrupt, or violates identity/lifecycle invariants.

Skipped windows remain distinct schedule entries with their canonical skip reason; they are never represented as failed executions and never counted as completed tests.

## Reconciliation invariants

- The canonical schedule is the only source of the expected executable and skipped window set.
- Output ordering is deterministic by canonical window index.
- Every persisted selection, execution, lifecycle event, and evidence record must bind to the exact experiment, schedule fingerprint, and window identity.
- Duplicate records, orphan records, duplicate window identities, foreign-schedule artifacts, impossible lifecycle transitions, and mismatched execution/evidence fingerprints fail closed.
- A succeeded window requires both a valid terminal `succeeded` lifecycle event and a matching immutable evidence artifact. A lifecycle event alone is insufficient.
- A queued/running/failed/cancelled window must not be upgraded to success because evidence happens to exist.
- Missing records remain explicit pending/not-dispatched states; the reconciler must not synthesize artifacts or infer completion.
- Schedule totals are counts by explicit state, with executable and skipped counts kept separate. No performance metric is calculated in this increment.
- Reconciliation is read-only and deterministic for the same persisted inputs.

## Required acceptance

Unit tests must cover every state, deterministic ordering, skipped-window preservation, duplicate/orphan artifacts, foreign identities, incomplete lifecycle histories, invalid transitions, evidence mismatch, success without evidence, evidence without terminal success, and exact count reconciliation.

PostgreSQL integration tests must load the real immutable repositories and prove that the read model fails closed on corrupted or cross-schedule data. API exposure is a later increment and must consume this reconciled read model rather than reimplementing its rules.

## Explicit non-goals

- Cross-window performance aggregation, pooled ranking, or strategy selection.
- Recalculation of M13 trades, equity, metrics, or candle data.
- Treating skipped, pending, failed, or cancelled windows as successful observations.
- XLSX or other downloadable report generation.
- Live orders, paper-trading execution, or parameter adaptation.

## Exit criteria

A deterministic domain reconciliation result and PostgreSQL-backed repository orchestration exist; all canonical windows and skipped windows are represented exactly once; inconsistent evidence cannot produce a successful schedule state; and full CI passes.


## Implementation progress

The pure Go reconciler is implemented in `internal/experiment/walk_forward_schedule_reconciliation.go`. It validates canonical schedule membership, duplicate/orphan references, execution fingerprints and canonical split/test ranges, lifecycle transitions, and success/evidence coupling. Incomplete or contradictory per-window lifecycle/evidence combinations are represented as `integrity_error`; orphan or cross-schedule input records reject the whole reconciliation.

The PostgreSQL read model is implemented in `internal/platform/database/experiment_walk_forward_schedule_reconciliation_read_model.go`. It loads the canonical schedule and each selection/execution/evidence artifact through the existing integrity-verifying repositories. Execution lifecycle history is read in full and validated by `ListEvents`; the execution-ID query is only an index lookup and never the source of artifact truth.

Acceptance coverage now includes deterministic pending/skipped output, duplicate and orphan selection rejection, missing lifecycle classification, successful lifecycle requiring matching evidence, evidence attached to a non-successful execution, persisted selected-but-not-dispatched reconciliation, and fail-closed behavior when persisted selection data is corrupted. PostgreSQL/full-suite CI remains the exit gate.
