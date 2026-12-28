# M15.2.2 — Immutable PostgreSQL sensitivity plan persistence

## Purpose

Persist the deterministic M15.2.1 sensitivity envelope and its bounded candidate set as immutable, auditable records. Persistence does not dispatch work or execute M13.

## Source-of-truth boundary

The repository accepts an experiment ID, a domain sensitivity plan, and the registered strategy definition. It does not accept a caller-supplied parent plan or selection artifact as authoritative data. It loads the immutable experiment plan and retrieves the exact selection artifact through the existing integrity-verifying selection repository.

Before insertion, `ValidateParameterSensitivityPlan` rebuilds the expected sensitivity plan from the persisted parent plan, persisted selection artifact, strategy definition, and declared dimensions. A mismatch is rejected.

## Storage contract

Migration `000030_create_experiment_parameter_sensitivity_plans` adds:

- One immutable parent row per experiment and sensitivity fingerprint.
- One immutable candidate row per candidate, with stable ID, ordinal, parameter name, direction, parameter fingerprint, input fingerprint, and normalized parameters.
- Foreign keys to the immutable experiment, selected trial, and exact selection artifact.
- Database constraints for digest shape, candidate bounds, direction, and unique candidate ordinal/ID.
- Mutation-rejection triggers on both parent and candidate tables.

The parent payload is stored as JSONB with a SHA-256 digest over PostgreSQL's canonical JSONB text. Candidate rows duplicate only bounded identity fields needed for indexed access and consistency checks; their complete candidate payload remains JSONB.

## Atomicity and idempotency

The parent row and every candidate row are inserted in one transaction. A failed candidate insert rolls back the parent and all earlier candidate rows. Repeating the same fingerprint and canonical payload is idempotent. Reusing the fingerprint with a different payload is rejected.

## Read integrity

Reads verify the parent JSONB digest, normalized parent columns, candidate row count/order, every candidate's normalized columns and payload, and the parent experiment fingerprint. The repository then loads the exact persisted selection artifact and rebuilds the full sensitivity domain object. A payload that is internally self-consistent but differs from its immutable sources is rejected.

JSONB may reformat nested JSON values. Candidate parameter JSON is therefore canonicalized after decoding before comparison and domain validation; the semantic parameter bytes and fingerprints remain deterministic.

## Explicit non-goals

- No queue admission, worker, M13 execution, retries, or lease lifecycle.
- No HTTP API.
- No candidate metrics, baseline delta, plateau/cliff classification, or robustness claim.
- No pairwise interaction candidates.
- No final-test data access.

## Acceptance requirements

The persistence increment must cover create, exact replay, conflicting replay, missing parent/selection, source fingerprint mismatch, candidate row tampering/omission, digest mismatch, and append-only mutation rejection with PostgreSQL-backed tests. CI must run Go formatting, all Go tests, race detector, vet, frontend checks/build, and Python contract tests.
