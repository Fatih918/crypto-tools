# M14.5.4.5.3.1 — Partition sample evidence domain

## Purpose

Bind realized trade-backed sample provenance to the exact successful M13 run produced by one immutable train or validation partition execution. The domain artifact is the handoff contract for later durable evidence persistence and selection orchestration.

## Artifact identity

`PartitionSampleEvidence` binds:

- experiment, partition execution, and candidate trial IDs;
- exact train or validation partition;
- M13 run ID, successful attempt number, UTC completion timestamp, and event result fingerprint;
- immutable experiment plan fingerprint;
- immutable partition M13 input fingerprint;
- dataset and leakage-safe split fingerprints;
- deterministically ordered raw sample windows;
- the full `SampleWindowValidation` result, including accepted/rejected windows and per-partition counts;
- a SHA-256 fingerprint over the complete envelope.

## Construction rules

`BuildPartitionSampleEvidence` accepts only a successful lifecycle event with a positive attempt, explicit UTC completion time, canonical M13 run binding, and lowercase SHA-256 result fingerprint. The execution must be a supported train/validation identity whose dataset, split, input, plan, and exact usable range are valid. The M13 simulation must validate and match the execution dataset/run.

The builder calls `BuildTradeSampleWindows` and `ValidateSampleWindows`; it does not derive synthetic outcomes. Every reconstructed trade must map to the same partition as the execution. Any foreign-partition trade fails closed. Purge/embargo samples remain represented and are classified by the sample validator rather than silently removed.

`ValidatePartitionSampleEvidence` rebuilds the entire artifact from the supplied authoritative execution, event, split, and M13 simulation, then compares the canonical JSON envelope and fingerprint. This catches mutation of raw windows, validation results, and source identities.

## Scope and limitations

- This is a pure domain artifact. It does not load PostgreSQL results, independently verify the persisted M13 result fingerprint, or persist sample evidence.
- The application/repository layer must load only the run bound by the latest successful partition event, use the M13 result repository's integrity-checked reconstruction, and compare the stored result digest with the event before calling the builder.
- Only realized trades are samples. Portfolio-rejected signals are not assigned fabricated zero-return labels.
- A successful run with zero realized trades currently cannot produce this artifact because the existing trade-window builder rejects empty trade sets. The later evidence/selection integration must introduce an explicit zero-sample and candidate-ineligibility representation; it must not invent samples or silently drop the trial.
- Test partition remains unavailable to this selection evidence contract.
- No selection artifact is produced by this increment.

## Tests

Unit tests cover train and validation binding, event/run/result/input identity checks, dataset and split mismatches, cross-partition trade rejection, and tamper detection. PostgreSQL persistence and worker-level evidence assembly are subsequent increments.
