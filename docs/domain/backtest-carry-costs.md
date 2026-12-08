# M13.4.3.1 funding and borrow carry-cost contracts

## Scope

This increment defines versioned conventions and pure exact-decimal calculators for discrete perpetual funding cash flows and time-based short borrow accrual. It does not yet connect carry events to the portfolio event engine or alter portfolio cash/equity/trade records.

## Versioned policy

The `ohlcv-carry-cost-v1` policy fixes these conventions:

- Funding rates are signed decimal fractions. A positive rate means longs pay and shorts receive; a negative rate reverses the cash flow.
- Funding notional is quantity multiplied by the explicitly supplied mark price at the funding event.
- Borrow rates are non-negative annualized decimal fractions.
- Borrow accrual uses ACT/365 Fixed: elapsed nanoseconds divided by exactly 365 × 24 hours.
- Borrow carry applies only to short positions. The current portfolio short model is cash-collateral accounting and does not itself establish that an asset was borrowed.
- Rate availability must be no later than the funding event or borrow interval start. Later observations are rejected to prevent look-ahead.

Custom policy IDs may identify a separately versioned assumption set, but the currently supported convention fields remain explicit and validated. The built-in policy ID/version is immutable.

## Formulas

Let Q be quantity, M the event mark price, and r the signed funding rate:

- funding cash cost for long = Q × M × r
- funding cash cost for short = −Q × M × r

A positive result is a debit; a negative result is a credit.

For borrow, let b be the annualized rate, and Δt the positive elapsed duration:

- borrow cost = Q × M × b × Δt / (365 × 24 × 60 × 60 seconds)

Borrow cost is non-negative under this convention.

All calculations use exact rational decimal arithmetic. No float conversion, inferred funding timestamp, inferred funding rate, or OHLC-derived borrow rate is permitted.

## Provenance and availability

Each input identifies its instrument and source. Funding input carries its event timestamp and rate-availability timestamp. Borrow input carries its accrual interval and rate-availability timestamp. The rate must be available by the start of the event/interval. Persisting full source payloads, dataset fingerprints, and retrieval provenance belongs to reproducible run persistence work.

## Deliberate non-goals

- No funding schedule is inferred from timeframe or candle boundaries.
- No borrow rate is inferred from spot volume, OHLC, or funding rates.
- No exchange-specific settlement schedule, compounding, tiering, rebates, or fee convention is assumed.
- No carry event is yet applied to the portfolio cash/equity ledger or trade net P&L; that is the next integration increment.
- No actual asset borrowing, margin, liquidation, or exchange account behavior is implied.
