# M10.7 — Risk assessment snapshot persistence

## M10.7.1 — Append-only schema

The first persistence increment adds `cip.risk_assessments`, an append-only, asset-scoped record for a completed domain evaluation.

Each row stores:
- canonical asset reference and generation timestamp;
- policy version and snapshot schema version;
- assessment status, overall coverage, and nullable aggregate score;
- one JSONB snapshot containing the complete versioned policy, evidence, normalized metric assessments, evaluation result, and audit trace;
- a 32-byte SHA-256 digest of the deterministic snapshot serialization.

Rows reject ordinary UPDATE and DELETE operations and retain their canonical asset through an `ON DELETE RESTRICT` foreign key. This is an application/database guardrail, not cryptographic tamper-proof storage: a database owner or administrator can alter schema, disable triggers, or replace data.

## M10.7.2 — Repository, deterministic serialization, and integrity verification

`RiskAssessmentSnapshotRepository` accepts a versioned assessment input, evaluates it through the domain evaluator, and persists the resulting self-contained snapshot. The repository exposes insert and identifier-based read operations; it can participate in a caller-owned PostgreSQL transaction.

Before serialization, semantically unordered collections are normalized:
- policy dimensions and each dimension's required metric names are sorted;
- evidence is sorted by evidence ID;
- metric assessments are sorted by dimension and metric, and their evidence references are sorted.

Generation timestamps are normalized to UTC and PostgreSQL microsecond precision. The snapshot is serialized from typed Go structs using `encoding/json`; the SHA-256 digest is calculated over those deterministic bytes.

PostgreSQL JSONB normalizes object key order and whitespace, so the read path does not hash the raw `jsonb::text` bytes. It decodes the stored document into the versioned typed snapshot with unknown-field rejection, re-serializes that struct, and compares the resulting SHA-256 digest in constant time. It also checks that indexed columns (asset, policy version, schema version, status, generation time, coverage, and nullable score) agree with the snapshot body. A new incompatible payload shape requires a new snapshot schema version and an explicit decoder/migration strategy.

The digest detects payload changes when the application verifies it, and metadata cross-checks detect divergence between indexed columns and the body. A digest stored beside the payload is not an authenticity mechanism: an actor able to rewrite both can replace both. Database-owner/admin tampering remains outside this protection model.

The repository does not yet expose HTTP endpoints, list pagination, or a frontend workflow. Those remain later M10.7 increments.
