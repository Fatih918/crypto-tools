# M15.5.2 — Persisted execution-stress evidence

## Objective

Turn the M15.5.2 M13 execution-stress resolver into a durable source artifact. A list of run IDs supplied at request time is a selection declaration, not evidence by itself. The declaration must be canonical, immutable, and linked to the independently verified M13 runs/results.

## Selection contract

`ExecutionStressPlan` stores one baseline run ID and 2–16 distinct stress run IDs. The domain builder sorts stress IDs, rejects whitespace/noncanonical IDs, duplicate IDs, baseline reuse, and out-of-bound selections, then fingerprints the canonical plan. Validation reconstructs the plan and verifies its fingerprint.

## Trust boundary and next persistence step

The application service does not accept a caller-selected baseline. It derives the baseline only from the persisted protocol-declared final-test manifest and its accepted queue attempt/run binding. The resolver then loads the succeeded M13 manifest and integrity-verifying result records. It derives PnL and fingerprints; callers cannot submit these values. This PR adds an immutable PostgreSQL artifact with a canonical JSONB digest, normalized baseline/scenario run references, append-only triggers, idempotent replay/conflict behavior, and integrity-verifying reads. The application service rebuilds the artifact from M13 manifests and integrity-verifying result reads on every verified read. The repository digest alone is not treated as proof of source provenance.

The persisted stress artifact is bound to the protocol final-test run, but is not yet assembled into the M15.4 `BiasRobustnessReport` or M15.5 validation report. The next integration increment must bind it to the baseline run and independently resolve universe and trial evidence. A persisted plan must never upgrade universe or multiple-testing evidence. The current instrument registry has no effective-dated point-in-time membership history, and the trial-ledger source still requires an authoritative resolver. Those diagnostics remain incomplete and promotion remains fail-closed until those sources exist.

## Non-goals

- No M13 rerun or execution dispatch.
- No client-supplied PnL, result fingerprint, universe snapshot, or trial counts.
- No claim of complete M15.5.2 or M15.5 promotion eligibility from plan persistence alone.
