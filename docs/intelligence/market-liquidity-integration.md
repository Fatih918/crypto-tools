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
