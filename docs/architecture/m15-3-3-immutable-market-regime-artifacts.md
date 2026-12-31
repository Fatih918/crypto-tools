# M15.3.3 — Immutable market-regime artifacts

## Purpose

Persist each provider-scoped market-regime classification as a versioned immutable artifact so later segmentation and reports can refer to an exact evaluation rather than recomputing a potentially changed classification.

## Artifact identity

The domain artifact binds provider ID, instrument ID, timeframe, evaluation timestamp, policy fingerprint, dataset fingerprint, the complete classification, and its own SHA-256 fingerprint. The classification fingerprint is independently verified before the enclosing artifact is accepted. Derived percentage and average-volume metrics use deterministic 18-place decimal rounding for serialization; regime thresholds are still evaluated with exact rational arithmetic.

The logical uniqueness key is provider + instrument + timeframe + evaluation timestamp + policy fingerprint. A second dataset or different classification for that identity is a conflict; it cannot silently replace the first artifact. Exact replay is idempotent.

## Persistence and integrity

Migration 000033 adds normalized identity columns, JSONB payload, SHA-256 digest over PostgreSQL's canonical JSONB representation, unique artifact fingerprint, logical identity uniqueness, a lookup index, and an append-only trigger. Reads verify the stored digest, strict payload decoding, domain fingerprints, and normalized columns before returning an artifact.

## Trust boundary and limitations

This persistence layer verifies internal consistency and immutable storage identity. It does not independently prove upstream provider truth; that remains bounded by M15.3.2's persisted market-data resolution and ingestion provenance contract. It does not yet aggregate strategy performance by regime, publish report APIs, or access final-test data.

## Acceptance

Unit tests cover deterministic artifact construction and tampering. PostgreSQL integration tests cover first write, exact replay, conflicting logical identity, missing reads, integrity-verified retrieval, and append-only enforcement. Full GitHub Actions CI remains the acceptance gate.
