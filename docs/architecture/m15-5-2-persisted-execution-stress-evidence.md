# M15.5.2 — Persisted execution-stress evidence

## Objective

Turn the M15.5.2 M13 execution-stress resolver into a durable source artifact. A list of run IDs supplied at request time is a selection declaration, not evidence by itself. The declaration must be canonical, immutable, and linked to the independently verified M13 runs/results.

## Selection contract

`ExecutionStressPlan` stores one baseline run ID and 2–16 distinct stress run IDs. The domain builder sorts stress IDs, rejects whitespace/noncanonical IDs, duplicate IDs, baseline reuse, and out-of-bound selections, then fingerprints the canonical plan. Validation reconstructs the plan and verifies its fingerprint.

## Trust boundary and next persistence step

The application resolver remains responsible for loading succeeded M13 manifests and integrity-verifying result records. It derives PnL and fingerprints; callers cannot submit these values. The next increment persists the plan and derived evidence in PostgreSQL with append-only semantics, JSONB digest verification, idempotent replay, and read-time source re-resolution.

A persisted plan must never upgrade universe or multiple-testing evidence. The current instrument registry has no effective-dated point-in-time membership history, and the trial-ledger source still requires an authoritative resolver. Those diagnostics remain incomplete and promotion remains fail-closed until those sources exist.

## Non-goals

- No M13 rerun or execution dispatch.
- No client-supplied PnL, result fingerprint, universe snapshot, or trial counts.
- No claim of complete M15.5.2 or M15.5 promotion eligibility from plan persistence alone.
