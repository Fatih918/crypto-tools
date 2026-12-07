# Technical Indicator Engine

## Scope

The indicator engine is a deterministic, pure calculation layer. It consumes validated candle observations and produces timestamp-aligned indicator series. It does not fetch providers, read the database, generate trade signals, rank assets, or make investment recommendations.

## Input contract

The initial Go contract is `internal/indicators.Candle`:

- OHLC prices must be finite and strictly positive.
- Volume must be finite and non-negative.
- High/low must enclose open and close.
- Timestamps are UTC candle open times, strictly increasing and unique.
- Every candle must be final and have quality status `valid`; provisional, suspect, and rejected observations are excluded.
- A caller supplies one positive candle interval. The series must be contiguous at exactly that interval.
- Gaps are rejected. The engine does not synthesize, interpolate, forward-fill, or bridge missing candles. A caller may split data into contiguous segments and calculate each segment independently.

This deliberately strict boundary prevents a rolling period from silently spanning missing observations. It also means a data window with a gap cannot be passed as one continuous series.

## Numeric convention

- Calculations use Go `float64` (IEEE-754 binary64).
- Inputs and intermediate values are not rounded between calculation steps.
- Output values are raw finite `float64` values. Presentation and export layers choose display precision; they must not feed rounded display values back into calculations.
- NaN and positive/negative infinity are invalid inputs and outputs.
- This provides deterministic calculation order and repeatable fixtures within the supported Go runtime/platform. It is not arbitrary-precision decimal arithmetic and does not promise bit-identical results across every architecture or math-library implementation, particularly for square-root-based indicators.

## Output contract

`IndicatorSeries` carries an indicator identifier, contract version, integer parameters, and ordered `IndicatorPoint` values.

- Each point is aligned to the input candle's open timestamp in UTC.
- `warmup` points have no values; `ready` points contain one or more named finite values.
- No synthetic timestamps or forward-filled values are emitted.
- The initial contract version is `1`. A breaking shape or semantic change requires a version change.
- Indicator-specific output keys and parameter names are documented with their implementation.

## Calculation conventions to be fixed by implementation

- SMA: arithmetic mean over exactly the configured number of observations.
- EMA: smoothing factor `2 / (period + 1)`; seed with the first complete SMA window, then apply the recursive EMA formula.
- RSI: Wilder's smoothing; first average gain/loss uses the initial period of price changes. If average loss is zero and gain is positive, RSI is 100; if both are zero, RSI is 50.
- MACD: fast EMA minus slow EMA; signal line is an EMA of the MACD line. No MACD output is ready until both component EMAs and the signal EMA are ready.
- ATR: true range uses the previous close; initial ATR is the arithmetic mean of the first period of true ranges, followed by Wilder smoothing.
- Bollinger Bands: SMA basis and population standard deviation over the same complete window; multiplier is explicit.
- Volume indicators: use the caller-selected base or quote volume consistently; the unit must be carried as input metadata and must not be guessed.

## Non-goals

No buy/sell signals, strategy rules, backtesting, scoring, exchange access, on-chain inference, or database/API integration is part of the indicator package. Those concerns belong to later application milestones.

## Validation

Run:

```powershell
go test ./internal/indicators
```

The CI quality gate additionally runs formatting, all Go tests, race detection, and `go vet`.
