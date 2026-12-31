# M15.4 — Bias and robustness diagnostics

## Purpose and boundary

This increment adds a deterministic domain gate over a succeeded M13 run and its integrity-resolved evidence. The application layer is responsible for loading the run, result, universe snapshot, trial ledger, and stress-run results through their authoritative integrity-verifying repositories before calling the domain builder. The domain never trusts client-submitted metrics as repository evidence and never executes M13.

The output is a diagnostic report, not a statistical proof of future performance. A report is promotion-eligible only when every required diagnostic passes. Missing evidence is classified as incomplete and blocks promotion; contradictory evidence is classified as fail and blocks promotion.

## Diagnostics

- **Look-ahead:** every realized trade must carry feature-range start/end and availability timestamps. Availability must equal the feature-range end and precede entry. Missing provenance is incomplete; future or inconsistent provenance fails.
- **Survivorship / universe selection:** the evidence must match the run's immutable universe policy, bind the universe snapshot to the exact run dataset and identify a fingerprinted point-in-time snapshot no later than the evaluation start, and declare precommitted exclusion rules. Delisted-history coverage must be explicitly verified; known delisted instruments cannot be silently excluded.
- **Data snooping / multiple testing:** all successful and failed trials must be accounted for. The selection metric and selection/evaluation/final-test windows are explicit, chronological, contained in the source range, and non-overlapping. Final-test untouched status is mandatory.
- **Overlapping samples:** trade holding intervals are compared within each instrument/timeframe series. Pair count and maximum concurrency are reported. The explicit policy limit defaults to zero; exceeding it blocks promotion rather than treating dependent samples as independent.
- **Execution and costs:** at least two distinct adverse scenarios are required by default. Each scenario has run/input/result identities, a distinct cost-policy fingerprint, the same non-cost assumptions as the baseline, and a conservative ambiguous-OHLC rule. Adverse net PnL cannot exceed baseline net PnL.
- **Ambiguous OHLC:** only the existing conservative `stop_first` collision rule passes this gate.

## Determinism and trust

The policy is versioned. The report requires the integrity-verified M13 result fingerprint and trial-ledger fingerprint, and retains the complete universe, multiple-testing, and stress-scenario evidence in canonical order. Its fingerprint therefore covers source evidence values as well as policy, immutable run/dataset identity, diagnostic outcomes, counts, and baseline net PnL. Monetary aggregation uses exact rational arithmetic. Stress-run result fingerprints and universe/trial evidence must be verified by the application layer against persisted records before this domain API is called; the pure domain cannot independently prove a fingerprint's repository provenance.

The M15.5.2 application resolver now derives execution-stress scenarios from immutable M13 baseline/stress run manifests and integrity-verifying result reads. It requires successful runs, identical non-cost input fingerprints (strategy, dataset, scopes, range, universe policy, execution, portfolio, carry, engine, and performance), strictly non-decreasing fee/spread/slippage dimensions with at least one increase, and `stop_first` collision handling. Scenario PnL and result fingerprints are derived from the verified M13 result; callers cannot supply these values. This resolver is a source-verification primitive; a durable stress-scenario selection plan and report persistence/re-resolution are still required before it can be treated as a complete promotion artifact.

The current instrument registry stores only the latest status and has no effective-dated status history. A current `active` / `delisted` listing therefore cannot prove historical point-in-time membership. Such records must remain incomplete for historical evaluation ranges. A future universe-history ingestion contract must retain provider source identity, effective time, observation time, immutable raw-source digest, and coverage completeness before survivorship diagnostics can pass.

## Fail-closed behavior

Negative fixtures cover missing feature provenance, future feature availability, future universe snapshots, missing delisted-history verification, incomplete trial accounting, overlapping selection/evaluation windows, overlapping trades beyond policy, missing stress scenarios, optimistic stress results, and non-conservative OHLC collision policy. Any incomplete or failed check makes `promotion_eligible=false`.

## Explicit non-goals

- No M13 reruns, adaptive optimization, or final-test inspection for parameter selection.
- No persistence, queue, worker, HTTP API, or frontend in this increment.
- No probability of overfitting, confidence interval, or statistical-significance claim.
- No assertion that domain evidence fields are trustworthy without application-layer repository verification.
- The M15.5 report/promotion workflow remains responsible for assembling all trial attempts, benchmarks, uncertainty, limitations, and durable claim-to-evidence links.
