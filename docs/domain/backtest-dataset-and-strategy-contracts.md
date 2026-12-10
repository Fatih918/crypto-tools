# Backtest dataset and strategy execution contracts

## Scope

This increment defines two application-layer contracts used by the future worker orchestration:

1. A canonical, bounded snapshot of finalized market candles for the exact manifest range.
2. An exact-version strategy executor registry.

It does not yet query PostgreSQL or execute a production strategy. Those are separate M13.7.2 follow-ups.

## Dataset canonicalization

The canonicalization identifier is `market-candle-dataset-v1`.

`BuildDatasetSnapshot` accepts a provider, manifest scopes, a half-open UTC evaluation range, and provider-scoped market candle observations. It:

- sorts scopes and observations deterministically, so input slice order does not change the digest;
- requires one or more valid scopes and at least one candle;
- defaults to a 50,000-observation budget before allocating canonical output; callers may use `BuildDatasetSnapshotWithLimit` to select another explicit limit up to the hard ceiling of 500,000;
- requires every observation to belong to the selected provider and exactly one declared instrument/timeframe scope;
- accepts only finalized candles with `quality_status=valid`;
- validates OHLCV structure and requires the candle interval to match the declared timeframe;
- requires range boundaries and candle opens to align to the timeframe (weekly boundaries are UTC Monday 00:00);
- requires complete contiguous bars from range start through the exclusive range end for every declared scope;
- rejects duplicate, missing, provisional, suspect, rejected, out-of-range, or cross-provider observations;
- fingerprints canonical JSON containing the canonicalization version, provider, range, sorted scopes, and all candle observations including exact decimal strings, optional quote volume/trade count, finality, quality, and source payload hash.

The returned portfolio candles preserve decimal strings. They are not converted through float64 for accounting. The fingerprint is recomputed from the actual resolved observations; a worker must compare it with the immutable manifest's `DatasetIdentity.Fingerprint` before executing a strategy.

A changed canonicalization format requires a new version identifier. Do not silently update v1 serialization after persisted manifests begin depending on it.

## Strategy executor registry

A strategy implementation exposes an exact `StrategyIdentity` (`ID` plus positive `Version`) and an `Execute` method that receives the immutable manifest and resolved market observations and returns portfolio signals.

The registry:
- rejects nil executors and invalid identities;
- permits only one executor for an exact ID/version pair;
- resolves exact versions only;
- returns `ErrStrategyExecutorNotFound` for an unregistered ID/version;
- does not fall back to a newer/older version or infer a strategy from a display name.

Executors must be deterministic for the same manifest and finalized input. The orchestration layer must validate every returned signal against the manifest's scopes and range before simulation.

No production pattern strategy is registered by this increment. Geometric pattern detection alone does not define trade direction, structural stop selection, or strategy entry rules. Those choices require an explicit strategy definition and remain in M14 strategy research.

## Next M13.7.2 work

- Add a PostgreSQL dataset resolver that reads all provider/instrument/timeframe observations in the exact manifest range, checks venue/market type identity, and returns a bounded snapshot.
- Compare the recomputed snapshot fingerprint with the manifest fingerprint and fail closed on mismatch.
- Add a versioned strategy implementation only after its signal semantics, stop resolver, and no-lookahead behavior are explicitly specified.
- Add PostgreSQL integration tests for gaps, changed source observations, mixed providers, non-final candles, and multiple scopes.


The 50,000 default is intended as a conservative local-first execution budget, not a measured RAM guarantee. The worker applies its configured limit again while resolving PostgreSQL rows. See `docs/domain/backtest-resource-budgets.md`.
