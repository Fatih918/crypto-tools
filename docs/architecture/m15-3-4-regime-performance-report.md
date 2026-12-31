# M15.3.4 — Regime performance segmentation and report

## Attribution contract

Each completed trade is attributed at its immutable M13 `EntryAt` timestamp. The report selects the latest artifact with the exact provider, instrument, timeframe, and requested policy fingerprint whose `evaluated_at` is no later than entry. This is deliberately entry-time attribution, not a claim about the strategy's earlier signal-generation context.

An artifact is current only while its age is no greater than one bar interval declared by its own versioned policy. A stale artifact is recorded but never used to classify the trade. An insufficient-evidence artifact remains visible as an explicit unknown segment and is not silently treated as a known regime. No matching artifact is reported as missing evidence.

## Segment metrics

The report groups eligible trades independently by trend, volatility, and liquidity. Each segment includes its policy-derived definition, sample count, win/loss/breakeven counts, win rate, gross and net PnL, average net PnL, average realized R, entry-date coverage, and evidence-quality status. Decimal aggregates use rational arithmetic and deterministic 18-place serialization.

Coverage distinguishes classified, insufficient-evidence, stale-artifact, and missing-artifact trades. A zero-trade run returns an explicit `no_trades` report rather than a fabricated segment.

## Trust boundary and API

The application service accepts a run ID and policy fingerprint, resolves the immutable run manifest, requires a succeeded lifecycle, and loads the M13 result through its integrity-verifying repository. Regime artifacts are queried with exact scope and policy filters, bounded to the run window plus a maximum one-year lookback, capped at 10,000 artifacts per scope, and individually checked for JSONB digest, strict payload decoding, domain fingerprints, and normalized-column consistency.

The read-only endpoint is:

`GET /api/v1/backtests/{run_id}/market-regimes/{policy_fingerprint}/report`

It accepts no query parameters and returns `private, no-store`. The report is deterministically assembled from immutable sources on read; it does not create a second persistence lifecycle or alter M13 results.

## Interpretation limits

These are descriptive trade-level associations. They do not prove that a regime caused the outcome, do not establish statistical significance, and do not replace out-of-sample or multiple-testing controls. Portfolio-level drawdown and exposure are intentionally not allocated to regimes because overlapping positions make such allocation non-additive. Missing artifacts mean no matching evidence was found within the bounded lookback, not that the market was in an unknown regime.
