# M15.5.1 — Evidence-linked validation report assembly

## Scope

This increment assembles one deterministic report from an immutable M15.1 validation protocol, its complete declared evaluation manifest set, append-only submission attempts, immutable evaluation-to-M13-run bindings, and integrity-verified M13 run/result repositories.

The report retains the complete protocol and temporal windows; every protocol-declared evaluation including not-started/queued/running/failed/cancelled; all submission attempts and fingerprints; each bound M13 run and verified result fingerprint/metrics for succeeded runs; benchmark availability from verified M13 metrics; and explicit promotion checks and limitations.

The report is persisted as an append-only JSONB artifact with SHA-256 digest. The repository verifies digest, normalized columns, embedded protocol against the immutable protocol record, derived promotion checks, and report fingerprint on read. Identical writes are idempotent; conflicting writes are rejected.

## Promotion policy

The versioned default policy requires all protocol-declared evaluations to succeed; at least 30 final-test trades; final-test maximum drawdown no greater than 20%; final-test excess return no lower than 0%; a benchmark result; a persisted M15.4 bias/robustness report with all checks passing; and a persisted uncertainty assessment linked to source evidence.

These numeric thresholds are explicit defaults, not universal recommendations. They require review before real strategy promotion.

## Current fail-closed limitations

M15.4 currently supplies a pure-domain diagnostic report but does not persist its source-resolved report artifact. No uncertainty interval artifact is persisted either. Therefore the assembler marks these evidence categories unavailable and the promotion gate remains incomplete. It does not infer robustness from historical return, fabricate confidence intervals, or mark a strategy eligible without those sources.

Benchmark availability is taken from the verified M13 result; unavailable benchmark metrics remain unavailable.

## API

- POST /api/v1/experiments/{experiment_id}/validation-protocols/{protocol_fingerprint}/report/assemble — empty request body only; assembles and persists the report; returns 201 for a new artifact and 200 for an identical replay.
- GET /api/v1/experiments/{experiment_id}/validation-protocols/{protocol_fingerprint}/report — returns only the integrity-verified persisted artifact with Cache-Control: private, no-store.

No client-supplied metrics, run IDs, evaluation manifests, evidence fingerprints, thresholds, or promotion decisions are accepted.

## Remaining M15.5 work

- Persist and resolve M15.4 robustness evidence from authoritative source repositories.
- Add a statistically defensible uncertainty assessment with explicit method, assumptions, sample limits, and source references.
- Expand report evidence to include sensitivity/interaction and walk-forward trial attempts, benchmark provenance, and cost/parameter lineage where not already represented.
- Add PostgreSQL acceptance for source corruption, failed/retried evaluation history, run/result mismatch, and immutable report tampering.
- Revisit objective promotion thresholds with strategy/domain-specific policy rather than treating defaults as universally suitable.