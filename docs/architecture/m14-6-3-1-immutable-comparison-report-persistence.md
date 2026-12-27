# M14.6.3.1 — Immutable comparison report persistence

## Purpose

Persist the complete M14.6.2 comparison artifact so later read APIs and exports can retrieve a stable report without rerunning M13 or recomputing source simulations.

## Stored artifact

The immutable artifact contains:
- the shared comparison identity;
- the canonical, fingerprinted comparison cohort;
- per-source metric observations bound to the cohort's source references;
- the versioned descriptive metrics report;
- a SHA-256 artifact fingerprint.

The database row additionally stores normalized identity/cohort fingerprints, schema and metric-policy versions, source count, a SHA-256 digest of PostgreSQL's canonical JSONB text, and a UTC creation timestamp.

## Integrity and idempotency

- The domain artifact validator rebuilds the cohort-bound metrics report and recomputes the artifact fingerprint before persistence.
- The repository checks that the parent experiment exists and that its immutable dataset fingerprint matches the comparison identity.
- JSONB is canonicalized by PostgreSQL before persistence; the stored digest is calculated over that canonical representation.
- The primary key is the experiment ID plus cohort fingerprint. Repeating the exact same artifact is idempotent; a different artifact for the same cohort is a conflict.
- Reads verify the JSONB digest, decode and validate the complete artifact, and compare normalized database columns against the payload.
- Database triggers reject UPDATE and DELETE. There is no mutable report lifecycle in this increment.

## Trust boundary

The repository verifies artifact structure, derived metric consistency, artifact fingerprint, parent experiment dataset identity, and persisted payload integrity. It does **not** discover or independently load every source run. Its caller must first load each immutable source manifest, M13 result, and evidence artifact through the existing integrity-verifying repositories, then build the artifact. HTTP clients must never submit authoritative metric values.

The later report API must expose only artifacts retrieved through this verified read path and must not rerun backtests. XLSX generation must consume the persisted artifact, not client-provided metrics.

## Scope and non-goals

This increment adds the immutable domain artifact, PostgreSQL migration/repository, idempotent persistence, integrity-verified retrieval, and PostgreSQL integration coverage. It does not yet register a report HTTP endpoint or XLSX export job. Those remain separate M14.6.3 increments. It does not add ranking, optimizer behavior, pooled equity/trade recomputation, or profitability claims.

## Acceptance

- Domain tests prove deterministic artifact fingerprints and reject tampered derived metrics or source evidence references.
- PostgreSQL integration tests cover first write, idempotent replay, conflicting report rejection, missing report behavior, integrity-verified read, and append-only enforcement.
- Full GitHub Actions CI is the acceptance gate.
