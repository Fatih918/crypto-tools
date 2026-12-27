# M15.1.1 — Validation protocol domain contract

## Purpose

This increment defines the immutable, versioned evaluation protocol and deterministic identity for one evaluation manifest. It is a domain-only contract: it does not submit M13 jobs, persist records, or expose an HTTP endpoint. PostgreSQL persistence and attempt lifecycle are the next M15.1 increment.

The protocol is declared before evaluation results are inspected. It binds the exact M13 reproducibility input, including strategy and implementation, normalized parameters, dataset snapshot, scopes/timeframes, UTC source range, universe policy, execution assumptions, portfolio configuration, fees/slippage/carry costs, engine version, and performance policy.

## Temporal layout

A protocol contains these disjoint chronological regions inside the immutable base input range:

1. `development`: the period available for iterative research and tuning.
2. `validation`: a reserved period used only according to the predeclared validation policy.
3. `walk_forward`: one or more ordered train/validation/test cycles. Each cycle has non-overlapping chronological ranges. Test windows cannot overlap each other. A later cycle may use an earlier walk-forward test period as historical training data, but cannot use future data.
4. `final_test`: an untouched period after all walk-forward test windows. It is not an input to parameter selection, protocol revision, or validation policy changes.

Development ends no later than validation begins. The walk-forward schedule starts no earlier than the end of the reserved validation period and ends no later than the final-test start. All intervals are half-open UTC ranges and must be contained by the immutable M13 source range.

The final-test window is represented in the protocol so the full evaluation plan is frozen, but building an evaluation manifest for it does not authorize repeated inspection or parameter changes. One-time execution/promotion rules remain enforced by the later application and persistence lifecycle.

## Immutable identity

`BuildValidationProtocol` computes the base M13 input fingerprint and a protocol fingerprint over protocol schema/version, base input fingerprint, named development/validation/final-test windows, and canonical chronological walk-forward schedule. Walk-forward windows are sorted by test-range start before fingerprinting. Duplicate IDs, invalid UTC ranges, out-of-source ranges, overlapping main regions, overlapping walk-forward test windows, and non-chronological train/validation/test cycles fail closed.

`BuildValidationEvaluationManifest` accepts only a protocol, a declared role, and a declared window ID. It derives the M13 input by cloning the protocol base input and replacing only the range with the declared window range. The caller cannot supply its own range, costs, parameters, dataset, or engine assumptions.

The evaluation identity includes protocol fingerprint, role, window ID, exact M13 input fingerprint, and normalized parameter fingerprint. Identical immutable inputs produce the same evaluation ID; changed costs, parameters, dataset, engine, role, or range produce a different identity.

`ValidationEvaluationManifest.Validate` reconstructs the expected manifest from the protocol and rejects caller-tampered input or identity fields.

## Explicit boundaries

- No M13 backtest is executed by this domain contract.
- No metrics, result values, or evaluation outcomes are accepted into protocol construction.
- This increment does not claim persistence, retry tracking, attempt lifecycle, or final-test one-time enforcement.
- It does not infer missing market data, profitability, or statistical significance.
- A protocol version change is required when temporal or identity semantics change.

## Acceptance covered

Unit tests verify deterministic protocol fingerprints, walk-forward input-order normalization, chronological and non-overlap constraints, final-test isolation, range derivation, stable evaluation IDs, changed-cost identity, JSON key-order stability, unknown-role rejection, and tamper detection.

## Next increment

M15.1.2 will persist protocols and evaluation manifests immutably in PostgreSQL, record every submission attempt separately, and verify reads against the persisted parent protocol. It must add database acceptance for idempotency, conflicting identities, tampering, and attempt history before M15.1 can be considered complete.
