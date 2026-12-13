package strategy

import (
	"errors"
	"fmt"
	"math"
	"math/big"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Fatih918/crypto-tools/internal/backtest"
	"github.com/Fatih918/crypto-tools/internal/patterns"
)

type ResolverIdentity struct {
	ID      string `json:"id"`
	Version int    `json:"version"`
}

func (identity ResolverIdentity) Validate() error {
	if strings.TrimSpace(identity.ID) == "" {
		return errors.New("stop resolver ID is required")
	}
	if identity.Version <= 0 {
		return errors.New("stop resolver version must be positive")
	}
	return nil
}

type StopEvidence struct {
	SwingType   patterns.SwingType `json:"swing_type"`
	PivotIndex  int                `json:"pivot_index"`
	PivotTime   time.Time          `json:"pivot_time"`
	ConfirmedAt time.Time          `json:"confirmed_at"`
	Price       string             `json:"price"`
}

type ResolvedStop struct {
	Resolver ResolverIdentity `json:"resolver"`
	Price    string           `json:"price"`
	Evidence StopEvidence     `json:"evidence"`
}

// StopResolutionInput is a point-in-time request. Resolvers receive only the
// confirmed candidate, execution timestamp, and entry open—not future candle OHLC.
type StopResolutionInput struct {
	Candidate   patterns.PatternCandidate
	Side        backtest.PatternOutcomeSide
	ExecutionAt time.Time
	EntryPrice  string
}

type StructuralStopResolver interface {
	Identity() ResolverIdentity
	Resolve(StopResolutionInput) (ResolvedStop, error)
}

type StopResolverRegistry struct {
	mu        sync.RWMutex
	resolvers map[string]StructuralStopResolver
}

func NewStopResolverRegistry() *StopResolverRegistry {
	return &StopResolverRegistry{resolvers: make(map[string]StructuralStopResolver)}
}

func (registry *StopResolverRegistry) Register(resolver StructuralStopResolver) error {
	if registry == nil {
		return errors.New("stop resolver registry is not initialized")
	}
	if resolver == nil {
		return errors.New("stop resolver is required")
	}
	identity := resolver.Identity()
	if err := identity.Validate(); err != nil {
		return err
	}
	key := resolverKey(identity)
	registry.mu.Lock()
	defer registry.mu.Unlock()
	if registry.resolvers == nil {
		registry.resolvers = make(map[string]StructuralStopResolver)
	}
	if _, exists := registry.resolvers[key]; exists {
		return fmt.Errorf("stop resolver %s@%d is already registered", identity.ID, identity.Version)
	}
	registry.resolvers[key] = resolver
	return nil
}

func (registry *StopResolverRegistry) Resolve(identity ResolverIdentity) (StructuralStopResolver, error) {
	if registry == nil {
		return nil, errors.New("stop resolver registry is not initialized")
	}
	if err := identity.Validate(); err != nil {
		return nil, err
	}
	registry.mu.RLock()
	resolver, exists := registry.resolvers[resolverKey(identity)]
	registry.mu.RUnlock()
	if !exists {
		return nil, fmt.Errorf("stop resolver %s@%d not found", identity.ID, identity.Version)
	}
	return resolver, nil
}

func resolverKey(identity ResolverIdentity) string {
	return fmt.Sprintf("%s\x00%d", identity.ID, identity.Version)
}

type Signal struct {
	Strategy     backtest.StrategyIdentity   `json:"strategy"`
	CandidateID  string                      `json:"candidate_id"`
	InstrumentID string                      `json:"instrument_id"`
	MarketType   string                      `json:"market_type"`
	Timeframe    string                      `json:"timeframe"`
	Side         backtest.PatternOutcomeSide `json:"side"`
	EmittedAt    time.Time                   `json:"emitted_at"`
	ExecutionAt  time.Time                   `json:"execution_at"`
	Stop         ResolvedStop                `json:"stop"`
}

type SignalValidationContext struct {
	Definition         Definition
	Candidate          patterns.PatternCandidate
	Scope              backtest.InstrumentScope
	Range              backtest.EvaluationRange
	ConfirmationCandle backtest.PortfolioCandle
	ExecutionCandle    backtest.PortfolioCandle
}

var signalTimeframePattern = regexp.MustCompile(`^([1-9][0-9]*)(m|h|d|w)$`)

func timeframeDuration(timeframe string) (time.Duration, error) {
	parts := signalTimeframePattern.FindStringSubmatch(timeframe)
	if len(parts) != 3 {
		return 0, fmt.Errorf("invalid timeframe %q", timeframe)
	}
	value, err := strconv.ParseInt(parts[1], 10, 64)
	if err != nil {
		return 0, fmt.Errorf("invalid timeframe %q", timeframe)
	}
	var unit time.Duration
	switch parts[2] {
	case "m":
		unit = time.Minute
	case "h":
		unit = time.Hour
	case "d":
		unit = 24 * time.Hour
	case "w":
		unit = 7 * 24 * time.Hour
	}
	if value > math.MaxInt64/int64(unit) {
		return 0, errors.New("timeframe duration overflows")
	}
	return time.Duration(value) * unit, nil
}

// BuildSignal binds one confirmed pattern candidate to the exact next candle
// open and a resolver-produced, evidence-backed structural stop.
func BuildSignal(definition Definition, candidate patterns.PatternCandidate, scope backtest.InstrumentScope, evaluationRange backtest.EvaluationRange, side backtest.PatternOutcomeSide, confirmationCandle, candle backtest.PortfolioCandle, resolver StructuralStopResolver) (Signal, error) {
	if err := definition.Validate(); err != nil {
		return Signal{}, fmt.Errorf("strategy definition: %w", err)
	}
	if err := candidate.Validate(); err != nil {
		return Signal{}, fmt.Errorf("pattern candidate: %w", err)
	}
	if candidate.Status != patterns.CandidateConfirmed {
		return Signal{}, errors.New("strategy signal requires a confirmed pattern candidate")
	}
	if err := scope.Validate(); err != nil {
		return Signal{}, fmt.Errorf("manifest scope: %w", err)
	}
	if err := evaluationRange.Validate(); err != nil {
		return Signal{}, fmt.Errorf("manifest range: %w", err)
	}
	if err := confirmationCandle.Validate(); err != nil {
		return Signal{}, fmt.Errorf("confirmation candle: %w", err)
	}
	if err := candle.Validate(); err != nil {
		return Signal{}, fmt.Errorf("execution candle: %w", err)
	}
	if resolver == nil {
		return Signal{}, errors.New("structural stop resolver is required")
	}
	resolverIdentity := resolver.Identity()
	if err := resolverIdentity.Validate(); err != nil {
		return Signal{}, fmt.Errorf("stop resolver identity: %w", err)
	}
	if confirmationCandle.InstrumentID != scope.InstrumentID || confirmationCandle.Timeframe != scope.Timeframe ||
		!confirmationCandle.OpenTime.Equal(candidate.DetectedAt) {
		return Signal{}, errors.New("confirmation candle does not match the candidate and manifest scope")
	}
	resolverCandidate := candidate
	resolverCandidate.Points = append([]patterns.SwingPoint(nil), candidate.Points...)
	input := StopResolutionInput{Candidate: resolverCandidate, Side: side, ExecutionAt: candle.OpenTime, EntryPrice: candle.Open}
	resolved, err := resolver.Resolve(input)
	if err != nil {
		return Signal{}, fmt.Errorf("resolve structural stop: %w", err)
	}
	duration, err := timeframeDuration(scope.Timeframe)
	if err != nil {
		return Signal{}, err
	}
	availableAt := confirmationCandle.OpenTime.Add(duration)
	if candidate.ResolvedAt.After(availableAt) {
		availableAt = *candidate.ResolvedAt
	}
	signal := Signal{
		Strategy: definition.Identity, CandidateID: candidate.ID,
		InstrumentID: scope.InstrumentID, MarketType: scope.MarketType,
		Timeframe: scope.Timeframe, Side: side, EmittedAt: availableAt,
		ExecutionAt: candle.OpenTime, Stop: resolved,
	}
	if resolved.Resolver != resolver.Identity() {
		return Signal{}, errors.New("resolved stop resolver identity does not match the selected resolver")
	}
	if err := signal.Validate(SignalValidationContext{
		Definition: definition, Candidate: candidate, Scope: scope,
		Range: evaluationRange, ConfirmationCandle: confirmationCandle, ExecutionCandle: candle,
	}); err != nil {
		return Signal{}, err
	}
	return signal, nil
}

func (signal Signal) Validate(context SignalValidationContext) error {
	if err := context.Definition.Validate(); err != nil {
		return fmt.Errorf("strategy definition: %w", err)
	}
	if err := context.Candidate.Validate(); err != nil {
		return fmt.Errorf("pattern candidate: %w", err)
	}
	if context.Candidate.Status != patterns.CandidateConfirmed {
		return errors.New("strategy signal requires a confirmed pattern candidate")
	}
	if signal.Strategy != context.Definition.Identity {
		return errors.New("signal strategy identity does not match its definition")
	}
	if signal.CandidateID != context.Candidate.ID {
		return errors.New("signal candidate ID does not match candidate")
	}
	if err := context.Scope.Validate(); err != nil {
		return fmt.Errorf("manifest scope: %w", err)
	}
	if err := context.Range.Validate(); err != nil {
		return fmt.Errorf("manifest range: %w", err)
	}
	if signal.InstrumentID != context.Scope.InstrumentID || signal.MarketType != context.Scope.MarketType ||
		signal.Timeframe != context.Scope.Timeframe {
		return errors.New("signal instrument, market type, or timeframe does not match manifest scope")
	}
	if !contains(context.Definition.MarketTypes, signal.MarketType) ||
		!contains(context.Definition.Directions, string(signal.Side)) ||
		!contains(context.Definition.Timeframes, signal.Timeframe) {
		return errors.New("signal is outside the strategy's supported market, direction, or timeframe")
	}
	if signal.Side != backtest.OutcomeSideLong && signal.Side != backtest.OutcomeSideShort {
		return errors.New("signal side must be long or short")
	}
	if signal.EmittedAt.IsZero() || utcOffset(signal.EmittedAt) != 0 {
		return errors.New("signal emitted_at must be a non-zero UTC timestamp")
	}
	duration, err := timeframeDuration(signal.Timeframe)
	if err != nil {
		return err
	}
	if context.ConfirmationCandle.InstrumentID != signal.InstrumentID ||
		context.ConfirmationCandle.Timeframe != signal.Timeframe ||
		!context.ConfirmationCandle.OpenTime.Equal(context.Candidate.DetectedAt) {
		return errors.New("confirmation candle does not match candidate and signal scope")
	}
	if err := context.ConfirmationCandle.Validate(); err != nil {
		return fmt.Errorf("confirmation candle: %w", err)
	}
	earliestAvailability := context.ConfirmationCandle.OpenTime.Add(duration)
	if context.Candidate.ResolvedAt != nil && context.Candidate.ResolvedAt.After(earliestAvailability) {
		earliestAvailability = *context.Candidate.ResolvedAt
	}
	if !signal.EmittedAt.Equal(earliestAvailability) {
		return errors.New("signal emitted_at must not precede confirmation candle finality and candidate lifecycle confirmation")
	}
	if signal.EmittedAt.Before(context.Candidate.DetectedAt) {
		return errors.New("signal cannot be emitted before the candidate is detected")
	}
	if signal.EmittedAt.Before(context.Range.Start) || !signal.EmittedAt.Before(context.Range.End) {
		return errors.New("signal emission time is outside the manifest range")
	}
	executionDelay := signal.ExecutionAt.Sub(signal.EmittedAt)
	if signal.ExecutionAt.IsZero() || utcOffset(signal.ExecutionAt) != 0 {
		return errors.New("signal execution_at must be a non-zero UTC timestamp")
	}
	if executionDelay < 0 || executionDelay >= duration {
		return errors.New("signal execution_at must be the first candle open at or after signal availability")
	}
	if !signal.ExecutionAt.Before(context.Range.End) {
		return errors.New("signal execution time is outside the manifest range")
	}
	if !context.ExecutionCandle.OpenTime.Equal(signal.ExecutionAt) ||
		context.ExecutionCandle.InstrumentID != signal.InstrumentID ||
		context.ExecutionCandle.Timeframe != signal.Timeframe {
		return errors.New("execution candle does not match signal instrument, timeframe, and execution time")
	}
	if err := context.ExecutionCandle.Validate(); err != nil {
		return fmt.Errorf("execution candle: %w", err)
	}
	if err := validateResolvedStop(signal.Stop, context.Candidate, signal.Side, context.ExecutionCandle); err != nil {
		return fmt.Errorf("structural stop: %w", err)
	}
	return nil
}

var positiveDecimalPattern = regexp.MustCompile(`^(?:[0-9]+(?:\\.[0-9]+)?|\\.[0-9]+)package strategy

import (
	"errors"
	"fmt"
	"math"
	"math/big"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Fatih918/crypto-tools/internal/backtest"
	"github.com/Fatih918/crypto-tools/internal/patterns"
)

type ResolverIdentity struct {
	ID      string `json:"id"`
	Version int    `json:"version"`
}

func (identity ResolverIdentity) Validate() error {
	if strings.TrimSpace(identity.ID) == "" {
		return errors.New("stop resolver ID is required")
	}
	if identity.Version <= 0 {
		return errors.New("stop resolver version must be positive")
	}
	return nil
}

type StopEvidence struct {
	SwingType   patterns.SwingType `json:"swing_type"`
	PivotIndex  int                `json:"pivot_index"`
	PivotTime   time.Time          `json:"pivot_time"`
	ConfirmedAt time.Time          `json:"confirmed_at"`
	Price       string             `json:"price"`
}

type ResolvedStop struct {
	Resolver ResolverIdentity `json:"resolver"`
	Price    string           `json:"price"`
	Evidence StopEvidence     `json:"evidence"`
}

// StopResolutionInput is a point-in-time request. Resolvers receive only the
// confirmed candidate, execution timestamp, and entry open—not future candle OHLC.
type StopResolutionInput struct {
	Candidate   patterns.PatternCandidate
	Side        backtest.PatternOutcomeSide
	ExecutionAt time.Time
	EntryPrice  string
}

type StructuralStopResolver interface {
	Identity() ResolverIdentity
	Resolve(StopResolutionInput) (ResolvedStop, error)
}

type StopResolverRegistry struct {
	mu        sync.RWMutex
	resolvers map[string]StructuralStopResolver
}

func NewStopResolverRegistry() *StopResolverRegistry {
	return &StopResolverRegistry{resolvers: make(map[string]StructuralStopResolver)}
}

func (registry *StopResolverRegistry) Register(resolver StructuralStopResolver) error {
	if registry == nil {
		return errors.New("stop resolver registry is not initialized")
	}
	if resolver == nil {
		return errors.New("stop resolver is required")
	}
	identity := resolver.Identity()
	if err := identity.Validate(); err != nil {
		return err
	}
	key := resolverKey(identity)
	registry.mu.Lock()
	defer registry.mu.Unlock()
	if registry.resolvers == nil {
		registry.resolvers = make(map[string]StructuralStopResolver)
	}
	if _, exists := registry.resolvers[key]; exists {
		return fmt.Errorf("stop resolver %s@%d is already registered", identity.ID, identity.Version)
	}
	registry.resolvers[key] = resolver
	return nil
}

func (registry *StopResolverRegistry) Resolve(identity ResolverIdentity) (StructuralStopResolver, error) {
	if registry == nil {
		return nil, errors.New("stop resolver registry is not initialized")
	}
	if err := identity.Validate(); err != nil {
		return nil, err
	}
	registry.mu.RLock()
	resolver, exists := registry.resolvers[resolverKey(identity)]
	registry.mu.RUnlock()
	if !exists {
		return nil, fmt.Errorf("stop resolver %s@%d not found", identity.ID, identity.Version)
	}
	return resolver, nil
}

func resolverKey(identity ResolverIdentity) string {
	return fmt.Sprintf("%s\x00%d", identity.ID, identity.Version)
}

type Signal struct {
	Strategy     backtest.StrategyIdentity   `json:"strategy"`
	CandidateID  string                      `json:"candidate_id"`
	InstrumentID string                      `json:"instrument_id"`
	MarketType   string                      `json:"market_type"`
	Timeframe    string                      `json:"timeframe"`
	Side         backtest.PatternOutcomeSide `json:"side"`
	EmittedAt    time.Time                   `json:"emitted_at"`
	ExecutionAt  time.Time                   `json:"execution_at"`
	Stop         ResolvedStop                `json:"stop"`
}

type SignalValidationContext struct {
	Definition         Definition
	Candidate          patterns.PatternCandidate
	Scope              backtest.InstrumentScope
	Range              backtest.EvaluationRange
	ConfirmationCandle backtest.PortfolioCandle
	ExecutionCandle    backtest.PortfolioCandle
}

var signalTimeframePattern = regexp.MustCompile(`^([1-9][0-9]*)(m|h|d|w)$`)

func timeframeDuration(timeframe string) (time.Duration, error) {
	parts := signalTimeframePattern.FindStringSubmatch(timeframe)
	if len(parts) != 3 {
		return 0, fmt.Errorf("invalid timeframe %q", timeframe)
	}
	value, err := strconv.ParseInt(parts[1], 10, 64)
	if err != nil {
		return 0, fmt.Errorf("invalid timeframe %q", timeframe)
	}
	var unit time.Duration
	switch parts[2] {
	case "m":
		unit = time.Minute
	case "h":
		unit = time.Hour
	case "d":
		unit = 24 * time.Hour
	case "w":
		unit = 7 * 24 * time.Hour
	}
	if value > math.MaxInt64/int64(unit) {
		return 0, errors.New("timeframe duration overflows")
	}
	return time.Duration(value) * unit, nil
}

// BuildSignal binds one confirmed pattern candidate to the exact next candle
// open and a resolver-produced, evidence-backed structural stop.
func BuildSignal(definition Definition, candidate patterns.PatternCandidate, scope backtest.InstrumentScope, evaluationRange backtest.EvaluationRange, side backtest.PatternOutcomeSide, confirmationCandle, candle backtest.PortfolioCandle, resolver StructuralStopResolver) (Signal, error) {
	if err := definition.Validate(); err != nil {
		return Signal{}, fmt.Errorf("strategy definition: %w", err)
	}
	if err := candidate.Validate(); err != nil {
		return Signal{}, fmt.Errorf("pattern candidate: %w", err)
	}
	if candidate.Status != patterns.CandidateConfirmed {
		return Signal{}, errors.New("strategy signal requires a confirmed pattern candidate")
	}
	if err := scope.Validate(); err != nil {
		return Signal{}, fmt.Errorf("manifest scope: %w", err)
	}
	if err := evaluationRange.Validate(); err != nil {
		return Signal{}, fmt.Errorf("manifest range: %w", err)
	}
	if err := confirmationCandle.Validate(); err != nil {
		return Signal{}, fmt.Errorf("confirmation candle: %w", err)
	}
	if err := candle.Validate(); err != nil {
		return Signal{}, fmt.Errorf("execution candle: %w", err)
	}
	if resolver == nil {
		return Signal{}, errors.New("structural stop resolver is required")
	}
	resolverIdentity := resolver.Identity()
	if err := resolverIdentity.Validate(); err != nil {
		return Signal{}, fmt.Errorf("stop resolver identity: %w", err)
	}
	if confirmationCandle.InstrumentID != scope.InstrumentID || confirmationCandle.Timeframe != scope.Timeframe ||
		!confirmationCandle.OpenTime.Equal(candidate.DetectedAt) {
		return Signal{}, errors.New("confirmation candle does not match the candidate and manifest scope")
	}
	resolverCandidate := candidate
	resolverCandidate.Points = append([]patterns.SwingPoint(nil), candidate.Points...)
	input := StopResolutionInput{Candidate: resolverCandidate, Side: side, ExecutionAt: candle.OpenTime, EntryPrice: candle.Open}
	resolved, err := resolver.Resolve(input)
	if err != nil {
		return Signal{}, fmt.Errorf("resolve structural stop: %w", err)
	}
	duration, err := timeframeDuration(scope.Timeframe)
	if err != nil {
		return Signal{}, err
	}
	availableAt := confirmationCandle.OpenTime.Add(duration)
	if candidate.ResolvedAt.After(availableAt) {
		availableAt = *candidate.ResolvedAt
	}
	signal := Signal{
		Strategy: definition.Identity, CandidateID: candidate.ID,
		InstrumentID: scope.InstrumentID, MarketType: scope.MarketType,
		Timeframe: scope.Timeframe, Side: side, EmittedAt: availableAt,
		ExecutionAt: candle.OpenTime, Stop: resolved,
	}
	if resolved.Resolver != resolver.Identity() {
		return Signal{}, errors.New("resolved stop resolver identity does not match the selected resolver")
	}
	if err := signal.Validate(SignalValidationContext{
		Definition: definition, Candidate: candidate, Scope: scope,
		Range: evaluationRange, ConfirmationCandle: confirmationCandle, ExecutionCandle: candle,
	}); err != nil {
		return Signal{}, err
	}
	return signal, nil
}

func (signal Signal) Validate(context SignalValidationContext) error {
	if err := context.Definition.Validate(); err != nil {
		return fmt.Errorf("strategy definition: %w", err)
	}
	if err := context.Candidate.Validate(); err != nil {
		return fmt.Errorf("pattern candidate: %w", err)
	}
	if context.Candidate.Status != patterns.CandidateConfirmed {
		return errors.New("strategy signal requires a confirmed pattern candidate")
	}
	if signal.Strategy != context.Definition.Identity {
		return errors.New("signal strategy identity does not match its definition")
	}
	if signal.CandidateID != context.Candidate.ID {
		return errors.New("signal candidate ID does not match candidate")
	}
	if err := context.Scope.Validate(); err != nil {
		return fmt.Errorf("manifest scope: %w", err)
	}
	if err := context.Range.Validate(); err != nil {
		return fmt.Errorf("manifest range: %w", err)
	}
	if signal.InstrumentID != context.Scope.InstrumentID || signal.MarketType != context.Scope.MarketType ||
		signal.Timeframe != context.Scope.Timeframe {
		return errors.New("signal instrument, market type, or timeframe does not match manifest scope")
	}
	if !contains(context.Definition.MarketTypes, signal.MarketType) ||
		!contains(context.Definition.Directions, string(signal.Side)) ||
		!contains(context.Definition.Timeframes, signal.Timeframe) {
		return errors.New("signal is outside the strategy's supported market, direction, or timeframe")
	}
	if signal.Side != backtest.OutcomeSideLong && signal.Side != backtest.OutcomeSideShort {
		return errors.New("signal side must be long or short")
	}
	if signal.EmittedAt.IsZero() || utcOffset(signal.EmittedAt) != 0 {
		return errors.New("signal emitted_at must be a non-zero UTC timestamp")
	}
	duration, err := timeframeDuration(signal.Timeframe)
	if err != nil {
		return err
	}
	if context.ConfirmationCandle.InstrumentID != signal.InstrumentID ||
		context.ConfirmationCandle.Timeframe != signal.Timeframe ||
		!context.ConfirmationCandle.OpenTime.Equal(context.Candidate.DetectedAt) {
		return errors.New("confirmation candle does not match candidate and signal scope")
	}
	if err := context.ConfirmationCandle.Validate(); err != nil {
		return fmt.Errorf("confirmation candle: %w", err)
	}
	earliestAvailability := context.ConfirmationCandle.OpenTime.Add(duration)
	if context.Candidate.ResolvedAt != nil && context.Candidate.ResolvedAt.After(earliestAvailability) {
		earliestAvailability = *context.Candidate.ResolvedAt
	}
	if !signal.EmittedAt.Equal(earliestAvailability) {
		return errors.New("signal emitted_at must not precede confirmation candle finality and candidate lifecycle confirmation")
	}
	if signal.EmittedAt.Before(context.Candidate.DetectedAt) {
		return errors.New("signal cannot be emitted before the candidate is detected")
	}
	if signal.EmittedAt.Before(context.Range.Start) || !signal.EmittedAt.Before(context.Range.End) {
		return errors.New("signal emission time is outside the manifest range")
	}
	executionDelay := signal.ExecutionAt.Sub(signal.EmittedAt)
	if signal.ExecutionAt.IsZero() || utcOffset(signal.ExecutionAt) != 0 {
		return errors.New("signal execution_at must be a non-zero UTC timestamp")
	}
	if executionDelay < 0 || executionDelay >= duration {
		return errors.New("signal execution_at must be the first candle open at or after signal availability")
	}
	if !signal.ExecutionAt.Before(context.Range.End) {
		return errors.New("signal execution time is outside the manifest range")
	}
	if !context.ExecutionCandle.OpenTime.Equal(signal.ExecutionAt) ||
		context.ExecutionCandle.InstrumentID != signal.InstrumentID ||
		context.ExecutionCandle.Timeframe != signal.Timeframe {
		return errors.New("execution candle does not match signal instrument, timeframe, and execution time")
	}
	if err := context.ExecutionCandle.Validate(); err != nil {
		return fmt.Errorf("execution candle: %w", err)
	}
	if err := validateResolvedStop(signal.Stop, context.Candidate, signal.Side, context.ExecutionCandle); err != nil {
		return fmt.Errorf("structural stop: %w", err)
	}
	return nil
}

)

// validatePositiveDecimal accepts a plain, positive base-10 decimal. Rational
// fractions, exponent notation, signs, whitespace, zero, and negatives are rejected.
func validatePositiveDecimal(name, value string) error {
	if !positiveDecimalPattern.MatchString(value) {
		return fmt.Errorf("%s must be a positive base-10 decimal", name)
	}
	parsed, ok := new(big.Rat).SetString(value)
	if !ok || parsed.Sign() <= 0 {
		return fmt.Errorf("%s must be greater than zero", name)
	}
	return nil
}

func validateResolvedStop(stop ResolvedStop, candidate patterns.PatternCandidate, side backtest.PatternOutcomeSide, executionCandle backtest.PortfolioCandle) error {
	if err := stop.Resolver.Validate(); err != nil {
		return err
	}
	if err := validatePositiveDecimal("resolved stop price", stop.Price); err != nil {
		return err
	}
	evidence := stop.Evidence
	expectedType := patterns.SwingLow
	if side == backtest.OutcomeSideShort {
		expectedType = patterns.SwingHigh
	} else if side != backtest.OutcomeSideLong {
		return errors.New("unsupported signal direction")
	}
	if evidence.SwingType != expectedType {
		return errors.New("stop evidence swing type is inconsistent with signal direction")
	}
	if evidence.PivotIndex < 0 || evidence.PivotTime.IsZero() || evidence.ConfirmedAt.IsZero() {
		return errors.New("stop evidence must identify a confirmed swing point")
	}
	if utcOffset(evidence.PivotTime) != 0 || utcOffset(evidence.ConfirmedAt) != 0 {
		return errors.New("stop evidence timestamps must be UTC")
	}
	if evidence.ConfirmedAt.After(candidate.DetectedAt) {
		return errors.New("stop evidence was not available when the signal was emitted")
	}
	found := false
	for _, point := range candidate.Points {
		if point.PivotIndex == evidence.PivotIndex && point.Type == evidence.SwingType &&
			point.PivotTime.Equal(evidence.PivotTime) && point.ConfirmedAt.Equal(evidence.ConfirmedAt) &&
			strconv.FormatFloat(point.Price, 'f', -1, 64) == evidence.Price {
			found = true
			break
		}
	}
	if !found {
		return errors.New("stop evidence does not reference an exact swing point in the candidate")
	}
	if stop.Price != evidence.Price {
		return errors.New("resolved structural stop must equal its cited swing price")
	}
	entry, ok := new(big.Rat).SetString(executionCandle.Open)
	if !ok {
		return errors.New("execution entry price is invalid")
	}
	price, ok := new(big.Rat).SetString(stop.Price)
	if !ok {
		return errors.New("resolved stop price is invalid")
	}
	if side == backtest.OutcomeSideLong && price.Cmp(entry) >= 0 {
		return errors.New("long structural stop must be below next-candle entry")
	}
	if side == backtest.OutcomeSideShort && price.Cmp(entry) <= 0 {
		return errors.New("short structural stop must be above next-candle entry")
	}
	return nil
}

func contains(values []string, target string) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}

// ToPortfolioSignal adapts a validated strategy signal to M13's simulator
// contract, whose ConfirmedAt field represents the next-open execution event.
func (signal Signal) ToPortfolioSignal(context SignalValidationContext) (backtest.PortfolioSignal, error) {
	if err := signal.Validate(context); err != nil {
		return backtest.PortfolioSignal{}, err
	}
	return backtest.PortfolioSignal{
		CandidateID: signal.CandidateID, InstrumentID: signal.InstrumentID,
		Timeframe: signal.Timeframe, Side: signal.Side,
		ConfirmedAt: signal.ExecutionAt, StructuralStop: signal.Stop.Price,
	}, nil
}

func utcOffset(value time.Time) int { _, offset := value.Zone(); return offset }
