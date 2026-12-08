# M13.4.3.1 funding and borrow carry-cost contracts

## Scope

This increment defines versioned conventions and pure exact-decimal calculators for discrete perpetual funding cash flows and time-based short borrow accrual. Portfolio requests carry explicit funding events and borrow intervals. The portfolio engine applies eligible events to available cash and the matching trade ledger using the versioned policy. No event schedule or rate is inferred from candles.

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
- Funding/borrow events without a matching open position, matching side, and exact position quantity are rejected.
- Opening-gap exits are processed before carry settlement at the same candle timestamp; carry settlement occurs before new entries and intrabar barrier checks.
- Funding credits are negative carry costs; borrow accruals are non-negative debits. Carry is included in trade net P&L and separately reported from execution trading costs.
- Carry debits cannot make available cash negative; the simulator returns an explicit error rather than assuming margin, liquidation, or credit.
- Applied carry records preserve event ID, trade ID, instrument, settlement timestamp, source ID, and signed amount. Result validation reconciles records to per-trade carry totals.
- No actual asset borrowing, margin, liquidation, or exchange account behavior is implied.
