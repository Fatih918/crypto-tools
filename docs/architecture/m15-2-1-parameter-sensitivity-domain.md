# M15.2.1 — Numeric one-factor parameter sensitivity domain

## Purpose

Build a deterministic, bounded neighborhood around the single candidate selected by the immutable M14.5 train/validation selection artifact. This increment defines the exact candidate inputs only. It does not execute M13, persist records, dispatch jobs, calculate performance deltas, or make a robustness claim.

## Source-of-truth boundary

The builder requires:
- the immutable M14.4 experiment plan;
- the integrity-verifiable M14.5 selection artifact built from that exact plan;
- the exact registered strategy definition matching the plan's strategy and implementation identities;
- an explicit list of parameter names and positive numeric steps.

The selected candidate must be successful and eligible, and must have a persisted validation evidence reference. Its validation run ID, result fingerprint, input fingerprint, parameter fingerprint, and trial identity are retained as the baseline reference.

The baseline M13 input is reconstructed from the immutable plan, narrowed to the leakage-safe validation partition's usable range, and fingerprint-checked against the selected candidate's persisted validation evidence. The final-test partition is neither read nor included in the sensitivity plan.

## Candidate construction

- Use one-factor-at-a-time perturbations. Each generated candidate changes exactly one selected numeric parameter; every other strategy parameter remains identical to the baseline.
- Support strategy parameter types integer and number only. Boolean, string, and enum parameters do not have a numeric neighborhood in this version and are rejected if requested.
- Each dimension declares one explicit positive canonical decimal step. Integer parameters require an integral step.
- Generate lower and upper neighbors around the selected baseline value. A neighbor outside the strategy definition's inclusive minimum/maximum is omitted; values are never clamped to a boundary.
- Reject a dimension if neither neighbor is in bounds. Normalize every complete parameter object through the registered strategy definition before fingerprinting.
- Reject duplicate normalized parameter configurations. Sort dimensions by parameter name and always emit lower before upper for deterministic identity.
- The baseline is referenced, not rerun. Every generated neighbor gets a stable ordinal, ID, normalized parameter JSON, parameter fingerprint, and complete M13 input fingerprint.
- Every candidate uses the same immutable dataset, validation usable range, strategy/implementation, engine, portfolio, execution, fee, slippage, carry, and performance assumptions as the selected baseline.

## Resource bounds

- At most 8 parameter dimensions.
- At most 16 generated candidates (two per dimension).
- Candidate count must also fit the parent experiment's MaxTrials and aggregate candle budget.
- Decimal output is bounded to 18 fractional places and 64 bytes.
- No candles, M13 results, or unbounded trial collections are copied into the sensitivity artifact.

These are deterministic work bounds, not a measured RAM guarantee; M19 remains responsible for hardware benchmarking.

## Integrity and reconstruction

The sensitivity plan fingerprint covers source plan identity, selection artifact identity, dataset/strategy identity, exact validation range, baseline evidence references, declared dimensions, and every candidate. Candidate IDs are deterministic from source plan, selection artifact, ordinal, and input fingerprint.

ValidateParameterSensitivityPlan rebuilds the domain object from its immutable source artifacts and declared steps. InputForCandidate verifies the sensitivity envelope, baseline trial binding, baseline validation input fingerprint, candidate ID, canonical parameters, parameter fingerprint, and reconstructed M13 input fingerprint before returning an input.

## Explicit non-goals

- No pairwise or higher-order parameter interaction candidates.
- No adaptive, random, Bayesian, or AI-generated search.
- No candidate execution, queue, worker, database migration, or HTTP endpoint.
- No plateau/cliff classification or performance delta calculation.
- No use of final-test data for candidate generation or parameter choice.
- No profitability or robustness claim.

## Next increments

- M15.2.2: immutable PostgreSQL sensitivity plan and candidate persistence.
- M15.2.3: reference-only dispatch and lease-bound execution of sensitivity candidates through the existing M13 pipeline, using validation data only.
- M15.2.4: bounded pairwise interaction design and candidate identity.
- M15.2.5: evidence-derived sensitivity metrics, plateau/cliff and instability classification.
