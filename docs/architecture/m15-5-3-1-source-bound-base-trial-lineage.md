# M15.5.3.1 — Source-bound base trial lineage

## Scope

This increment connects the M15.4 data-snooping diagnostic to the existing immutable M14 selection artifact. It does not claim that all research candidate families are covered.

## Authoritative base candidate source

- Resolve the immutable experiment plan and require its base M13 input fingerprint to equal the persisted validation protocol's base input fingerprint.
- Resolve exactly one M14 selection artifact by experiment ID and plan fingerprint.
- The selection repository integrity-reads the artifact and reconstructs it against the immutable parent plan and referenced M13/sample evidence.
- Candidate count, successful count, failed count, selection metric, and base-family fingerprint come from that artifact only. The experiment plan's declared candidate count is never substituted when the selection artifact is absent.
- Multiple selection artifacts for one plan are ambiguous and fail closed.

## Additional family inventory

- Inventory sensitivity plan fingerprints, candidate counts, and stored plan digests.
- Inventory walk-forward schedule fingerprints and window/skipped-window counts.
- The inventories are fingerprinted and included in the ledger so a later source addition changes the ledger identity.
- If either family has persisted rows, the family is marked missing until its candidate and attempt lifecycle is fully re-resolved.
- Parameter interactions remain explicitly missing because M15.2.4 currently defines the interaction plan domain but has no immutable persistence/execution lifecycle source.

## Promotion semantics

- Missing base selection evidence yields zero known trial counts and an explicit base_experiment_trials missing family.
- Missing families are never inferred to be empty based on absent application code.
- M15.4 data_snooping remains incomplete whenever any source family is missing. This cannot be promoted as a pass.

## Remaining work

- Integrity-verify all sensitivity candidate manifests, dispatch attempts, execution events, M13 run bindings and results; include every candidate, including unexecuted and failed candidates.
- Reconcile walk-forward schedule windows, selections, execution manifests, event attempts and results.
- Add immutable parameter-interaction plan and execution lifecycle persistence.
- Add a historical point-in-time instrument universe/delisted membership source and bind it to the exact final-test dataset.
- Bind benchmark availability to immutable benchmark data provenance.

## Verification

The PR adds deterministic domain tests and PostgreSQL acceptance for unique selection resolution, missing selection fail-closed behavior, and deterministic ledger reconstruction. CI is the acceptance gate.
