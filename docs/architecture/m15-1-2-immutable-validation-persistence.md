# M15.1.2 — Immutable validation persistence

## Persistence model

Migration `000027_create_experiment_validation_protocol_records` adds three append-only tables:

- `experiment_validation_protocols`: immutable versioned protocol JSONB, protocol fingerprint, schema version, and SHA-256 digest.
- `experiment_validation_evaluation_manifests`: immutable per-window manifest JSONB, protocol foreign key, role/window identity, manifest fingerprint, and SHA-256 digest.
- `experiment_validation_evaluation_attempts`: one immutable terminal outcome per evaluation attempt number, with outcome, optional failure code, canonical payload, and digest.

All tables reference the existing immutable experiment. A protocol is accepted only when its complete M13 base-input fingerprint matches the experiment plan. A manifest is accepted only after loading and validating its persisted parent protocol. No caller-supplied protocol can authorize a manifest.

## Integrity and idempotency

Writes validate domain objects, canonicalize JSON through PostgreSQL JSONB, calculate SHA-256 over the canonical JSONB text, and use immutable primary/unique identities. An identical replay returns `created=false`; a different payload for an existing identity returns a conflict.

Reads verify the JSONB digest, decode the payload, compare normalized columns/keys, and rerun domain validation. Manifest reads additionally load and verify the parent protocol. Protocol reads re-check binding to the immutable experiment plan.

Database triggers reject UPDATE and DELETE for protocols, manifests, and attempt rows. Foreign keys use RESTRICT so parent records cannot be removed while evidence exists.

## Attempt semantics

An attempt is an immutable terminal submission outcome: `accepted`, `failed`, or `cancelled`. Attempt numbers begin at 1 and must be contiguous. The manifest row is locked while recording an attempt to serialize concurrent retries. Identical replays are idempotent; conflicting replays and sequence gaps fail closed. The complete ordered history is integrity-read and checked for gaps.

This is an attempt ledger, not a job queue or execution lifecycle. `accepted` means the submission attempt was accepted by the future orchestration boundary; it does not claim that M13 ran or succeeded.

## Scope boundary

- No queue admission, job dispatch, retries by a worker, M13 execution, metrics, or final-test one-time execution gate is implemented here.
- The repository does not trust metrics or evaluation ranges supplied by clients.
- M15.1.3 must consume only persisted protocol/manifest references and atomically connect attempt outcomes to bounded M13 submission orchestration.
