# ADR-0002: Hashing and data integrity

- **Status:** Accepted
- **Date:** 2026-12-01

## Decision

Use SHA-256 for non-secret content fingerprints and integrity checks. Do not use SHA-1 for new security-sensitive or integrity-sensitive features.

## Intended uses

- Canonicalized dataset fingerprints.
- Export artifact checksums.
- Content-addressed immutable research artifacts where useful.
- Integrity verification for downloaded files and stored snapshots.

## Canonicalization requirements

A hash is only reproducible when the input representation is deterministic. Before hashing structured data:
- Define a schema/version.
- Normalize timestamps to UTC and a documented precision.
- Define numeric serialization and null handling.
- Sort records by stable keys.
- Define field ordering or use a canonical serialization format.
- Include relevant metadata such as provider, instrument identity, timeframe, and covered range.

Do not hash arbitrary JSON whose key ordering or numeric formatting can vary.

## Security boundaries

- SHA-256 is not password hashing. Use Argon2id for user passwords.
- Use HMAC-SHA-256 when message authentication with a shared secret is required.
- Use authenticated signatures for authenticity and provenance claims; a plain checksum only detects changes relative to a trusted expected digest.
- Never store secrets in hashes as a substitute for secret management.

## Dataset fingerprint envelope

A dataset fingerprint should include the fingerprint schema version and canonical dataset identity. Store the algorithm name (e.g. `sha256`), canonicalization version, digest, and creation metadata alongside the artifact.
