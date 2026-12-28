# M15.2.5.1 — Evidence-derived parameter stability domain

## Scope

This increment defines a deterministic, pure-domain classifier for the one-factor sensitivity candidates created by M15.2.1 and executed by M15.2.3. It compares each candidate's validation result with the immutable validation-selected baseline.

It does not execute M13, query repositories, persist a report, expose HTTP endpoints, or read final-test evidence. The caller must resolve the exact M13 result and sample-validation artifacts before constructing the evidence values.

Pairwise interaction candidates from M15.2.4 are not classified here: that increment only defines their bounded design and does not yet provide an execution lifecycle or result evidence.

## Evidence identity

The baseline evidence must exactly match the selected candidate's immutable validation reference in the M14.5 selection artifact: M13 run ID, result fingerprint, validation-input fingerprint, sample-validation fingerprint, and accepted/rejected sample counts.

Every successful sensitivity candidate outcome must identify the exact candidate ID and its frozen validation-input fingerprint. It also carries the resolved M13 run/result and sample-validation fingerprints, sample counts, and PerformanceMetrics.

The domain validates SHA-256 shape, exact input binding, non-empty run identity, non-negative sample counts, and metric policy compatibility. Repository-level verification of result payloads and sample-window provenance remains the responsibility of the application/repository layer.

Failed and cancelled outcomes must carry a reason and no successful evidence. Every planned candidate must have exactly one terminal outcome. Missing, duplicate, non-terminal, or extra outcomes are rejected; failed/cancelled candidates remain explicit report rows.

## Versioned policy

SensitivityStabilityPolicy makes the classification thresholds explicit and fingerprints them into the report: minimum accepted sample count; minimum accepted-sample coverage percentage; plateau tolerances for total-return and maximum-drawdown deltas; cliff thresholds for return deterioration and drawdown deterioration; and material return improvement threshold for selection instability.

Thresholds use canonical decimal strings and exact rational comparisons. Coverage is calculated as accepted / (accepted + rejected) * 100. Policy validation rejects ambiguous thresholds: cliff and instability thresholds must exceed their corresponding plateau tolerances.

## Candidate classification

For each candidate with sufficient evidence, deltas are calculated against the selected baseline:

- return_delta = candidate.total_return_percent - baseline.total_return_percent
- drawdown_delta = candidate.max_drawdown_percent - baseline.max_drawdown_percent

Classification order:

1. cliff — return deterioration reaches the configured cliff threshold, or drawdown deterioration reaches its configured threshold;
2. selection_instability — return materially exceeds the selected baseline while drawdown deterioration remains within plateau tolerance;
3. stable_plateau — absolute return and drawdown deltas both remain within their plateau tolerances;
4. sensitive — evidence is sufficient but the candidate falls outside the plateau without meeting a cliff or instability threshold;
5. insufficient_evidence — baseline or candidate sample count/coverage is below policy, or the candidate failed/cancelled.

The aggregate report is insufficient_evidence if any candidate is insufficient or the baseline fails policy. Otherwise, any cliff takes precedence, then selection instability, then an all-candidate stable plateau; remaining neighborhoods are sensitive. Per-candidate classifications and counts remain visible even when the aggregate is inconclusive.

This is a descriptive robustness diagnostic, not a probability, confidence interval, statistical significance test, or guarantee of future performance.

## Acceptance

Unit tests cover deterministic fingerprints, plateau/cliff/selection-instability classification, drawdown cliffs, insufficient sample count and coverage, visible failed outcomes, complete candidate coverage, duplicate/missing outcomes, immutable baseline binding, candidate input binding, comparable performance policies, invalid policy thresholds, and rehashed classification tampering.

## Explicit non-goals

- No use of final-test results for parameter selection or stability classification.
- No M13 reruns or adaptive search.
- No pairwise-interaction execution/classification.
- No persistence, queue, worker, API, or frontend in this domain-only increment.
- No claim that a stable historical neighborhood predicts live performance.
