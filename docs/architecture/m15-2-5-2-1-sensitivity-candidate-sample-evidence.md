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

This is a pure domain increment. It does not persist evidence, resolve database records, create queue jobs, rerun M13, or expose an API. A later application/repository increment must load the immutable sensitivity manifest, successful candidate-to-run binding, verified M13 result, and persisted selection artifact/split before calling this constructor. It must not accept sample counts or fingerprints supplied by an HTTP caller.

The artifact covers realized trades only, matching the existing M14 sample policy. It does not reinterpret portfolio-rejected signals as zero-return samples.
