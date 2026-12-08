# Backtesting and Excel report architecture

## Backtest principles

A backtest is a deterministic simulation over a defined dataset and versioned strategy. It must not use future information at decision time.

Required controls:
- No look-ahead bias: signals may only consume data available at that event time.
- No survivorship bias where universe history is available; record universe selection policy.
- Explicit candle-close/open execution timing.
- Fees, spread, slippage, and funding/borrow costs where applicable.
- Position sizing, cash constraints, and risk limits.
- Defined handling for gaps, partial fills, and stop/target collisions within OHLC candles.
- Train/validation/test separation and out-of-sample evaluation.
- Walk-forward validation for strategies whose parameters are tuned.
- Deterministic seeds and versioned algorithms for stochastic components.

A backtest run must persist:
- strategy ID and immutable strategy version
- canonical parameter set
- dataset identity and fingerprint
- instrument/universe and timeframe
- start/end timestamps
- execution model and cost assumptions
- engine and metric versions
- trades, equity observations, and aggregate metrics
- warnings, missing-data report, and run status

## Metrics

At minimum:
- total trades, wins, losses, breakeven
- win rate and loss rate
- gross/net profit and loss
- profit factor
- expectancy per trade and in R
- average win/loss and average reward-to-risk
- maximum drawdown and drawdown duration
- exposure and time in market
- return series and benchmark comparison where meaningful

Metrics must define their formulas and denominator conventions. A win-rate figure without trade count, costs, and test period is insufficient.

## Excel export requirement

The product must offer a downloadable, valid `.xlsx` workbook for each completed backtest. It is a report artifact, not a replacement for the canonical database result.

Proposed worksheets:
1. **Summary:** run identity, asset/universe, timeframe, test period, strategy version, headline metrics, warnings.
2. **Metrics:** metric name, value, formula/definition, units, and benchmark context.
3. **Trades:** one row per simulated trade with entry/exit timestamps, side, size, prices, fees, slippage, P&L, R multiple, and exit reason.
4. **Equity Curve:** timestamp, cash, equity, exposure, and drawdown.
5. **Monthly Returns:** monthly return, benchmark return if available, and trade count.
6. **Configuration:** strategy rules, parameter values, risk settings, execution model, and cost assumptions.
7. **Data Provenance:** provider, venue, instrument IDs, timeframe, UTC range, candle count, missing-data summary, dataset fingerprint, and engine versions.

Workbook quality requirements:
- Generate actual Office Open XML `.xlsx`, never CSV content with an .xlsx extension.
- Use Python `openpyxl` in the reporting adapter.
- Freeze header rows, enable filters, set sensible column widths, and apply consistent number/date formats.
- Keep raw numeric values numeric; do not stringify percentages, prices, or timestamps unnecessarily.
- Include units and metric definitions.
- Include run ID and generated-at UTC timestamp.
- Preserve enough provenance to identify the exact backtest.
- Large exports must be streamed or chunked where practical and respect configured size limits.
- Export generation must be idempotent and must not rerun the backtest.
- Store artifact checksum using SHA-256 and retain export schema version.

The UI should provide an explicit “Download Excel (.xlsx)” action after a run completes. CSV may be offered as a secondary option for individual tabular datasets.

## Acceptance tests

- Open generated workbook with an independent XLSX reader.
- Verify required sheet names and headers.
- Verify numeric cell types and timestamp formats.
- Verify row counts against persisted trades/equity points.
- Verify exported run ID, dataset fingerprint, and strategy version match the source run.
- Verify export does not mutate backtest results.


## Pattern outcome evaluation

The approved version-1 pattern outcome rules are specified in `docs/domain/backtest-outcome-policy.md`. M13 implementation must use that versioned contract: structural stop, 2R target, 20-candle horizon, next-candle-open entry after final swing confirmation, and conservative stop-first resolution when both barriers are touched in one OHLC candle. Pattern candidate lifecycle and outcome lifecycle remain separate. The evaluator must preserve explicit inconclusive results for incomplete or invalid data and must not infer a structural stop from M12 geometric definitions alone.
