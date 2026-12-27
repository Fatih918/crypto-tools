# M14.6.4 — Verified comparison source assembly

## Purpose

The application layer assembles a comparison artifact from immutable source identifiers. It does not accept client-provided metrics, fingerprints, or comparison identity fields.

## Input contract

The request contains:
- one canonical experiment ID;
- at least two evidence references;
- each reference identifies either a final-test execution or a walk-forward window-test execution.

The evidence identifier is resolved through the corresponding PostgreSQL evidence repository. The repository verifies its stored payload digest and normalized evidence identity before returning it.

## Verification chain

For every requested source, the assembler:

1. Resolves the evidence record and requires its experiment ID to match the request.
2. Resolves the linked M13 backtest run manifest through `BacktestRunRepository.Get`.
3. Requires the run lifecycle status to be `succeeded`.
4. Requires the evidence input fingerprint to equal the immutable manifest input fingerprint.
5. Resolves the M13 result through `BacktestResultRepository.GetWithFingerprint`. The result repository reconstructs the simulation and metrics and verifies the result digest before exposing the stored result fingerprint.
6. Requires the evidence result fingerprint to equal the verified result fingerprint.
7. Derives the compatibility identity from the manifest inputs. Scope identity is canonicalized independently of the manifest's scope ordering.
8. Builds the deterministic cohort and metrics artifact, then stores it through the immutable comparison report repository.

Duplicate M13 run IDs, missing evidence, unsupported evidence kinds, cross-experiment evidence, failed/non-succeeded runs, fingerprint mismatches, and incompatible identities fail closed.

## Integrity and consistency boundary

Each repository read verifies its own immutable record. The assembler performs independent reads; it does not claim a cross-repository PostgreSQL repeatable-read snapshot. This is acceptable for the current append-only manifest/result/evidence contracts, but must not be described as a globally atomic snapshot.

The comparison report repository remains the persistence authority. Its idempotent immutable store rejects a different artifact for the same experiment/cohort key.

## API

The API exposes `POST /api/v1/experiments/{experiment_id}/comparisons/assemble`. Its bounded JSON body accepts only a list of `{kind, id}` evidence references (`final_test` or `walk_forward_window_test`). Unknown fields, query parameters, malformed identifiers, and oversized bodies are rejected. The response returns the cohort and artifact fingerprints plus source count; it does not return client-controlled report content. Existing JSON and XLSX GET endpoints remain read-only.

## Explicit non-goals

- No M13 backtest rerun.
- No caller-supplied metrics or fingerprints.
- No pooled equity curve, synthetic portfolio, or compounding across windows.
- No automatic ranking, recommendation, or profitability claim.
- No live trading or order execution.

## Acceptance still required

Unit tests cover final-test and walk-forward evidence resolution, missing/foreign evidence, input/result fingerprint mismatch, and incompatible source identity. PostgreSQL acceptance now exercises two successful final-test sources from one experiment, integrity-verified report retrieval, idempotent replay, and a missing source. PostgreSQL-backed corruption/tampering and fingerprint/compatibility negative paths remain an exit gate; the milestone must not be marked complete until those database-level paths are covered. The POST API reuses this service and accepts only immutable source identifiers; it does not duplicate source verification logic.
