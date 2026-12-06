# Coin risk intelligence

## Purpose

M10 produces explainable, evidence-backed observations about a canonical asset. It is not a guarantee of safety, a prediction of price performance, or an instruction to buy or sell.

The initial domain package is `internal/intelligence`. It owns the assessment, evidence, finding, status, and severity contracts. Provider adapters remain responsible for source-specific acquisition and normalization. The API/application layer will orchestrate collection and persistence in later increments.

## Evidence model

Every evidence item identifies:
- a stable evidence ID within the assessment;
- a category and metric;
- an explicit status;
- a source and source reference when observed;
- the exact observation timestamp;
- a decimal-safe string value and unit where applicable;
- a reason when the observation is missing, stale, unsupported, or conflicted.

Evidence statuses:
- `observed`: a source supplied a value and observation timestamp;
- `missing`: the requested value was not supplied;
- `stale`: a value exists but is outside the policy freshness window;
- `unsupported`: no configured source supports the required capability;
- `conflicted`: available sources disagree or cannot be reconciled.

A missing value is never represented as numeric zero. Raw source values and provenance must remain traceable.

## Finding model

A finding is a human-readable, categorized statement with:
- a stable finding ID;
- status (`supported` or `insufficient_data`);
- severity;
- concise title and explanation;
- references to evidence in the same assessment.

A supported finding must reference at least one evidence item and use a known severity. An `insufficient_data` finding must use `unknown` severity. This prevents absence of evidence from being misrepresented as a low-risk result.

## Assessment model

An assessment is bound to one canonical asset ID and a generation timestamp. Its status is:
- `complete`: the requested assessment scope has sufficient evidence under the applicable policy;
- `partial`: some requested dimensions are supported while others are unavailable;
- `insufficient_data`: the requested scope cannot support a meaningful conclusion.

The first contract increment validates structural integrity and evidence references. The source contract increment defines stable source descriptors, explicit supported/unsupported capability declarations, and separate source-observation and retrieval timestamps. It does not yet define scoring weights, freshness windows, coverage thresholds, persistence, or API behavior; those require explicit policy and tests in subsequent M10 increments.

## Risk score policy

No aggregate numeric risk score is emitted by this increment. A score must not be calculated until M10 defines:
- dimension-specific evidence requirements and coverage;
- deterministic normalization and weighting;
- missing/stale/conflicted evidence treatment;
- score versioning and explanation of contributing findings;
- calibration and validation limitations.

A future scoring implementation must return an explicit insufficient-data state when minimum evidence coverage is not met. It must not silently impute unavailable metrics, treat missing values as zero, or imply precision unsupported by source quality.

## Initial M10 dimensions

1. Contract/security metadata: ownership and administrative controls only when chain-specific source data exists. No universal claim that a token contract is safe.
2. Liquidity/market quality: quote volume, spread, depth, and consistency only when supported by the relevant market source and observation window.
3. Tokenomics: circulating/total/max supply, unlocks, and concentration only when source definitions and timestamps are available and comparable.

Exchange candle volume alone is not proof of on-chain liquidity, holder distribution, or tokenomics. A Binance Spot listing does not imply contract metadata coverage.

## Non-goals

- No live trading or automated trade execution.
- No investment recommendation or guarantee of asset safety.
- No paid data provider requirement.
- No automatic contract verification based only on ticker or token name.
- No fabricated confidence percentage or universal ranking.


## Source capability and provenance contract

A source descriptor has a stable source ID, display name, and declared capabilities. Initial normalized capabilities are:
- `contract_metadata`;
- `market_liquidity`;
- `tokenomics`.

A capability declaration must explicitly state `supported` or `unsupported`. Unsupported declarations require a reason. An omitted capability declaration is not itself proof of support or non-support; orchestration must resolve it explicitly before requesting data.

Every source observation carries a stable source ID, source reference, source observation time, and local retrieval time. These timestamps are distinct: delayed ingestion must not make old source data appear fresh. Retrieval time earlier than observation time is invalid. Provider-specific payloads and meanings must be normalized before they enter the intelligence domain.


## Contract/security evidence increment

The contract-security contract accepts a canonical asset ID and an explicit chain-family, chain-ID, and chain-native contract address. For EIP-155 chains, the address must be a 20-byte hexadecimal address; its original casing is preserved because checksum and normalization rules belong to chain-specific adapters. Other chain families retain their native address format and require their own adapter validation.

Normalized checks currently cover source-code verification, proxy and upgradeability signals, owner control, mint/pause/blacklist functions, and transfer-tax presence. Each check is either observed with an exact boolean value and validated source provenance, or carries an explicit missing/stale/unsupported/conflicted status and reason. Unavailable checks cannot carry a boolean value.

These contracts describe source-backed signals; they do not by themselves declare a contract safe or malicious, assign severity, or produce a risk score. A provider adapter must establish the meaning and reliability of each normalized field before populating it. No explorer/on-chain provider integration is included in this increment.


## Liquidity observation contract increment

The initial liquidity input is a provider-scoped, instrument-scoped, fixed-timeframe window over a half-open UTC range. Window bounds must align to the candle interval and the requested range is capped at 10,000 intervals. Each candle must be final, ordered, unique, inside the requested range, and have a supported quality state. Valid and suspect candles remain distinguishable; downstream calculations must not silently treat suspect observations as valid.

Quote volume and trade count are nullable observations. A missing quote volume is not zero and must not be included in a complete-window turnover total. Decimal values remain strings at this boundary. Source observation and retrieval timestamps remain separate and are validated through the shared provenance contract.

This increment defines input validation only. It does not calculate turnover, spread, order-book depth, on-chain liquidity, liquidity scores, or risk findings. Exchange-reported candle volume must be labeled as venue-reported market activity, not proof of on-chain liquidity.


## Liquidity activity metrics increment

The liquidity metrics calculation reports expected, observed, and missing candle intervals; valid and suspect candle counts; and the presence/missing counts for quote volume and trade count. Coverage is represented by explicit counts against the expected interval count, avoiding a rounded percentage that could obscure small gaps.

Quote turnover is the sum of venue-reported quote-volume values from valid candles only. Trade activity is the sum of trade counts from valid candles only. Decimal quote-volume arithmetic uses arbitrary-precision rational values and emits a plain decimal string; trade totals use arbitrary-precision integers. Neither calculation uses floating-point arithmetic.

A complete total is emitted only when every expected interval has a valid candle and every candle contains the relevant observation. If intervals or fields are missing, or any candle is suspect, the corresponding total is left empty and its completeness flag is false. Suspect observations remain included in source-presence counts but are excluded from trusted totals. Missing values are never imputed as zero.

These are exchange/venue-reported market-activity metrics. They do not measure order-book spread, depth, executable liquidity, on-chain liquidity, or token-holder distribution, and they do not generate a risk score or investment conclusion.


## Liquidity freshness increment

Freshness is evaluated against an explicit UTC `as_of` timestamp and caller-supplied maximum ages for source observation, local retrieval, and the latest completed candle. All three dimensions are evaluated independently; recent ingestion cannot make an old source observation or old candle appear fresh.

The latest candle close boundary is calculated as its open timestamp plus the declared fixed interval. A final candle whose close boundary is after `as_of` is rejected for that evaluation. Future source-observation or retrieval timestamps are also rejected. A window without candles has unknown candle freshness; it is not labeled fresh merely because source metadata is recent.

Freshness outcomes are `fresh`, `stale`, or `unknown`. Thresholds are explicit policy inputs, not hard-coded universal assumptions. The evaluation is deterministic because it does not read the wall clock internally.

Freshness describes recency, not correctness or completeness. It must be interpreted alongside candle quality, interval coverage, provenance, and source-payload integrity. Exchange-provided OHLCV remains venue-specific market data; it must not be represented as a consolidated view of the entire crypto market.


## Market-data correction tracking increment

The current candle table remains the latest provider-scoped observation for efficient reads. A database trigger appends a before/after JSON snapshot to `cip.market_candle_revisions` whenever a material candle field changes through an update. Changes limited to the local `ingested_at` timestamp do not create correction records. Replayed identical observations therefore do not inflate the correction history.

Revision records retain the provider, instrument, timeframe, candle open time, old/new snapshots, old/new source payload hashes, and database recording time. Ordinary UPDATE and DELETE operations against the revision ledger are rejected. Revision history is retained with the owning candle and is removed only when the candle itself is deleted through its foreign-key lifecycle.

This is an audit trail of observed replacements, not proof that the exchange's replacement is objectively correct. It does not yet provide a provider-side correction reason, external event identifier, or cryptographic tamper-proof storage against a database administrator. Historical analysis must be able to select either the latest snapshot or reconstruct the observed revision sequence.

## Candle revision reconstruction increment

The revision ledger can be consumed as an ordered sequence to reconstruct the initial observed snapshot and every subsequent replacement. Reconstruction validates positive, strictly increasing revision IDs, JSON-object snapshots, material changes, and continuity between each replacement and the next revision's previous snapshot. A broken or incomplete sequence is rejected rather than silently repaired.

The result represents the database-observed sequence of provider observations. It does not establish which revision is objectively correct, and it does not provide a point-in-time query API or guarantee retention after deletion of the owning candle.

## Tokenomics supply observation contract increment

The initial tokenomics boundary models circulating, total, and maximum supply as separate observations for one canonical asset. Each observed quantity is a non-negative plain decimal string, paired with an explicit unit, a source-defined metric definition, and validated source provenance. Floating-point values and implicit zero defaults are not accepted.

Unavailable metrics use the shared missing, stale, unsupported, or conflicted statuses and require a reason. They cannot carry a numeric value, unit, definition, or observed provenance. A source that does not publish maximum supply therefore remains explicitly unsupported rather than reporting zero or treating total supply as maximum supply.

This contract does not calculate supply ratios, circulating percentages, unlock schedules, holder concentration, inflation, or risk scores. It also does not compare circulating, total, and maximum values when their definitions or observation contexts differ. Comparability policy and source-specific normalization require separate explicit rules.


## Supply comparability policy increment

Supply comparability is evaluated only between observations of the same canonical asset and the same supply metric. Both observations must be observed, use the exact same normalized unit and source metric definition, and carry valid source/retrieval provenance. The caller supplies an explicit UTC `as_of`, maximum source-observation age, maximum local-retrieval age, and maximum source-observation timestamp skew; no universal time threshold is assumed.

The deterministic result is one of `comparable`, `not_comparable`, or `insufficient_data`, with a reason. Identity, metric, unit, definition, or excessive source-time skew mismatches are not comparable. Unavailable observations and observations outside freshness limits are insufficient data. Future timestamps relative to `as_of` are rejected as not comparable.

This policy compares like-for-like observations of one metric (for example, circulating supply from two sources). It deliberately does not compare circulating supply with total or maximum supply, calculate percentages/ratios, normalize different provider definitions automatically, or infer chain/contract identity from a ticker. Cross-metric ratios require a separately versioned semantic policy and explicit normalization evidence.


## Versioned assessment policy contract increment

A risk assessment policy is versioned and explicitly declares its included dimensions, each dimension's required metric identifiers, dimension weight, and minimum coverage threshold. Dimension weights must sum to 10,000 basis points; coverage thresholds and weights are bounded to 0–10,000 basis points, with non-zero thresholds and weights where required. The policy also declares an overall minimum coverage threshold.

Finding severities map to caller-defined, monotonically non-decreasing basis-point values from informational through critical. These values are policy-defined risk-index inputs, not calibrated probabilities, expected losses, or confidence percentages. A policy must explicitly choose how missing, stale, unsupported, and conflicted evidence affect a dimension: exclude that observation from the dimension score while retaining its coverage impact, or invalidate the dimension. No unavailable status can be assigned a numeric value or silently treated as zero.

This increment defines and validates policy structure only. It does not yet calculate dimension scores, an aggregate score, or assessment status; those calculations require a separate deterministic evaluator and tests. Policy versions must be retained with resulting assessments so historical results can be interpreted under the policy that produced them.


## Deterministic assessment evaluator increment

The evaluator consumes a validated, versioned policy, evidence records, and normalized metric assessments. Each metric assessment identifies one policy dimension and required metric, an evidence status, a policy severity, and references to evidence records with matching dimension/category, metric, and status. Duplicate metric results, non-policy metrics, duplicate evidence IDs, missing references, and mismatched evidence are rejected. A required metric with no supplied result is treated as missing for coverage and policy handling; it is never assigned a numeric value.

Coverage is the count of observed required metrics divided by the number of required metrics in that dimension, represented in basis points using integer arithmetic. Overall coverage is the dimension-weighted mean of dimension coverage. Unavailable evidence follows the configured action: exclusion omits it from the dimension score but still reduces coverage; invalidation prevents that dimension from receiving a score. A dimension receives a score only when it has at least one observed metric, meets its minimum coverage threshold, and has no invalidating unavailable metric.

A dimension score is the arithmetic mean of policy-mapped severity points for observed metrics only. The overall score is the dimension-weighted mean of scored dimensions, normalized by the weights of those dimensions; dimensions without scores are not silently treated as zero. The overall score is emitted only when overall coverage meets the policy threshold and at least one dimension is scoreable. If some dimensions cannot be scored, a supported aggregate is marked partial. If no dimension can be scored, the result is insufficient data. Dimension-level results and coverage remain visible even when the aggregate score is withheld.

All calculations use integer basis-point arithmetic with deterministic nearest-integer rounding. The evaluator does not use floating point, impute missing observations, or interpret a zero severity mapping as missing data. A zero point value is valid only when an observed metric is explicitly mapped to informational severity by the selected policy.

Metric severity inputs are normalized domain assessments, not raw provider values. The evaluator does not infer severity from arbitrary numeric evidence, calibrate probabilities, predict returns, or make buy/sell/safety recommendations. The policy version and per-dimension coverage, exclusions, invalidations, and scores must accompany any persisted or displayed result so the calculation remains explainable.
