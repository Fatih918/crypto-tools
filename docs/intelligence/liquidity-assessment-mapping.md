# Liquidity metric assessment mapping

M10.8.2 converts a validated provider-scoped liquidity window into the two
stable liquidity-dimension metric identifiers consumed by the risk evaluator:

- `quote_turnover`: exact decimal quote-volume total, with the quote-asset
  denomination represented as an instrument-relative unit.
- `trade_count_total`: exact integer count of venue-reported trades.

Call `MapLiquidityWindowToRiskAssessments` with an explicit freshness policy,
a caller-owned evidence ID prefix, and explicit severity classifications for
complete observations. The mapper does not derive severity thresholds from
raw volume or trade counts. Those thresholds are strategy/policy decisions
that must be supplied by the caller.

A metric is emitted as `observed` only when the window is fresh and the
corresponding total is complete. Incomplete coverage becomes `missing`;
freshness failure becomes `stale`; unknown freshness becomes `missing`.
Unavailable evidence carries a reason and `unknown` severity, never a
fabricated zero or score. Evidence records preserve provider ID, source
reference, and source-observation timestamp.

The returned mapping also retains the original liquidity coverage counters and
freshness details. The existing assessment evaluator remains responsible for
applying the versioned policy, dimension coverage threshold, and aggregate
score rules. This mapping does not create findings, determine safety, infer
on-chain liquidity, or estimate probability. Quote-volume units remain
instrument-relative; consumers need canonical instrument metadata to display
the actual quote asset symbol.
