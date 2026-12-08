package backtest

import (
	"errors"
	"fmt"
	"math/big"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	portfolioEngineID      = "deterministic-portfolio"
	portfolioEngineVersion = 1
)

// SimulatePortfolio executes confirmed signals against finalized OHLC candles.
// It is deterministic for identical validated inputs and uses exact decimal
// arithmetic for sizing, cash, collateral, equity, and realized gross P&L.
func SimulatePortfolio(request PortfolioSimulationRequest) (PortfolioSimulationResult, error) {
	if err := request.Validate(); err != nil {
		return PortfolioSimulationResult{}, fmt.Errorf("portfolio simulation request: %w", err)
	}

	candlesBySeries := make(map[string][]PortfolioCandle)
	candleAt := make(map[string]PortfolioCandle, len(request.Candles))
	allCandles := append([]PortfolioCandle(nil), request.Candles...)
	for _, candle := range allCandles {
		key := portfolioSeriesKey(candle.InstrumentID, candle.Timeframe)
		candlesBySeries[key] = append(candlesBySeries[key], candle)
		candleAt[portfolioCandleKey(key, candle.OpenTime)] = candle
	}
	sort.Slice(allCandles, func(i, j int) bool {
		if allCandles[i].OpenTime.Equal(allCandles[j].OpenTime) {
			left := portfolioSeriesKey(allCandles[i].InstrumentID, allCandles[i].Timeframe)
			right := portfolioSeriesKey(allCandles[j].InstrumentID, allCandles[j].Timeframe)
			return left < right
		}
		return allCandles[i].OpenTime.Before(allCandles[j].OpenTime)
	})

	signals := SortPortfolioSignals(request.Signals)
	signalsAt := make(map[string][]PortfolioSignal)
	for _, signal := range signals {
		signalsAt[signal.ConfirmedAt.UTC().Format(time.RFC3339Nano)] = append(signalsAt[signal.ConfirmedAt.UTC().Format(time.RFC3339Nano)], signal)
	}

	cash, _ := decimalRat(request.Config.InitialCash)
	collateral := new(big.Rat)
	positions := make(map[string]*simulatedPosition)
	result := PortfolioSimulationResult{RunID: request.RunID, Trades: []TradeRecord{}, Equity: []PortfolioEquityPoint{}, Rejections: []PortfolioOrderRejection{}}
	lastClose := make(map[string]PortfolioCandle)
	processedAt := make(map[string]struct{})

	for i := 0; i < len(allCandles); {
		at := allCandles[i].OpenTime.UTC()
		j := i
		for j < len(allCandles) && allCandles[j].OpenTime.Equal(at) {
			j++
		}
		batch := allCandles[i:j]
		batchBySeries := make(map[string]PortfolioCandle, len(batch))
		for _, candle := range batch {
			key := portfolioSeriesKey(candle.InstrumentID, candle.Timeframe)
			batchBySeries[key] = candle
			if previous, exists := lastClose[key]; exists {
				interval, err := timeframeDuration(candle.Timeframe)
				if err != nil {
					return PortfolioSimulationResult{}, err
				}
				expected := previous.OpenTime.Add(interval)
				if !candle.OpenTime.Equal(expected) {
					if positions[key] != nil {
						return PortfolioSimulationResult{}, fmt.Errorf("data gap for open position %s/%s at %s: expected %s", candle.InstrumentID, candle.Timeframe, candle.OpenTime, expected)
					}
				}
			}
		}

		// Opening gaps on already-open positions are resolved before new orders
		// at this timestamp can consume released cash.
		for key, candle := range batchBySeries {
			position := positions[key]
			if position == nil {
				continue
			}
			if exitPrice, reason := openingBarrier(position, candle.Open); reason != "" {
				closePosition(&result, positions, key, position, exitPrice, candle.OpenTime, reason, &cash, &collateral)
			}
		}

		// Size new orders using the current event's opening marks for existing
		// positions, not stale prior-candle closes.
		decisionMarks := make(map[string]PortfolioCandle, len(lastClose)+len(batchBySeries))
		for key, mark := range lastClose {
			decisionMarks[key] = mark
		}
		for key, candle := range batchBySeries {
			mark := candle
			mark.Close = candle.Open
			decisionMarks[key] = mark
		}

		// Signals at this timestamp are considered in stable candidate-ID order.
		for _, signal := range signalsAt[at.Format(time.RFC3339Nano)] {
			key := portfolioSeriesKey(signal.InstrumentID, signal.Timeframe)
			candle, exists := candleAt[portfolioCandleKey(key, at)]
			if !exists {
				result.Rejections = append(result.Rejections, PortfolioOrderRejection{CandidateID: signal.CandidateID, At: at, Reason: "execution_candle_missing"})
				continue
			}
			if positions[key] != nil {
				result.Rejections = append(result.Rejections, PortfolioOrderRejection{CandidateID: signal.CandidateID, At: at, Reason: "instrument_timeframe_position_already_open"})
				continue
			}
			if len(positions) >= request.Config.MaxOpenPositions {
				result.Rejections = append(result.Rejections, PortfolioOrderRejection{CandidateID: signal.CandidateID, At: at, Reason: "max_open_positions_reached"})
				continue
			}
			if signal.Side == OutcomeSideShort && !request.Config.AllowShort {
				result.Rejections = append(result.Rejections, PortfolioOrderRejection{CandidateID: signal.CandidateID, At: at, Reason: "short_positions_disabled"})
				continue
			}
			entry, _ := decimalRat(candle.Open)
			stop, _ := decimalRat(signal.StructuralStop)
			size, err := CalculateFixedRiskPositionSize(request.Config.Sizing, PositionSizingInput{
				Equity:     canonicalDecimalRat(portfolioEquity(cash, collateral, positions, decisionMarks)),
				EntryPrice: candle.Open, StopPrice: signal.StructuralStop, Side: signal.Side,
			})
			if err != nil {
				reason := "position_sizing_failed"
				if errors.Is(err, ErrPositionSizeBelowMinimum) {
					reason = "position_below_minimum"
				}
				result.Rejections = append(result.Rejections, PortfolioOrderRejection{CandidateID: signal.CandidateID, At: at, Reason: reason})
				continue
			}
			quantity, _ := decimalRat(size.Quantity)
			notional := new(big.Rat).Mul(quantity, entry)
			if cash.Cmp(notional) < 0 {
				result.Rejections = append(result.Rejections, PortfolioOrderRejection{CandidateID: signal.CandidateID, At: at, Reason: "insufficient_available_cash"})
				continue
			}
			distance := new(big.Rat).Sub(entry, stop)
			if distance.Sign() < 0 {
				distance.Neg(distance)
			}
			targetDistance := new(big.Rat).Mul(distance, big.NewRat(2, 1))
			target := new(big.Rat).Set(entry)
			if signal.Side == OutcomeSideLong {
				target.Add(target, targetDistance)
			} else {
				target.Sub(target, targetDistance)
			}
			cash.Sub(cash, notional)
			if signal.Side == OutcomeSideShort {
				collateral.Add(collateral, notional)
			}
			positions[key] = &simulatedPosition{
				tradeID: signal.CandidateID, candidateID: signal.CandidateID,
				instrumentID: signal.InstrumentID, timeframe: signal.Timeframe, side: signal.Side,
				quantity: quantity, entry: entry, stop: stop, target: target, openedAt: at,
				collateral: new(big.Rat).Set(notional),
			}
		}

		// Intrabar barriers are evaluated after entries at the open. If both
		// barriers are touched in one OHLC candle, the stop wins conservatively.
		for key, candle := range batchBySeries {
			position := positions[key]
			if position == nil {
				continue
			}
			exitPrice, reason := intrabarBarrier(position, candle)
			if reason != "" {
				interval, _ := timeframeDuration(candle.Timeframe)
				closePosition(&result, positions, key, position, exitPrice, candle.OpenTime.Add(interval), reason, &cash, &collateral)
			}
			lastClose[key] = candle
			processedAt[key] = struct{}{}
		}
		for key, candle := range batchBySeries {
			if _, exists := processedAt[key]; !exists {
				lastClose[key] = candle
			}
			delete(processedAt, key)
		}
		result.Equity = append(result.Equity, equityPoint(at, cash, collateral, positions, lastClose))
		i = j
	}

	// Mark remaining positions to the final close in their own series. Do not
	// invent a price beyond the supplied dataset.
	for key, position := range positions {
		candle, exists := lastClose[key]
		if !exists {
			return PortfolioSimulationResult{}, fmt.Errorf("open position %s has no final mark", key)
		}
		interval, _ := timeframeDuration(candle.Timeframe)
		closePosition(&result, positions, key, position, candle.Close, candle.OpenTime.Add(interval), "end_of_test", &cash, &collateral)
	}
	if len(lastClose) > 0 {
		var finalAt time.Time
		for _, candle := range lastClose {
			interval, err := timeframeDuration(candle.Timeframe)
			if err != nil {
				return PortfolioSimulationResult{}, err
			}
			closeAt := candle.OpenTime.Add(interval)
			if closeAt.After(finalAt) {
				finalAt = closeAt
			}
		}
		result.Equity = append(result.Equity, equityPoint(finalAt, cash, collateral, positions, lastClose))
	}
	if err := result.Validate(); err != nil {
		return PortfolioSimulationResult{}, fmt.Errorf("portfolio simulation result: %w", err)
	}
	return result, nil
}

type simulatedPosition struct {
	tradeID, candidateID, instrumentID, timeframe string
	side                                          PatternOutcomeSide
	quantity, entry, stop, target, collateral     *big.Rat
	openedAt                                      time.Time
}

func openingBarrier(position *simulatedPosition, open string) (string, string) {
	price, _ := decimalRat(open)
	if position.side == OutcomeSideLong {
		if price.Cmp(position.stop) <= 0 {
			return canonicalDecimalRat(price), "stop_loss"
		}
		if price.Cmp(position.target) >= 0 {
			return canonicalDecimalRat(price), "take_profit"
		}
	} else {
		if price.Cmp(position.stop) >= 0 {
			return canonicalDecimalRat(price), "stop_loss"
		}
		if price.Cmp(position.target) <= 0 {
			return canonicalDecimalRat(price), "take_profit"
		}
	}
	return "", ""
}

func intrabarBarrier(position *simulatedPosition, candle PortfolioCandle) (string, string) {
	high, _ := decimalRat(candle.High)
	low, _ := decimalRat(candle.Low)
	if position.side == OutcomeSideLong {
		stopHit, targetHit := low.Cmp(position.stop) <= 0, high.Cmp(position.target) >= 0
		if stopHit {
			return canonicalDecimalRat(position.stop), "stop_loss"
		}
		if targetHit {
			return canonicalDecimalRat(position.target), "take_profit"
		}
	} else {
		stopHit, targetHit := high.Cmp(position.stop) >= 0, low.Cmp(position.target) <= 0
		if stopHit {
			return canonicalDecimalRat(position.stop), "stop_loss"
		}
		if targetHit {
			return canonicalDecimalRat(position.target), "take_profit"
		}
	}
	return "", ""
}

func closePosition(result *PortfolioSimulationResult, positions map[string]*simulatedPosition, key string, position *simulatedPosition, exitPrice string, exitAt time.Time, reason string, cash, collateral *big.Rat) {
	exit, _ := decimalRat(exitPrice)
	priceDelta := new(big.Rat).Sub(exit, position.entry)
	gross := new(big.Rat).Mul(priceDelta, position.quantity)
	if position.side == OutcomeSideShort {
		gross.Neg(gross)
	}
	if position.side == OutcomeSideLong {
		cash.Add(cash, new(big.Rat).Mul(exit, position.quantity))
	} else {
		cash.Add(cash, new(big.Rat).Add(position.collateral, gross))
		collateral.Sub(collateral, position.collateral)
	}
	result.Trades = append(result.Trades, TradeRecord{
		TradeID: position.tradeID, RunID: result.RunID, InstrumentID: position.instrumentID,
		Timeframe: position.timeframe, Side: position.side, Quantity: canonicalDecimalRat(position.quantity),
		EntryPrice: canonicalDecimalRat(position.entry), ExitPrice: canonicalDecimalRat(exit),
		EntryAt: position.openedAt, ExitAt: exitAt, ExitReason: reason, GrossPnL: canonicalDecimalRat(gross),
	})
	delete(positions, key)
}

func portfolioEquity(cash, collateral *big.Rat, positions map[string]*simulatedPosition, marks map[string]PortfolioCandle) *big.Rat {
	equity := new(big.Rat).Add(cash, collateral)
	for key, position := range positions {
		candle, ok := marks[key]
		if !ok {
			continue
		}
		mark, _ := decimalRat(candle.Close)
		value := new(big.Rat).Mul(position.quantity, mark)
		if position.side == OutcomeSideLong {
			equity.Add(equity, value)
		} else {
			pnl := new(big.Rat).Mul(position.quantity, new(big.Rat).Sub(position.entry, mark))
			equity.Add(equity, pnl)
		}
	}
	return equity
}

func equityPoint(at time.Time, cash, collateral *big.Rat, positions map[string]*simulatedPosition, marks map[string]PortfolioCandle) PortfolioEquityPoint {
	return PortfolioEquityPoint{At: at.UTC(), Cash: canonicalDecimalRat(cash), Equity: canonicalDecimalRat(portfolioEquity(cash, collateral, positions, marks)), OpenPositions: len(positions)}
}

func timeframeDuration(value string) (time.Duration, error) {
	unit := value[len(value)-1]
	count, err := strconv.ParseInt(value[:len(value)-1], 10, 64)
	if err != nil || count <= 0 {
		return 0, fmt.Errorf("invalid timeframe %q", value)
	}
	var duration time.Duration
	switch unit {
	case 'm':
		duration = time.Duration(count) * time.Minute
	case 'h':
		duration = time.Duration(count) * time.Hour
	case 'd':
		duration = time.Duration(count) * 24 * time.Hour
	case 'w':
		duration = time.Duration(count) * 7 * 24 * time.Hour
	default:
		return 0, fmt.Errorf("unsupported timeframe %q", value)
	}
	if duration <= 0 {
		return 0, fmt.Errorf("timeframe duration overflow for %q", value)
	}
	return duration, nil
}

var _ = strings.TrimSpace
