# M15.3.2 — Integrity-backed market-regime resolution

## Purpose

Connect the pure M15.3.1 classifier to persisted market data without allowing a caller to supply fabricated candle observations or an arbitrary dataset fingerprint.

## Resolution contract

- The application resolver accepts one provider, instrument, timeframe, exact UTC half-open window, evaluation timestamp, and versioned regime policy.
- The window length must equal the policy lookback and align to UTC epoch bar boundaries.
- The resolver issues a bounded PostgreSQL market-data query with final-only filtering.
- It requires exactly the expected number of candles, in exact ascending interval positions, with matching provider/instrument/timeframe/interval identity.
- Provisional, suspect, rejected/missing, mismatched, or quote-volume-incomplete rows fail closed. It does not silently drop observations and then classify a partial window.
- Every candle must have closed by the evaluation timestamp.
- A deterministic SHA-256 dataset fingerprint binds provider scope, instrument, timeframe, interval, requested window, exact OHLCV/quote-volume values, and any retained source-payload digest.
- The M15.3.1 classifier receives only the resolved observations and the derived fingerprint.

## Integrity boundary and limitations

The fingerprint proves deterministic identity of the selected persisted values; it does not independently prove that an upstream provider supplied truthful data. Source-payload hashes are included when present but are not required because the current market-data schema permits them to be absent. Provider provenance and candle finality rely on the existing ingestion and persistence contract. This increment does not persist a regime artifact, aggregate strategy performance, expose an API, or access final-test data.

## Validation

Unit tests cover final-only scoped query construction, deterministic dataset identity, incomplete windows, provider mismatch, provisional and suspect candles, missing quote volume, timestamp gaps, database errors, and evaluation-time isolation.
