# M15.3.1 — Deterministic market-regime domain

## Purpose

Define a versioned, reproducible market-condition classification that is safe to attach to an evaluation timestamp. The first increment classifies trailing price direction, realized candle-range volatility, and quote-volume liquidity. It is a domain contract only; it does not fetch market data, persist artifacts, or change strategy selection.

## Contract

- `MarketRegimePolicy` makes lookback length, minimum sample count, bar interval, and every threshold explicit.
- `MarketRegimeObservation` accepts completed-candle OHLC and quote volume as canonical decimal strings. Binary floating-point input is deliberately excluded.
- `BuildMarketRegime` accepts one dataset fingerprint and UTC evaluation timestamp. It rejects observations after that timestamp, non-contiguous bars, invalid OHLC ranges, invalid decimals, and unbounded windows.
- Trend is computed from the first and last close in the trailing window. Volatility is the arithmetic mean of per-candle `(high-low)/close` percentages. Liquidity is mean quote volume per candle.
- Threshold equality is deterministic: trend boundaries are sideways; volatility/liquidity boundaries enter the low/high band respectively.
- If the sample count is below policy, all three labels remain `unknown`, status is `insufficient_evidence`, and derived metrics are omitted.
- The complete policy, dataset, evaluation time, observed window, sample count, labels, and metrics are fingerprinted.

## Safety boundaries

This increment is a pure domain classifier. The caller remains responsible for resolving candles from the declared dataset and proving source integrity. It cannot independently prove provider provenance, candle finality, or missing intervals beyond the declared fixed bar interval. No future observation is accepted, no final-test partition is accessed, and no strategy is promoted from regime labels.

## Validation

Unit tests cover deterministic fingerprints, upward trend/low volatility/high liquidity classification, insufficient-sample unknown states, future observations, timestamp gaps, invalid OHLC, and overlapping policy thresholds. PostgreSQL persistence, market-data repository integration, per-regime performance aggregation, and report APIs remain future M15.3 increments.
