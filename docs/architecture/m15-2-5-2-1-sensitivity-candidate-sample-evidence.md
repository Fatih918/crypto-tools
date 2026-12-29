# M15.2.5.2.1 — Sensitivity candidate sample-evidence domain

## Purpose

Derive sample-validation evidence for each executed M15 one-factor sensitivity candidate from its persisted M13 simulation result. Reuse the existing M14 leakage-safe split and sample-window validation rules; do not introduce a parallel sampling policy.

## Contract

`SensitivityCandidateSampleEvidence` binds:
- experiment, sensitivity-plan, candidate, and stable execution identities;
- exact M13 run, candidate input fingerprint, and persisted result fingerprint;
- dataset and leakage-safe split fingerprints;
- deterministically reconstructed realized-trade sample windows;
- the complete `SampleWindowValidation` result and its fingerprint;
- a SHA-256 fingerprint over the complete evidence envelope.

Construction requires the candidate execution manifest to match the sensitivity plan candidate and verifies both the manifest fingerprint and the exact M13 input fingerprint. The M13 simulation must validate and use the same dataset. Its realized trades must all belong to the immutable validation partition; evidence from train or final-test ranges fails closed.

## Boundaries

The migration creates `cip.experiment_parameter_sensitivity_sample_evidence`, keyed by experiment, sensitivity fingerprint, and candidate. It binds execution/run/input/result/evidence fingerprints and sample count, retains the complete evidence payload, and rejects UPDATE/DELETE through the database immutability trigger.

The domain builder is paired in this PR with PostgreSQL persistence. The repository resolves the immutable sensitivity plan and candidate manifest, successful candidate-to-run binding, latest successful lifecycle event, integrity-verified M13 result, and persisted selection artifact/split before constructing evidence. It persists an immutable JSONB envelope with a SHA-256 digest and verifies reads by rebuilding the artifact from those authoritative sources. Identical writes are idempotent; conflicting evidence is rejected. No sample counts or fingerprints are accepted from an HTTP caller.

The artifact covers realized trades only, matching the existing M14 sample policy. It does not reinterpret portfolio-rejected signals as zero-return samples.
