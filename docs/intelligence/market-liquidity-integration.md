# Persisted market data to liquidity window

## Scope

The M10.8.1 application service projects already-persisted provider-scoped market candles into the normalized `intelligence.LiquidityWindow` contract. It is a read-only integration boundary; it does not fetch from exchanges, create risk findings, assign scores, or persist assessments.

## Query behavior

- A request identifies exactly one provider, instrument, timeframe, interval, and UTC half-open range `[from, to)`.
- Window bounds and source provenance are validated before the repository is called.
- The service requests final candles only, excludes rejected observations through the market-data repository, and preserves valid versus suspect quality.
- Nullable quote volume and trade count remain nullable. Missing intervals remain absent so the existing metrics calculator reports coverage gaps instead of imputing zero.
- The current repository read contract is capped at 1,000 rows; this increment rejects larger windows before querying. Bounded multi-page reads can be added separately if needed.
- Provider/instrument/timeframe/interval mismatches or provisional rows returned by a repository implementation are rejected.

## Provenance

The caller must provide `SourceProvenance`. The service deliberately does not infer source observation time from local ingestion time. This keeps source observation and retrieval timestamps explicit. Provider-specific acquisition workflows must supply a stable source reference and defensible timestamps before this service is used in an assessment pipeline.

## Semantics and limitations

The output represents venue-reported candle activity only. Quote turnover and trade count do not establish spread, order-book depth, executable liquidity, on-chain liquidity, holder distribution, or tokenomics. A provider's missing observation remains missing; a suspect candle remains suspect and is excluded from trusted totals by the existing metrics calculator.

## Capability-aware assessment mapping

`MapLiquiditySourceToRiskAssessments` requires both a validated `SourceDescriptor` and an explicit `CapabilityDeclaration` for `market_liquidity`.

- A supported declaration must also appear in the source descriptor, and the caller must provide a liquidity window whose provenance `SourceID` matches the descriptor ID. The existing freshness/coverage mapping is then applied.
- An unsupported declaration requires a reason, must not conflict with the descriptor's capability list, and must not include a liquidity window.
- Unsupported sources produce explicit `unsupported` evidence and metric assessments for quote turnover and trade count. Values and units remain empty, severity remains unknown, and the declaration reason is retained.
- Contradictory descriptor/declaration pairs, missing supported-source data, and mismatched provenance are rejected.
- The capability contract only establishes whether a source claims support. It does not verify provider honesty or prove that a returned observation is correct.
- Missing, stale, and conflicted observations remain distinct statuses handled by the existing evidence contracts and assessment policy; unsupported is not silently converted to missing or a zero score.
