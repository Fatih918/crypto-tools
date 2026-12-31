# M15.5.2 — Verified final-test uncertainty evidence

## Implemented

- Deterministic moving-block bootstrap over net realized R (net PnL / initial risk), with explicit confidence level, block length, resample count, seed, and bounded sample size.
- Uncertainty persistence is derived only from the protocol-declared `final_test` evaluation manifest, an accepted submission attempt, its immutable M13 run binding, a succeeded run manifest, and the integrity-verifying M13 result repository.
- PostgreSQL artifact rows are append-only and bind the protocol, final-test evaluation, run, result fingerprint, dataset fingerprint, artifact fingerprint, canonical JSONB payload, and SHA-256 digest.
- Reads re-resolve the authoritative final-test sources and deterministically rebuild the artifact. Caller-provided trades and fingerprints are not accepted.
- Validation report assembly can expose uncertainty as available only after the persisted artifact is created and verified. Validation report persistence and reads independently re-resolve that artifact.
- Missing final-test execution or fewer than 30 trades remains unavailable and cannot satisfy the promotion gate.

## Explicit remaining limitation

M15.4 robustness is still unavailable for promotion. The current domain accepts universe snapshot and adverse stress scenario evidence, but the repository does not yet provide authoritative point-in-time universe snapshots or independently persisted stress-run evidence with verified M13 result bindings. This PR does not manufacture those records from client-supplied JSON. The promotion gate therefore remains closed until those source lifecycles exist and can be resolved.

## Statistical interpretation

The interval estimates the mean trade-level realized R for one immutable final-test run. Moving blocks preserve local order dependence in the ordered trade series under the declared fixed block length. It does not model cross-instrument dependence explicitly, infer causality, or guarantee future profitability. The policy and deterministic seed are persisted in the artifact fingerprint.
