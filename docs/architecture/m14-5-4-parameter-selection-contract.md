# M14.5.4 — Chronological parameter selection contract

## Purpose

M14.5.4 defines how a bounded M14.4 parameter experiment may select one exact strategy configuration using chronological training and validation evidence. The final test partition is reserved for a later, one-time evaluation after the selection artifact is frozen.

This is a research-selection contract, not a profitability claim and not a walk-forward implementation.

## Evidence model

Each candidate configuration must be evaluated independently on the training and validation ranges using the same:

- strategy ID and version;
- implementation ID;
- immutable dataset fingerprint and declared instrument/timeframe scope;
- source split and leakage-safe split fingerprints;
- execution engine and metric versions;
- fee, spread, slippage, sizing, and supported carry assumptions.

The only intended independent variable between candidates is the normalized parameter set. A candidate's training and validation runs must use the exact same parameter fingerprint. Each run must retain its own immutable M13 run/result identity and result fingerprint.

The train and validation result ranges must match the corresponding source partition ranges. A result from a combined train-through-test range is not acceptable evidence for this selection stage.

## Mandatory sample provenance gate

For each candidate and each evaluated partition:

1. Derive realized-trade sample windows with `BuildTradeSampleWindows`.
2. Validate the windows against the same `LeakageSafeSplit` using `ValidateSampleWindows`.
3. Require the expected partition identity and reject any sample whose feature or outcome interval crosses the partition's usable range.
4. Preserve and disclose rejected windows. Do not silently filter them or reinterpret rejected/failed portfolio orders as zero-return outcomes.
5. Enforce a policy-declared minimum accepted sample count. A candidate below the threshold is ineligible, not assigned an invented score.

The sample validation artifact fingerprint and counts become part of the selection evidence. A missing validation artifact, dataset mismatch, split mismatch, incomplete provenance, or malformed sample batch fails closed.

The current realized-trade label set is intentionally incomplete for signals that were rejected before execution. Those signals must not be treated as realized outcomes; a separate explicit labeling policy is required before they can be included.

## Selection policy

Selection must be governed by an immutable, versioned policy declared before evaluating candidate results. The policy must define:

- the primary validation metric and direction (maximize or minimize);
- any hard eligibility constraints, including minimum accepted train/validation sample counts and optional maximum drawdown or exposure limits;
- how missing, non-finite, or unavailable metrics make a candidate ineligible;
- deterministic tie-breaking, using only validation evidence and stable candidate identity;
- how failed, cancelled, rejected, and otherwise incomplete trials are represented.

No default objective is inferred from win rate. A policy may use net-of-cost return or another explicitly defined metric, but its meaning, units, aggregation, and version must be fixed before results are inspected. Training evidence is available for diagnostics and predeclared eligibility/stability constraints; validation evidence governs the final candidate ranking.

Every enumerated trial remains visible. Failed or cancelled trials are not deleted from the candidate set or silently treated as successful zero-return observations. Selection cannot proceed while any trial is non-terminal. Terminal unsuccessful trials are retained as ineligible with their reason.

## Test partition isolation

The test partition is not an input to candidate eligibility, metric computation, ranking, tie-breaking, threshold adjustment, or policy revision. No test metric may be read by the selection operation.

The selection output freezes exactly one selected candidate (or an explicit no-selection outcome), its normalized parameters, policy identity, candidate-set fingerprint, and all train/validation evidence fingerprints. Only after that artifact is immutable may a separate final-test operation execute the selected configuration against the untouched test partition.

If the selected candidate or policy changes after test evaluation, the prior test result is invalid for the new selection and a new untouched test dataset/window is required. Repeatedly inspecting the same test result while changing parameters is test-set leakage.

## Determinism and auditability

The selection artifact must be deterministic for identical immutable inputs. Candidate ordering in the input must not affect the output fingerprint. It must record all eligible and ineligible candidates, the selected candidate (if any), exact metric values, policy constraints, sample counts, and provenance fingerprints.

The candidate set must be bound to the immutable M14.4 experiment plan and include every enumerated trial. Duplicate candidate identities, duplicate normalized parameter fingerprints, mismatched strategy/implementation identity, inconsistent execution assumptions, or mismatched dataset/split identity fail closed.

## Implementation sequence

- **M14.5.4.1 — Domain contract (this increment):** document the evidence, eligibility, deterministic ranking, immutable selection artifact, and test isolation rules. No execution or persistence is added.
- **M14.5.4.2 — Selection domain types and validation:** define immutable policy/candidate/evidence/result contracts, canonical fingerprints, eligibility reasons, and deterministic selection. Unit tests cover mismatched identities, missing trials, incomplete outcomes, sample gates, invalid metrics, ties, and input-order independence.
- **M14.5.4.3 — Partition-specific trial execution inputs:** derive bounded train and validation run inputs from the immutable experiment plan and split without changing candidate parameters or execution assumptions. Test-range inputs must not be constructed by this path.
- **M14.5.4.4 — Durable selection evidence:** persist the frozen selection artifact and its evidence references transactionally, preserving append-only history and idempotency.
- **M14.5.4.5 — PostgreSQL acceptance:** execute representative candidates on train and validation through the real worker pipeline, validate sample windows, freeze one selection, and prove that test data is not loaded or consulted.

## Explicit non-goals

- Final untouched test execution; this belongs to a separate M14.5.5 increment.
- Rolling walk-forward windows; handled after chronological selection and final-test isolation are defined.
- Automatic/adaptive/AI-generated parameter search.
- Re-labeling portfolio-rejected signals as zero-return samples.
- Live trading or profitability guarantees.


## M14.5.4.2 implementation notes

The in-memory domain implementation is in `internal/experiment/selection.go`.

- The policy is schema-versioned and requires a stable ID/version, one supported primary metric, explicit maximize/minimize direction, positive minimum accepted train/validation sample counts, and optional non-negative validation drawdown/exposure limits.
- Supported primary metrics are total return percent, net expectancy per trade, average realized R, profit factor, maximum drawdown percent, and exposure percent. Undefined/unavailable metrics make a candidate ineligible; malformed metric decimals fail closed. Values are compared using exact rational arithmetic, not floating point.
- The evidence set must contain every enumerated M14.4 trial exactly once, and every trial must be terminal. Successful trials require both train and validation evidence. Failed/cancelled trials require an explicit reason and remain in the result as ineligible candidates.
- Partition evidence binds the exact plan, trial, normalized parameter fingerprint, dataset, leakage-safe split, execution assumptions, exact reconstructed partition-specific M13 input fingerprint, usable range, M13 run/result identity, and sample-validation artifact. Train and validation must use the exact usable ranges and share comparable execution and metric policies across all candidates.
- The sample-validation artifact fingerprint is recomputed, accepted sample intervals are revalidated against the usable partition, accepted/rejected sample IDs and partition counts are reconciled, and partition-specific evidence cannot include samples from another partition.
- M13 metric trade counts must reconcile exactly with all realized trade-backed sample windows. If any sample is rejected by provenance validation, that candidate is ineligible: the current aggregate M13 metrics cannot isolate accepted-only outcomes, so using them would mix invalid labels into the score. This is intentionally conservative until a later execution stage can calculate metrics from a filtered accepted-only simulation.
- The selector ranks only the primary validation metric. Training evidence is used for provenance and the predeclared minimum sample threshold. Ties resolve by lexicographically smaller immutable trial ID. Candidate input order does not affect the output artifact fingerprint.
- If no candidate is eligible, the result contains an explicit no-selection reason. The result fingerprint binds policy, plan/dataset/split identity, all candidate dispositions and validation scores, and the selected trial (if any).

This stage deliberately does not execute train/validation runs, persist selection artifacts, read or evaluate the test partition, or implement rolling walk-forward. Those are later increments. The selector accepts only caller-supplied immutable evidence references; persistence and verification of those references are responsibilities of the subsequent application/repository layer.
