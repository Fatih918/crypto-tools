# M10.7.1 — Risk assessment snapshot persistence

The first persistence increment adds `cip.risk_assessments`, an append-only, asset-scoped record for a completed domain evaluation.

Each row stores:
- canonical asset reference and generation timestamp;
- policy version and snapshot schema version;
- assessment status, overall coverage, and nullable aggregate score;
- one JSONB snapshot containing the complete versioned policy, evidence, normalized metric assessments, evaluation result, and audit trace;
- a SHA-256 digest of the exact serialized snapshot bytes supplied by the application.

The snapshot is intentionally self-contained so historical results do not depend on mutable current policy or source tables. The application layer must serialize deterministically, calculate the digest over those exact bytes, and verify it after reads. This migration does not define serialization or hashing code.

Rows reject ordinary UPDATE and DELETE operations and retain their canonical asset through an `ON DELETE RESTRICT` foreign key. This is an application/database guardrail, not cryptographic tamper-proof storage: a database owner or administrator can alter schema, disable triggers, or replace data. The digest detects accidental or unauthorized content changes only when the application verifies it against the retrieved snapshot; it does not authenticate the writer.

This increment adds schema and PostgreSQL integration coverage only. Repository methods, deterministic serialization, API endpoints, and local end-to-end acceptance remain subsequent M10.7 work.
