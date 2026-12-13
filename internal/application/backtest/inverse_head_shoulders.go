package backtest

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"math/big"
	"sort"
	"strconv"
	"time"

	domain "github.com/Fatih918/crypto-tools/internal/backtest"
	"github.com/Fatih918/crypto-tools/internal/marketdata"
	"github.com/Fatih918/crypto-tools/internal/patterns"
	strategy "github.com/Fatih918/crypto-tools/internal/strategy"
)

const (
	InverseHeadShouldersStrategyID      = "cip.pattern.inverse-head-shoulders"
	InverseHeadShouldersStrategyVersion = 1
	InverseHeadShouldersImplementation  = "inverse-head-shoulders.v1"
	InverseHeadShouldersStopResolverID  = "inverse-head-shoulders-right-shoulder"
	InverseHeadShouldersStopVersion     = 1
	InverseHeadShouldersLeftBars        = 2
	InverseHeadShouldersRightBars       = 2
	InverseHeadShouldersMaxWaitBars     = 20
)

var ErrInverseHeadShouldersParameters = errors.New("invalid inverse head-and-shoulders strategy parameters")

// InverseHeadShouldersV1Definition returns the immutable executable contract.
// Swing windows are fixed at 2/2 for v1; geometry constants are part of the
// implementation version and are deliberately not optimizer parameters.
func InverseHeadShouldersV1Definition() strategy.Definition {
	two := float64(2)
	return strategy.Definition{
		Identity:    domain.StrategyIdentity{ID: InverseHeadShouldersStrategyID, Version: InverseHeadShouldersStrategyVersion},
		Name:        "Inverse Head-and-Shoulders v1",
		Hypothesis:  "A confirmed inverse head-and-shoulders structure followed by a finalized close above its interpolated neckline defines a testable spot-long breakout event.",
		MarketTypes: []string{"spot"},
		Directions:  []string{"long"},
		Timeframes:  []string{"1h"},
		Parameters: []strategy.ParameterDefinition{
			{Name: "left_bars", Type: strategy.ParameterInteger, Required: true, Default: json.RawMessage("2"), Minimum: &two, Maximum: &two},
			{Name: "right_bars", Type: strategy.ParameterInteger, Required: true, Default: json.RawMessage("2"), Minimum: &two, Maximum: &two},
		},
		RequiredData: []strategy.DataRequirement{
			{ID: "ohlc", Description: "Contiguous finalized spot 1h OHLC candles", Finality: "final", Quality: "valid"},
		},
		SignalAvailability:    "At the finalized breakout candle close, after fifth-swing confirmation and lifecycle resolution.",
		EntrySemantics:        "First candle open immediately following the breakout candle; no same-candle execution.",
		StopSemantics:         "Exact low of the confirmed right-shoulder swing, resolved by inverse-head-shoulders-right-shoulder@1.",
		InvalidationSemantics: "A finalized post-confirmation candle whose low is at or below the head low invalidates before breakout evaluation.",
		ExitSemantics:         "Delegate structural stop, fixed 2R target, stop-first ambiguity, fills, costs, sizing, and accounting to M13.",
		UnsupportedBehavior:   "Reject non-spot markets, non-1h timeframes, shorts, invalid data, and any parameter values other than the fixed 2/2 swing window.",
		ImplementationID:      InverseHeadShouldersImplementation,
	}
}

func inverseHeadShouldersPatternDefinition() patterns.PatternDefinition {
	maxBars := 20
	return patterns.PatternDefinition{
		ID:      InverseHeadShouldersStrategyID,
		Version: InverseHeadShouldersStrategyVersion,
		SwingTypes: []patterns.SwingType{
			patterns.SwingLow, patterns.SwingHigh, patterns.SwingLow, patterns.SwingHigh, patterns.SwingLow,
		},
		Legs: []patterns.PatternLegConstraint{
			{MinBars: 2, MaxBars: &maxBars, MinAbsPercentChange: 1},
			{MinBars: 2, MaxBars: &maxBars, MinAbsPercentChange: 1},
			{MinBars: 2, MaxBars: &maxBars, MinAbsPercentChange: 1},
			{MinBars: 2, MaxBars: &maxBars, MinAbsPercentChange: 1},
		},
		Relations: []patterns.PatternPriceRelation{
			{ReferencePoint: 0, TargetPoint: 4, MinPercentDifference: -2, MaxPercentDifference: 2},
			{ReferencePoint: 0, TargetPoint: 2, MinPercentDifference: -20, MaxPercentDifference: -1},
			{ReferencePoint: 4, TargetPoint: 2, MinPercentDifference: -20, MaxPercentDifference: -1},
		},
	}
}

type InverseHeadShouldersV1Executor struct{}

func NewInverseHeadShouldersV1Executor() *InverseHeadShouldersV1Executor {
	return &InverseHeadShouldersV1Executor{}
}

func (*InverseHeadShouldersV1Executor) Identity() domain.StrategyIdentity {
	return domain.StrategyIdentity{ID: InverseHeadShouldersStrategyID, Version: InverseHeadShouldersStrategyVersion}
}

type inverseHeadShouldersStopResolver struct{}

func (inverseHeadShouldersStopResolver) Identity() strategy.ResolverIdentity {
	return strategy.ResolverIdentity{ID: InverseHeadShouldersStopResolverID, Version: InverseHeadShouldersStopVersion}
}

func (resolver inverseHeadShouldersStopResolver) Resolve(input strategy.StopResolutionInput) (strategy.ResolvedStop, error) {
	if len(input.Candidate.Points) != 5 {
		return strategy.ResolvedStop{}, errors.New("inverse head-and-shoulders stop requires exactly five swing points")
	}
	if input.Side != domain.OutcomeSideLong {
		return strategy.ResolvedStop{}, errors.New("inverse head-and-shoulders v1 supports long signals only")
	}
	point := input.Candidate.Points[4]
	if point.Type != patterns.SwingLow {
		return strategy.ResolvedStop{}, errors.New("right shoulder must be a confirmed swing low")
	}
	price := strconv.FormatFloat(point.Price, 'f', -1, 64)
	return strategy.ResolvedStop{
		Resolver: resolver.Identity(),
		Price:    price,
		Evidence: strategy.StopEvidence{
			SwingType:   point.Type,
			PivotIndex:  point.PivotIndex,
			PivotTime:   point.PivotTime,
			ConfirmedAt: point.ConfirmedAt,
			Price:       price,
		},
	}, nil
}

type inverseHeadShouldersSignal struct {
	instrumentID string
	timeframe    string
	emittedAt    time.Time
	candidateID  string
	signal       domain.PortfolioSignal
}

// Execute evaluates each declared scope independently and returns deterministic
// M13 portfolio signals. The dataset resolver has already bounded and
// fingerprinted the input; this executor makes only bounded per-scope copies.
func (executor *InverseHeadShouldersV1Executor) Execute(ctx context.Context, input StrategyExecutionInput) ([]domain.PortfolioSignal, error) {
	if executor == nil {
		return nil, errors.New("inverse head-and-shoulders executor is nil")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if input.Manifest.Input.Strategy.Identity != executor.Identity() {
		return nil, errors.New("manifest strategy identity does not match inverse head-and-shoulders v1")
	}
	if input.Manifest.Input.Strategy.ImplementationID != InverseHeadShouldersImplementation {
		return nil, errors.New("manifest strategy implementation ID does not match inverse head-and-shoulders v1")
	}
	definition := InverseHeadShouldersV1Definition()
	if err := definition.Validate(); err != nil {
		return nil, fmt.Errorf("validate inverse head-and-shoulders definition: %w", err)
	}
	normalized, _, err := definition.NormalizeParameters(input.Manifest.Input.Strategy.Parameters)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInverseHeadShouldersParameters, err)
	}
	var parameters struct {
		LeftBars  int `json:"left_bars"`
		RightBars int `json:"right_bars"`
	}
	if err := json.Unmarshal(normalized, &parameters); err != nil {
		return nil, fmt.Errorf("decode normalized swing parameters: %w", err)
	}
	if parameters.LeftBars != InverseHeadShouldersLeftBars || parameters.RightBars != InverseHeadShouldersRightBars {
		return nil, ErrInverseHeadShouldersParameters
	}

	scopes := append([]domain.InstrumentScope(nil), input.Manifest.Input.Scopes...)
	sort.Slice(scopes, func(i, j int) bool {
		if scopes[i].InstrumentID != scopes[j].InstrumentID {
			return scopes[i].InstrumentID < scopes[j].InstrumentID
		}
		return scopes[i].Timeframe < scopes[j].Timeframe
	})
	results := make([]inverseHeadShouldersSignal, 0)
	for _, scope := range scopes {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if scope.MarketType != "spot" || scope.Timeframe != "1h" {
			return nil, fmt.Errorf("inverse head-and-shoulders v1 does not support market=%q timeframe=%q", scope.MarketType, scope.Timeframe)
		}
		scopeCandles := make([]marketdata.Candle, 0)
		for _, candle := range input.Candles {
			if candle.InstrumentID == scope.InstrumentID && candle.Timeframe == scope.Timeframe {
				scopeCandles = append(scopeCandles, candle)
			}
		}
		if len(scopeCandles) == 0 {
			return nil, fmt.Errorf("no candles found for strategy scope %s/%s", scope.InstrumentID, scope.Timeframe)
		}
		scopeResults, err := executor.executeScope(ctx, definition, scope, input.Manifest.Input.Range, scopeCandles)
		if err != nil {
			return nil, fmt.Errorf("execute inverse head-and-shoulders for %s/%s: %w", scope.InstrumentID, scope.Timeframe, err)
		}
		results = append(results, scopeResults...)
	}

	sort.Slice(results, func(i, j int) bool {
		if results[i].instrumentID != results[j].instrumentID {
			return results[i].instrumentID < results[j].instrumentID
		}
		if results[i].timeframe != results[j].timeframe {
			return results[i].timeframe < results[j].timeframe
		}
		if !results[i].emittedAt.Equal(results[j].emittedAt) {
			return results[i].emittedAt.Before(results[j].emittedAt)
		}
		return results[i].candidateID < results[j].candidateID
	})
	signals := make([]domain.PortfolioSignal, len(results))
	for i := range results {
		signals[i] = results[i].signal
	}
	return signals, nil
}

func (executor *InverseHeadShouldersV1Executor) executeScope(
	ctx context.Context,
	definition strategy.Definition,
	scope domain.InstrumentScope,
	evaluationRange domain.EvaluationRange,
	source []marketdata.Candle,
) ([]inverseHeadShouldersSignal, error) {
	patternCandles := make([]patterns.Candle, len(source))
	portfolioCandles := make([]domain.PortfolioCandle, len(source))
	for i, candle := range source {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		open, err := parsePositiveFloat("open", candle.Open)
		if err != nil {
			return nil, fmt.Errorf("candle %d: %w", i, err)
		}
		high, err := parsePositiveFloat("high", candle.High)
		if err != nil {
			return nil, fmt.Errorf("candle %d: %w", i, err)
		}
		low, err := parsePositiveFloat("low", candle.Low)
		if err != nil {
			return nil, fmt.Errorf("candle %d: %w", i, err)
		}
		closePrice, err := parsePositiveFloat("close", candle.Close)
		if err != nil {
			return nil, fmt.Errorf("candle %d: %w", i, err)
		}
		patternCandles[i] = patterns.Candle{
			OpenTime: candle.OpenTime.UTC(), Open: open, High: high, Low: low, Close: closePrice,
			IsFinal: candle.IsFinal, QualityStatus: candle.QualityStatus,
		}
		portfolioCandles[i] = toPortfolioCandle(candle)
	}
	points, err := patterns.ExtractSwingPoints(patternCandles, time.Hour, InverseHeadShouldersLeftBars, InverseHeadShouldersRightBars)
	if err != nil {
		return nil, fmt.Errorf("extract confirmed swing points: %w", err)
	}
	points, err = patterns.NormalizeSwingPoints(points)
	if err != nil {
		return nil, fmt.Errorf("normalize swing points: %w", err)
	}
	matches, err := patterns.FindPatternMatches(inverseHeadShouldersPatternDefinition(), points)
	if err != nil {
		return nil, fmt.Errorf("find inverse head-and-shoulders matches: %w", err)
	}

	output := make([]inverseHeadShouldersSignal, 0)
	resolver := inverseHeadShouldersStopResolver{}
	for _, match := range matches {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		candidateID := inverseHeadShouldersCandidateID(scope, match.Points)
		candidate, err := patterns.NewPatternCandidate(candidateID, inverseHeadShouldersPatternDefinition(), match.Points)
		if err != nil {
			return nil, fmt.Errorf("create matched candidate: %w", err)
		}
		confirmationIndex := match.Points[len(match.Points)-1].ConfirmedAtIndex
		if confirmationIndex < 0 || confirmationIndex >= len(patternCandles) ||
			!patternCandles[confirmationIndex].OpenTime.Equal(candidate.DetectedAt) {
			return nil, errors.New("fifth swing confirmation candle is missing from the immutable dataset")
		}

		headPrice := decimalRat(strconv.FormatFloat(match.Points[2].Price, 'f', -1, 64))
		n1 := decimalRat(strconv.FormatFloat(match.Points[1].Price, 'f', -1, 64))
		n2 := decimalRat(strconv.FormatFloat(match.Points[3].Price, 'f', -1, 64))
		denominator := match.Points[3].PivotIndex - match.Points[1].PivotIndex
		if denominator <= 0 {
			return nil, errors.New("neckline pivot indexes must be strictly increasing")
		}

		breakoutIndex := -1
		invalidated := false
		lastIndex := confirmationIndex + InverseHeadShouldersMaxWaitBars
		if lastIndex >= len(source) {
			lastIndex = len(source) - 1
		}
		for index := confirmationIndex + 1; index <= lastIndex; index++ {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			candle := source[index]
			low := decimalRat(candle.Low)
			if low.Cmp(headPrice) <= 0 {
				invalidated = true
				_, err := patterns.TransitionPatternCandidate(candidate, patterns.CandidateInvalidated, candle.CloseTime.UTC(), "finalized candle low reached or crossed the head low")
				if err != nil {
					return nil, fmt.Errorf("invalidate candidate: %w", err)
				}
				break
			}
			neckline, err := interpolatedNeckline(n1, n2, index-match.Points[1].PivotIndex, denominator)
			if err != nil {
				return nil, err
			}
			closeValue := decimalRat(candle.Close)
			if closeValue.Cmp(neckline) > 0 {
				breakoutIndex = index
				break
			}
		}
		if invalidated || breakoutIndex < 0 {
			continue
		}
		executionIndex := breakoutIndex + 1
		if executionIndex >= len(source) {
			continue
		}
		breakout := source[breakoutIndex]
		execution := source[executionIndex]
		if !execution.OpenTime.Equal(breakout.OpenTime.Add(time.Hour)) ||
			!execution.IsFinal || execution.QualityStatus != "valid" {
			continue
		}
		stop := decimalRat(strconv.FormatFloat(match.Points[4].Price, 'f', -1, 64))
		entry := decimalRat(execution.Open)
		if entry.Cmp(stop) <= 0 {
			continue
		}

		resolved, err := patterns.TransitionPatternCandidate(candidate, patterns.CandidateConfirmed, breakout.CloseTime.UTC(), "finalized close strictly exceeded the interpolated neckline")
		if err != nil {
			return nil, fmt.Errorf("confirm breakout candidate: %w", err)
		}
		_ = resolved
		signal, err := strategy.BuildSignal(
			definition, resolved, scope, evaluationRange, domain.OutcomeSideLong,
			portfolioCandles[confirmationIndex], portfolioCandles[executionIndex], resolver,
		)
		if err != nil {
			return nil, fmt.Errorf("build validated next-open signal: %w", err)
		}
		portfolioSignal, err := signal.ToPortfolioSignal(strategy.SignalValidationContext{
			Definition: definition, Candidate: resolved, Scope: scope, Range: evaluationRange,
			ConfirmationCandle: portfolioCandles[confirmationIndex], ExecutionCandle: portfolioCandles[executionIndex],
		})
		if err != nil {
			return nil, fmt.Errorf("adapt validated strategy signal: %w", err)
		}
		featureStartIndex := match.Points[0].PivotIndex - InverseHeadShouldersLeftBars
		if featureStartIndex < 0 {
			return nil, errors.New("first swing lacks its required left-side feature context")
		}
		portfolioSignal.FeatureRangeStart = source[featureStartIndex].OpenTime.UTC()
		portfolioSignal.FeatureRangeEnd = breakout.CloseTime.UTC()
		portfolioSignal.AvailableAt = breakout.CloseTime.UTC()
		if err := portfolioSignal.Validate(); err != nil {
			return nil, fmt.Errorf("validate signal feature provenance: %w", err)
		}
		output = append(output, inverseHeadShouldersSignal{
			instrumentID: scope.InstrumentID, timeframe: scope.Timeframe,
			emittedAt: signal.EmittedAt, candidateID: candidate.ID, signal: portfolioSignal,
		})
	}
	return output, nil
}

func inverseHeadShouldersCandidateID(scope domain.InstrumentScope, points []patterns.SwingPoint) string {
	value := fmt.Sprintf("%s\x00%s\x00%s\x00%d", InverseHeadShouldersStrategyID, scope.InstrumentID, scope.Timeframe, InverseHeadShouldersStrategyVersion)
	for _, point := range points {
		value += fmt.Sprintf("\x00%s\x00%d\x00%s\x00%.17g", point.Type, point.PivotIndex, point.PivotTime.UTC().Format(time.RFC3339Nano), point.Price)
	}
	sum := sha256.Sum256([]byte(value))
	return "ihs-" + hex.EncodeToString(sum[:16])
}

func interpolatedNeckline(n1, n2 *big.Rat, offset, denominator int) (*big.Rat, error) {
	if denominator <= 0 {
		return nil, errors.New("neckline denominator must be positive")
	}
	delta := new(big.Rat).Sub(n2, n1)
	fraction := new(big.Rat).SetFrac(big.NewInt(int64(offset)), big.NewInt(int64(denominator)))
	return new(big.Rat).Add(n1, new(big.Rat).Mul(delta, fraction)), nil
}

func decimalRat(value string) *big.Rat {
	result, ok := new(big.Rat).SetString(value)
	if !ok {
		return new(big.Rat)
	}
	return result
}

func parsePositiveFloat(name, value string) (float64, error) {
	parsed, err := strconv.ParseFloat(value, 64)
	if err != nil || math.IsNaN(parsed) || math.IsInf(parsed, 0) || parsed <= 0 {
		return 0, fmt.Errorf("%s must be a finite positive decimal", name)
	}
	return parsed, nil
}

func toPortfolioCandle(candle marketdata.Candle) domain.PortfolioCandle {
	return domain.PortfolioCandle{
		InstrumentID: candle.InstrumentID, Timeframe: candle.Timeframe,
		OpenTime: candle.OpenTime.UTC(), Open: candle.Open, High: candle.High,
		Low: candle.Low, Close: candle.Close, IsFinal: candle.IsFinal,
		QualityStatus: candle.QualityStatus,
	}
}
