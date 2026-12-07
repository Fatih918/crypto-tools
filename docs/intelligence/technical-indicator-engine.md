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

## Implemented: SMA and EMA

Both initial implementations operate on candle **close** prices and accept an explicit positive integer period.

### Simple moving average

`CalculateSMA(candles, interval, period)` computes the arithmetic mean of the current close and the preceding `period-1` closes. The first `period-1` output points are `warmup`; the first ready value is timestamped at the period-th candle. A sliding sum is used; non-finite results are returned as errors.

### Exponential moving average

`CalculateEMA(candles, interval, period)` uses:

`alpha = 2 / (period + 1)`

The first EMA is seeded with the arithmetic mean of the first complete period. Each later value is:

`EMA[t] = alpha * Close[t] + (1-alpha) * EMA[t-1]`

The first `period-1` output points are `warmup`. Period 1 returns each candle close directly. Non-finite results are returned as errors.

Both functions validate the complete candle input before calculation and return one output point per input candle. If there are fewer candles than the requested period, all points remain warmup; this is not treated as a calculation error.

## Relative Strength Index

`CalculateRSI(candles, interval, period)` operates on close-price changes and uses Wilder's smoothing. The first `period` output points are warmup because RSI requires `period` price changes, not merely `period` candles. The initial average gain and loss are arithmetic means of the first `period` changes; subsequent averages use Wilder's recursive smoothing. The output key is `value` and the range is 0–100. If average loss is zero and gain is positive, RSI is 100; if both averages are zero, RSI is 50; if average gain is zero and loss is positive, RSI is 0. Period must be positive. Insufficient input remains warmup, and non-finite results are rejected.

## Moving Average Convergence Divergence

`CalculateMACD(candles, interval, fastPeriod, slowPeriod, signalPeriod)` operates on close prices. The fast period must be positive and strictly less than the positive slow period; the signal period must also be positive. The MACD line is the fast EMA minus the slow EMA. The signal line is an EMA of MACD values, seeded with the arithmetic mean of its first complete signal-period window and then smoothed with `alpha = 2 / (signalPeriod + 1)`. The histogram is MACD line minus signal line. Output keys are `macd`, `signal`, and `histogram`; parameter keys are `fast_period`, `slow_period`, and `signal_period`. No point is marked ready until both component EMAs and the signal EMA are ready. With the conventional 12/26/9 parameters, the first ready point is at candle index 33 (the 34th candle). Insufficient input remains warmup; non-finite intermediate or output values are rejected.

## Average True Range

`CalculateATR(candles, interval, period)` calculates true range as the maximum of high-low, absolute high-minus-previous-close, and absolute low-minus-previous-close. For the first candle, where no previous close exists, true range is high-low. The first ATR is the arithmetic mean of the first `period` true ranges; subsequent values use Wilder smoothing: `((period-1)*previousATR + currentTR) / period`. The first `period-1` points are warmup; the first ready point is aligned to candle index `period-1`. Output key is `value`. Non-finite true ranges, seed sums, and ATR values are rejected.

## Bollinger Bands

`CalculateBollingerBands(candles, interval, period, stddevMultiplier)` operates on close prices. The middle band is the SMA over the current complete window. The standard deviation is the population standard deviation over that same window (variance divides by `period`, not `period-1`). Upper and lower bands are the middle band plus/minus the standard deviation multiplied by the explicit positive integer multiplier. Output keys are `upper`, `middle`, and `lower`; parameter keys are `period` and `stddev_multiplier`. The integer multiplier is intentional because the version-1 series metadata stores integer parameters. The first `period-1` points are warmup. Non-finite variance, band width, or band values are rejected.

## Volume indicators

Volume calculations never infer or convert units. The caller must explicitly declare whether `Candle.Volume` already represents base-asset volume or quote-currency volume using `VolumeUnitBase` or `VolumeUnitQuote`. The selected unit is encoded in the indicator identifier (for example, `volume_sma_base` or `obv_quote`) because version-1 series parameters are integer-only. This declaration does not transform one unit into the other; callers must provide candles whose volume field is already expressed in the declared unit.

### Volume simple moving average

`CalculateVolumeSMA(candles, interval, period, unit)` computes the arithmetic mean of `Candle.Volume` over the current complete rolling window. The first `period-1` points are warmup; the first ready value is aligned to the period-th candle. The output key is `value`, and `period` is retained in integer parameters. Rolling sums and outputs must remain finite.

### On-Balance Volume

`CalculateOBV(candles, interval, unit)` marks the first point warmup because there is no previous close to establish direction. For each subsequent candle, it adds that candle's volume when close increases, subtracts volume when close decreases, and carries the previous OBV when close is unchanged. The output key is `value`; the cumulative result may be negative. Every cumulative result must remain finite.

## Non-goals

No buy/sell signals, strategy rules, backtesting, scoring, exchange access, on-chain inference, or database/API integration is part of the indicator package. Those concerns belong to later application milestones.

## Validation

Run:

```powershell
go test ./internal/indicators
```

The CI quality gate additionally runs formatting, all Go tests, race detection, and `go vet`.
