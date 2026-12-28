# M15.2.3.1 — Sensitivity candidate execution manifest domain

## Purpose

Define the immutable, deterministic execution identity for one generated sensitivity candidate. This is the boundary between the persisted M15.2.2 sensitivity artifact and later queue admission / M13 execution.

## Canonical source of truth

The builder accepts only the complete sensitivity plan, its immutable parent experiment plan, and a candidate ordinal. It delegates candidate reconstruction to `ParameterSensitivityPlan.InputForCandidate`, which verifies the sensitivity fingerprint, baseline trial/evidence binding, candidate ID, canonical parameter JSON, parameter fingerprint, and exact M13 input fingerprint.

The resulting manifest binds:

- stable execution ID derived from sensitivity fingerprint, candidate ID, and input fingerprint;
- sensitivity fingerprint and candidate ID/ordinal;
- source experiment-plan, selection-artifact, and dataset fingerprints;
- exact validation range;
- complete M13 reproducibility input and its fingerprint;
- manifest schema version and manifest fingerprint.

Queue delivery attempts are intentionally not part of execution identity. They belong to the later dispatch/worker lifecycle and must not create a new candidate execution.

## Validation

`ValidateSensitivityCandidateExecutionManifest` rebuilds the expected manifest from the supplied canonical sensitivity and parent plan. It does not trust the embedded input, execution ID, candidate reference, range, or digest.

The validation range is copied from the sensitivity plan, which is itself bound to the leakage-safe M14 validation selection artifact. No development or final-test range is accepted as an override.

## Explicit non-goals

- No PostgreSQL persistence or migration.
- No queue admission, dispatch attempt, or worker registration.
- No M13 run creation or execution.
- No result metrics or robustness classification.
- No baseline rerun.
- No pairwise interaction or adaptive search.
- No final-test data access.

## Next increments

- M15.2.3.2: atomic reference-only dispatch with immutable job binding and queue-capacity rollback.
- M15.2.3.3: lease-bound candidate-to-M13-run lifecycle, retry/reclaim reuse, and atomic result finalization.
