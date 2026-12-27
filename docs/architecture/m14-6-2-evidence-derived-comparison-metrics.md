# M14.6.2 — Evidence-derived comparison metrics

## Purpose

Create a deterministic, versioned descriptive comparison of per-source performance metrics for a cohort admitted by M14.6.1. This is not a portfolio-level recomputation, optimizer, ranking system, or profitability claim.

## Trust boundary

The pure domain builder accepts immutable cohort references and per-source metric values. It does not access PostgreSQL or independently prove that source evidence exists. The application layer must load each source's immutable run manifest, result, and evidence artifact through integrity-verifying repositories and compare the resulting fingerprints before calling the builder. Client-supplied metric values are never authoritative.

## Compatibility and provenance

- Recompute and validate the cohort fingerprint before accepting metric observations.
- Require an exact one-to-one match between cohort references and metric sources.
- Bind each observation to the exact source ID, input fingerprint, result fingerprint, and evidence fingerprint from the cohort.
- Reject missing, extra, duplicate, or mismatched sources.
- Require the metric policy on every source to match the cohort identity.

## Metric availability

Every metric observation carries one of the existing availability states: available, unavailable, or undefined.

- Available requires a valid decimal value.
- Unavailable and undefined must not carry a numeric value.
- Only available observations contribute to mean, median, minimum, and maximum.
- Each summary retains total sample count and separate available, unavailable, and undefined counts.
- If no numeric observations exist, a summary is unavailable if any source is unavailable; otherwise it is undefined.

This prevents missing or mathematically undefined values from being silently converted to zero.

## Descriptive metrics

The report includes per-source observations and descriptive summaries for:
- trade count;
- net total return percent;
- net expectancy per trade;
- profit factor;
- maximum drawdown percent;
- exposure percent;
- benchmark return and excess return;
- average realized R.

The report does not pool trades, equity curves, or overlapping walk-forward windows. Means/medians are descriptive statistics across the supplied source observations, not a synthetic portfolio result or a ranking score. Drawdown duration and regime/window stability remain future extensions because their definitions require richer aligned time-series evidence.

## Determinism and numeric policy

Metric series are emitted in a fixed schema order and source observations follow canonical cohort order. Decimal summaries use exact rational arithmetic internally and serialize to 12 fractional digits with trailing zeroes removed. This rounding policy is versioned by ResearchComparisonMetricsPolicyVersion.

## Scope boundaries

No PostgreSQL report persistence, HTTP API, ranking, optimizer, XLSX export, or recalculation of M13 simulations. Those belong to M14.6.3 or later.

## Validation

Unit tests cover deterministic source binding, mean/median/min/max, unavailable and undefined preservation, malformed decimals, metric-policy mismatch, cohort fingerprint corruption, and source/evidence mismatch. Full repository CI remains the acceptance gate.
