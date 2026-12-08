package backtest

import (
	"errors"
	"fmt"
	"math"
	"time"
)

// OutcomeCandle is one finalized OHLC observation. OpenTime identifies the
// candle's opening event; its high/low/close become available only at close.
type OutcomeCandle struct {
	OpenTime      time.Time
	Open          float64
	High          float64
	Low           float64
	Close         float64
	IsFinal       bool
	QualityStatus string
}

// EvaluatePatternOutcome evaluates one confirmed pattern against chronological
// candles. SignalConfirmedAt is the information-availability timestamp (the
// confirmation candle close); the entry is the candle opening exactly then.
// The entry candle is candle one of the configured evaluation horizon.
func EvaluatePatternOutcome(request PatternOutcomeEvaluationRequest, candles []OutcomeCandle, interval time.Duration) (PatternOutcomeResult, error) {
	if err := request.Validate(); err != nil {
		return PatternOutcomeResult{}, fmt.Errorf("validate outcome request: %w", err)
	}
	if interval <= 0 {
		return PatternOutcomeResult{}, errors.New("candle interval must be positive")
	}

	result := PatternOutcomeResult{
		CandidateID:         request.CandidateID,
		DefinitionID:        request.DefinitionID,
		DefinitionVersion:   request.DefinitionVersion,
		SignalConfirmedAt:   request.SignalConfirmedAt,
		DatasetFingerprint:  request.DatasetFingerprint,
		StopResolverID:      request.StopResolverID,
		StopResolverVersion: request.StopResolverVersion,
		Policy:              request.Policy,
		Side:                request.Side,
		Status:              OutcomeInconclusive,
		Reason:              "entry candle is unavailable",
	}

	entryIndex := -1
	for i := range candles {
		if err := validateUTCTimestamp(candles[i].OpenTime); err != nil {
			return result, fmt.Errorf("candle %d timestamp: %w", i, err)
		}
		if candles[i].OpenTime.Equal(request.SignalConfirmedAt) {
			entryIndex = i
			break
		}
		if candles[i].OpenTime.After(request.SignalConfirmedAt) {
			result.Reason = "expected next-candle entry timestamp is missing"
			return result, nil
		}
	}
	if entryIndex < 0 {
		return result, nil
	}

	entry := candles[entryIndex]
	if err := validateOutcomeCandle(entry); err != nil {
		result.Reason = "invalid entry candle: " + err.Error()
		return result, nil
	}
	if request.Side == OutcomeSideLong && request.StructuralStop >= entry.Open {
		result.Reason = "structural stop must be below long entry price"
		return result, nil
	}
	if request.Side == OutcomeSideShort && request.StructuralStop <= entry.Open {
		result.Reason = "structural stop must be above short entry price"
		return result, nil
	}

	risk := math.Abs(entry.Open - request.StructuralStop)
	target := entry.Open + risk*float64(request.Policy.TargetRiskMultiple)
	if request.Side == OutcomeSideShort {
		target = entry.Open - risk*float64(request.Policy.TargetRiskMultiple)
	}
	if !positiveFiniteBacktest(target) || !positiveFiniteBacktest(risk) {
		result.Reason = "entry, stop, and target produce invalid risk geometry"
		return result, nil
	}

	entryTime := entry.OpenTime
	result.EntryTime = entryTime
	result.EntryPrice = entry.Open
	result.StopPrice = request.StructuralStop
	result.TargetPrice = target

	var previousOpen time.Time
	for offset := 0; offset < request.Policy.EvaluationCandles; offset++ {
		index := entryIndex + offset
		if index >= len(candles) {
			result.Reason = "insufficient finalized candles to complete evaluation horizon"
			return result, nil
		}
		candle := candles[index]
		if err := validateOutcomeCandle(candle); err != nil {
			result.Reason = fmt.Sprintf("invalid candle at evaluation offset %d: %v", offset, err)
			return result, nil
		}
		if offset == 0 {
			if !candle.OpenTime.Equal(request.SignalConfirmedAt) {
				result.Reason = "entry candle does not align with signal confirmation"
				return result, nil
			}
		} else if !candle.OpenTime.Equal(previousOpen.Add(interval)) {
			result.Reason = fmt.Sprintf("candle gap or duplicate at evaluation offset %d", offset)
			return result, nil
		}
		previousOpen = candle.OpenTime
		result.CandlesExamined++

		// Opening gaps are ordered before the candle's intrabar range.
		if stopReachedAtOpen(request.Side, candle.Open, result.StopPrice) {
			result.Status = OutcomeFailure
			result.Reason = "structural stop crossed at candle open"
			resolved := candle.OpenTime
			result.ResolvedAt = &resolved
			return result, nil
		}
		if targetReachedAtOpen(request.Side, candle.Open, result.TargetPrice) {
			result.Status = OutcomeSuccess
			result.Reason = "2R target crossed at candle open"
			resolved := candle.OpenTime
			result.ResolvedAt = &resolved
			return result, nil
		}
		stopHit, targetHit := outcomeIntrabarBarriersHit(request.Side, candle, result.StopPrice, result.TargetPrice)
		if stopHit {
			result.Status = OutcomeFailure
			result.Reason = "structural stop reached before or ambiguously with target"
			resolved := candle.OpenTime.Add(interval)
			result.ResolvedAt = &resolved
			return result, nil
		}
		if targetHit {
			result.Status = OutcomeSuccess
			result.Reason = "2R target reached before structural stop"
			resolved := candle.OpenTime.Add(interval)
			result.ResolvedAt = &resolved
			return result, nil
		}
	}

	result.Status = OutcomeExpired
	result.Reason = "neither structural stop nor 2R target reached within evaluation horizon"
	resolved := candles[entryIndex+request.Policy.EvaluationCandles-1].OpenTime.Add(interval)
	result.ResolvedAt = &resolved
	return result, nil
}

func stopReachedAtOpen(side PatternOutcomeSide, open, stop float64) bool {
	if side == OutcomeSideLong {
		return open <= stop
	}
	return open >= stop
}

func targetReachedAtOpen(side PatternOutcomeSide, open, target float64) bool {
	if side == OutcomeSideLong {
		return open >= target
	}
	return open <= target
}

func outcomeIntrabarBarriersHit(side PatternOutcomeSide, candle OutcomeCandle, stop, target float64) (stopHit, targetHit bool) {
	if side == OutcomeSideLong {
		stopHit = candle.Low <= stop
		targetHit = candle.High >= target
	} else {
		stopHit = candle.High >= stop
		targetHit = candle.Low <= target
	}
	return stopHit, targetHit
}

func validateOutcomeCandle(candle OutcomeCandle) error {
	if err := validateUTCTimestamp(candle.OpenTime); err != nil {
		return err
	}
	if !candle.IsFinal {
		return errors.New("candle is not finalized")
	}
	if candle.QualityStatus != "valid" {
		return errors.New("candle quality status is not valid")
	}
	values := []float64{candle.Open, candle.High, candle.Low, candle.Close}
	for _, value := range values {
		if !positiveFiniteBacktest(value) {
			return errors.New("OHLC values must be finite and positive")
		}
	}
	if candle.High < candle.Low || candle.High < candle.Open ||
		candle.High < candle.Close || candle.Low > candle.Open ||
		candle.Low > candle.Close {
		return errors.New("OHLC range is inconsistent")
	}
	return nil
}

func positiveFiniteBacktest(value float64) bool {
	return value > 0 && !math.IsNaN(value) && !math.IsInf(value, 0)
}
