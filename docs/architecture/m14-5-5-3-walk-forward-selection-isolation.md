# M14.5.5.3 — Walk-forward window selection isolation

## Status and scope

This document defines the isolation boundary for selecting parameters independently inside each persisted walk-forward window. It is a contract, not proof that execution or persistence currently enforces the rules.

**M14.5.5.3.1 and M14.5.5.3.2 are implemented and merged.** The repository stores one immutable selection per schedule window, verifies the persisted schedule and plan, validates train/validation M13 run references, and performs integrity-checked read-back. This increment adds an application preflight gate that binds a read to the exact requested schedule/window and invokes downstream work only after the repository integrity read succeeds. PostgreSQL corruption acceptance and callback-isolation tests cover fail-closed behavior. A supervisor-level acceptance test now proves that cross-window identity and repository-integrity failures stop before managed execution or finalization. That test uses a controlled queue/reader double; it does not yet prove the same behavior against the PostgreSQL queue and real persisted test/future-window evidence. This is not yet a registered walk-forward worker. Do not mark M14.5.5.3 complete yet.

## Isolation model

Each executable schedule window is an independent research experiment:

- One window ID and the immutable schedule fingerprint identify the selection scope.
- The window's dataset fingerprint, strategy fingerprint, engine version, metric version, and execution-cost fingerprint must match the parent schedule identity.
- The window's own chronological split and leakage-safe split are the only permitted temporal scope for candidate selection.
- Candidate train and validation runs must be derived from that window's leakage-safe usable train and validation ranges. The window's test range is never a candidate-selection input.
- Candidate ranking, eligibility, tie-breaking, policy thresholds, and policy revision may use only train/validation evidence from the same window.
- A selection artifact from another window, even in the same schedule and on the same dataset, is not interchangeable.

## Strict temporal isolation

The default policy is **strict independent windows**:

1. A window's selection is computed only from that window's train/validation observations and immutable predeclared policy.
2. Earlier completed windows are not inputs to later-window candidate ranking, parameter generation, eligibility, threshold adjustment, or policy revision.
3. Later windows and their observations can never influence an earlier window's selection.
4. No cross-window warm-start, adaptive search, online learning, or pooled ranking is permitted in this milestone.
5. If a future milestone introduces historical carry-forward, it must be a separately versioned policy with explicit causal cutoffs and its own leakage tests. It must not silently change this contract.

The schedule fingerprint includes the complete deterministic schedule, including later window metadata. That metadata is identity, not market evidence. Selection must not load or inspect future-window candles, M13 results, metrics, or sample evidence.

## Required selection artifact identity

A durable per-window selection artifact must bind at least:

- schema version;
- parent schedule fingerprint;
- exact window ID and index;
- window range, chronological split fingerprint, and leakage-safe split fingerprint;
- dataset, strategy, engine, metric, and execution-cost identities;
- immutable window-specific experiment-plan fingerprint;
- selection-policy fingerprint and candidate-set fingerprint;
- every candidate's terminal outcome and train/validation evidence references;
- selected candidate or explicit no-selection reason;
- deterministic artifact fingerprint.

The artifact must not contain test-partition results or future-window evidence references. Every successful candidate must have separate train and validation M13 run/result/input/sample-validation fingerprints. Failed or cancelled candidates remain visible and carry no successful partition evidence.

## Validation requirements

The domain validator must fail closed when:

- the supplied schedule is invalid or its fingerprint does not match its complete payload;
- the window ID/index is absent, duplicated, skipped, or does not exactly match one canonical schedule window;
- the supplied plan range, dataset, strategy, implementation, engine, metric, or execution-cost identity differs from the selected window/schedule scope;
- the window-specific split or leakage-safe split differs from the schedule's canonical window split;
- any candidate evidence references a test partition, another window, another schedule, or a range outside the current window's train/validation usable ranges;
- any test or future-window result, metric, sample artifact, or candle resolver is consulted during selection;
- candidate coverage is incomplete, non-terminal, duplicated, or has inconsistent train/validation evidence;
- the artifact fingerprint does not cover all supplied fields.

A validator must recompute canonical fingerprints from supplied payloads. Comparing only a stored fingerprint with a rebuilt expected fingerprint is insufficient if mutable supplied fields are not independently hashed.

## Persistence and worker acceptance

The PostgreSQL repository must reload the immutable schedule and window from canonical persisted records, rebuild the expected window, validate the artifact against the persisted window-specific plan, and enforce append-only storage with idempotent identical writes. Reads must repeat integrity and source-reference validation.

The worker acceptance must prove:

- a valid window selection can be persisted and read back;
- replay is idempotent and conflicting artifacts are rejected;
- changing the window ID while retaining another window's artifact is rejected;
- cross-window M13 run references are rejected even when dataset and strategy identities match;
- test-partition evidence is rejected before resolver/executor invocation;
- a future-window result reference is rejected before resolver/executor invocation;
- corruption of persisted artifact payload is rejected before resolver/executor invocation;
- lifecycle and queue state remain unchanged on every rejected path.

## Explicit non-goals

- Dispatching or executing walk-forward test partitions.
- Cross-window aggregation, pooled candidate ranking, or performance reporting.
- Adaptive parameter search or carrying earlier-window choices into later windows.
- Changing the existing M14.5.4 frozen final-test workflow.
- Profitability claims or live trading.

## Implementation sequence

1. **M14.5.5.3.1 — Domain identity and validation:** introduce the immutable window-selection envelope and pure validation against the canonical schedule window and window-specific experiment plan. Add deterministic fingerprint and negative-path unit tests.
2. **M14.5.5.3.2 — Durable PostgreSQL artifact (implementation in PR #236; CI pending):** migration `000022_create_experiment_walk_forward_window_selections` adds one append-only row per experiment/schedule/window. `ExperimentWalkForwardWindowSelectionRepository` verifies the persisted canonical schedule and immutable plan, validates the embedded `SelectionArtifact` and its referenced successful M13 runs, persists atomically, treats identical replay as idempotent, rejects a conflicting artifact, and repeats integrity checks on read. PostgreSQL integration coverage includes create/replay/read-back, conflict, missing record, and append-only mutation rejection. This does not yet prove worker-level resolver isolation.
3. **M14.5.5.3.3 — Preflight boundary and supervisor gate (partially implemented):** WalkForwardWindowSelectionPreflight integrity-reads the persisted artifact for the exact schedule/window and runs downstream work only after identity validation. Unit tests prove cross-window and repository integrity failures do not invoke the callback; PostgreSQL acceptance corrupts the persisted JSON payload with the immutable trigger restored and proves read-back fails closed. The supervisor acceptance test verifies that a managed preflight rejection prevents execution and all success/failure/cancellation finalizers; its queue is a controlled test double, and the persisted reader is stubbed. Remaining exit criteria: PostgreSQL-backed supervisor acceptance using persisted test/future-window and cross-window evidence, proving durable queue and domain lifecycle invariance. Do not mark M14.5.5.3 complete yet.
4. **M14.5.5.4 — Window execution lifecycle:** only after selection isolation is accepted, add per-window test execution identity, queue lifecycle, retries, leases, and finalization.
