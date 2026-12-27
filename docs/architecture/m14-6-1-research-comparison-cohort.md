# M14.6.1 — Evidence-backed research comparison cohort

## Purpose

Define the compatibility boundary for comparing immutable M13 runs and M14 trial/window evidence. A comparison cohort is a set of at least two sources whose execution semantics are compatible. This contract is a prerequisite for metric aggregation and ranking; it does not calculate performance or imply profitability.

## Compatibility identity

Every source in one cohort must share these exact dimensions:

- strategy ID and version;
- strategy implementation ID;
- immutable dataset fingerprint;
- instrument/scope fingerprint;
- universe-policy fingerprint;
- execution-policy fingerprint;
- trading/carry cost fingerprint;
- portfolio-policy fingerprint;
- backtest engine version;
- performance metric policy ID/version.

The source evaluation range and strategy parameter values are intentionally not part of the shared identity. A cohort may compare different parameter trials and different walk-forward windows. It may not silently compare different dataset snapshots, scopes, execution assumptions, cost models, portfolio rules, engine versions, or metric policies.

Component fingerprints must be derived from integrity-verified immutable run manifests. They are not trusted if supplied only by a UI/client.

## Source evidence envelope

Each source reference contains:

- stable source ID;
- fingerprint of the source's own compatibility identity, which must equal the cohort identity fingerprint;
- immutable M13 input fingerprint;
- persisted result fingerprint;
- immutable evidence-manifest fingerprint.

All fingerprints must be lowercase SHA-256 digests. Source IDs must be unique. At least two sources are required. A source without result or immutable evidence identity is not eligible for a comparison cohort.

## Determinism

- Sources are sorted by stable source ID before fingerprinting.
- The cohort fingerprint binds schema version, shared compatibility identity fingerprint, and every ordered source reference.
- Reordering the same source set must not change the cohort fingerprint.
- Duplicate IDs, malformed/missing fingerprints, and invalid compatibility identities are rejected.

## Scope boundaries

This milestone implements only the pure domain contract. It does not:
- load database records or verify evidence digests itself;
- calculate or aggregate performance metrics;
- rank trials or windows;
- select parameters;
- persist comparison reports;
- produce API responses or XLSX files.

The application/database boundary in later milestones must integrity-read source manifests, results, and evidence before constructing this contract. It must never accept client-provided metric values as source truth.

## Validation

Unit tests cover deterministic ordering/fingerprinting, minimum source count, duplicate source IDs, missing evidence fingerprints, and invalid compatibility identity fingerprints. Full repository CI remains the acceptance gate.
