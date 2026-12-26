# M14.5.4.5.4.1 — Frozen selection and untouched test evaluation contract

## Purpose

Define the boundary between validation-based candidate selection and the one-time final evaluation on the previously untouched test partition. The domain identity builder now reconstructs the selected candidate's test-scoped M13 input from a validated selection artifact. It does not load test candles, persist a test execution, create a job, or change the production worker.

## Non-negotiable isolation rules

1. Candidate eligibility, parameter ranking, tie-breaking, and policy validation use train and validation evidence only.
2. No test-partition candle row, aggregate, indicator, pattern, metric, or result may be resolved, loaded, or consulted before a valid selection artifact has been durably persisted and read back with integrity verification.
3. The final-test operation accepts one exact persisted `SelectionArtifact` fingerprint. It must not accept an arbitrary trial ID, parameter map, policy, or caller-supplied selection result as authority.
4. The selected trial must be the artifact's `Selection.SelectedTrialID`, and its immutable plan candidate reference and selection decision must agree. A no-selection artifact cannot be evaluated.
5. The final-test input is reconstructed from the immutable plan and the leakage-safe test `UsableRange`. It must preserve the exact selected trial parameters, strategy/implementation identity, dataset fingerprint, execution assumptions, engine versions, and resource bounds.
6. The test range must not overlap train or validation usable ranges. Purge/embargo boundaries remain authoritative; the test input cannot expand to the raw source test range.
7. The test execution identity binds the exact selection artifact fingerprint, selected trial ID, plan/dataset/split fingerprints, test input fingerprint, and test usable range. A changed selection artifact produces a different identity and cannot reuse a prior test result.
8. Test metrics are reported as final out-of-sample evidence only. They cannot feed back into candidate ranking, policy changes, parameter changes, or another selection over the same test window.

## Required execution sequence

1. Complete every train and validation trial and terminalize all attempts.
2. Assemble and verify each train/validation sample-evidence artifact from persisted M13 results.
3. Build the deterministic selection from the complete candidate set and persist its immutable selection artifact.
4. Read the artifact back through the integrity-verifying repository. Verify its fingerprint, plan, dataset, split, policy, selected trial, and train/validation evidence references.
5. Only after the durable artifact repository has been read back and verified may the application invoke `BuildTestPartitionExecution` with that exact artifact to derive a test-specific identity and exact M13 input. The domain builder validates the artifact fingerprint and selected-candidate evidence, but cannot itself prove that the artifact was persisted or read back; that guarantee belongs to the application service.
6. Persist the immutable test execution identity and its initial `queued` lifecycle event.
7. Queue admission must read back the exact frozen artifact through the integrity-verifying selection repository first, then read back the exact test execution identity and verify that both bind the same artifact fingerprint and selected trial. Only then may it enqueue one idempotent `experiment.test_partition.execute` job in a transaction. The queue payload contains only the experiment ID and test execution ID; it must not carry candles, strategy parameters, or an M13 input. The train/validation dispatcher remains separate and must never dispatch test.
8. A future managed test worker may resolve only the test usable range after consuming this reference. It must reconstruct the M13 input from the verified persisted identity and execute through the shared M13 pipeline.
9. Verify that the persisted test result and execution input match the frozen artifact and exact test range.

Any failure before step 4 must leave test data untouched. If no candidate is selected, the workflow terminates without test execution.

## Acceptance evidence

PostgreSQL-backed acceptance must prove all of the following:

- A selection artifact is persisted and successfully retrieved before any test-range data access.
- The test execution request cannot be constructed from a missing, tampered, foreign-experiment, or no-selection artifact.
- The selected trial and normalized parameter fingerprint match the artifact exactly.
- The M13 input range equals the leakage-safe test usable range, with unchanged dataset and execution assumptions.
- Instrumented dataset resolution records the requested ranges and proves no test-range request occurs during train/validation execution or selection; the test-range request occurs only after the verified artifact read.
- No train/validation rows are included in the final-test M13 input, and no raw test range outside its usable interval is loaded.
- The final test result binds the exact selection artifact fingerprint and test execution identity; retries are idempotent and cannot substitute another artifact.
- A second selection artifact, changed policy, or changed selected candidate cannot reuse the prior test result.

Tests must use synthetic deterministic market data and must not claim profitability, live-market validity, or production-scale performance.

## Delivery boundaries

- This contract does not authorize live order execution.
- It does not implement rolling walk-forward windows.
- It does not permit repeated tuning against the same test window.
- It does not treat test results as additional validation evidence.
- The current domain builder does not prove durable artifact retrieval ordering; PostgreSQL-backed application acceptance must instrument the repository and dataset resolver before worker/API exposure.
