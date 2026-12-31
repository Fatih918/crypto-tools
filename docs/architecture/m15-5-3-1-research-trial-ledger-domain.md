# M15.5.3.1 — Canonical research trial ledger domain

## Purpose

Define one deterministic contract for the research candidate inventory that must be accounted for by M15.4 multiple-testing diagnostics. This domain is deliberately independent from PostgreSQL and does not claim source provenance.

## Candidate families

The ledger requires explicit coverage declarations for:
- immutable base experiment trials;
- numeric parameter-sensitivity candidates;
- parameter-interaction candidates;
- walk-forward test windows.

A source family with zero candidates must still be explicitly verified as empty. Missing source coverage is an error; unverified coverage makes the ledger incomplete.

## Attempt history

Each candidate retains its ordered lifecycle-event history, including accepted, started, retry-scheduled, succeeded, failed, rejected, and cancelled events. Event sequence numbers must be contiguous; the underlying attempt number may repeat across multiple lifecycle events and may advance only after a failed, rejected, or retry-scheduled outcome. Timestamps must be monotonic. A successful attempt must bind a run ID, input fingerprint, and result fingerprint.

A candidate contributes to successful/failed totals only when its latest attempt is terminal success/failure/rejection. Never-started, queued, running, retry-scheduled, and cancelled candidates remain unresolved. Excluded candidates require an exclusion-evidence fingerprint and keep the ledger incomplete until a future policy explicitly defines how exclusions are treated.

## Determinism and trust boundary

Candidates and source coverage are canonicalized before SHA-256 fingerprinting. Validation rebuilds the ledger and compares its fingerprint and aggregate counts.

The caller must supply data already read and verified by family-specific immutable repositories. This increment adds only the domain contract. It does not yet:
- query or verify PostgreSQL source families;
- persist a ledger artifact;
- prove the inventory is complete;
- connect the ledger to M15.4 or the promotion report;
- provide persistence/execution for parameter-interaction candidates;
- provide benchmark provenance or point-in-time universe history.

Promotion therefore remains fail-closed until those source-resolution increments are complete.

## Verification

Unit tests cover deterministic ordering, explicit zero-count source coverage, unresolved candidates, attempt sequencing, required success identities, and tamper detection.
