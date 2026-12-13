package strategy

import (
	"testing"
	"time"

	"github.com/Fatih918/crypto-tools/internal/backtest"
	"github.com/Fatih918/crypto-tools/internal/patterns"
)

type fixedStopResolver struct {
	identity ResolverIdentity
	result   ResolvedStop
	err      error
}

func (resolver fixedStopResolver) Identity() ResolverIdentity { return resolver.identity }
func (resolver fixedStopResolver) Resolve(StopResolutionInput) (ResolvedStop, error) {
	return resolver.result, resolver.err
}

func signalFixture() (Definition, patterns.PatternCandidate, backtest.InstrumentScope, backtest.EvaluationRange, backtest.PortfolioCandle, backtest.PortfolioCandle, fixedStopResolver) {
	emitted := time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)
	execution := emitted.Add(time.Hour)
	candidate := patterns.PatternCandidate{
		ID: "candidate-1", DefinitionID: "head-shoulders", DefinitionVersion: 1,
		Points: []patterns.SwingPoint{
			{Type: patterns.SwingHigh, PivotIndex: 2, PivotTime: emitted.Add(-4 * time.Hour), Price: 110, ConfirmedAtIndex: 3, ConfirmedAt: emitted.Add(-3 * time.Hour)},
			{Type: patterns.SwingLow, PivotIndex: 4, PivotTime: emitted.Add(-2 * time.Hour), Price: 95, ConfirmedAtIndex: 5, ConfirmedAt: emitted},
		},
		DetectedAt: emitted, Status: patterns.CandidateConfirmed,
		ResolvedAt:       func() *time.Time { value := emitted.Add(30 * time.Minute); return &value }(),
		ResolutionReason: "strategy confirmation condition satisfied",
	}
	definition := Definition{
		Identity: backtest.StrategyIdentity{ID: "research.reference", Version: 1},
		Name:     "Reference", Hypothesis: "A confirmed structure can produce a testable signal.",
		MarketTypes: []string{"spot"}, Directions: []string{"long"}, Timeframes: []string{"1h"},
		Parameters:         []ParameterDefinition{{Name: "lookback", Type: ParameterInteger, Required: true, Default: []byte("20")}},
		RequiredData:       []DataRequirement{{ID: "ohlcv", Description: "Finalized OHLCV", Finality: "finalized", Quality: "valid"}},
		SignalAvailability: "After final swing confirmation.", EntrySemantics: "Next candle open.",
		StopSemantics: "Exact confirmed swing low.", InvalidationSemantics: "Below structural low.",
		ExitSemantics: "Versioned exit policy.", UnsupportedBehavior: "Reject unsupported scope.",
		ImplementationID: "reference.v1",
	}
	confirmationCandle := backtest.PortfolioCandle{
		InstrumentID: "BTCUSDT", Timeframe: "1h", OpenTime: emitted,
		Open: "98", High: "101", Low: "97", Close: "100", IsFinal: true, QualityStatus: "valid",
	}
	candle := backtest.PortfolioCandle{
		InstrumentID: "BTCUSDT", Timeframe: "1h", OpenTime: execution,
		Open: "100", High: "103", Low: "99", Close: "102", IsFinal: true, QualityStatus: "valid",
	}
	evidence := StopEvidence{SwingType: patterns.SwingLow, PivotIndex: 4, PivotTime: emitted.Add(-2 * time.Hour), ConfirmedAt: emitted, Price: "95"}
	resolver := fixedStopResolver{identity: ResolverIdentity{ID: "confirmed-swing", Version: 1},
		result: ResolvedStop{Resolver: ResolverIdentity{ID: "confirmed-swing", Version: 1}, Price: "95", Evidence: evidence}}
	return definition, candidate, backtest.InstrumentScope{InstrumentID: "BTCUSDT", VenueID: "binance", MarketType: "spot", Timeframe: "1h"},
		backtest.EvaluationRange{Start: emitted.Add(-24 * time.Hour), End: emitted.Add(24 * time.Hour)}, confirmationCandle, candle, resolver
}

func TestBuildSignalUsesConfirmationAndNextCandleOpen(t *testing.T) {
	definition, candidate, scope, evaluationRange, confirmationCandle, candle, resolver := signalFixture()
	signal, err := BuildSignal(definition, candidate, scope, evaluationRange, backtest.OutcomeSideLong, confirmationCandle, candle, resolver)
	if err != nil {
		t.Fatalf("BuildSignal: %v", err)
	}
	if !signal.EmittedAt.Equal(confirmationCandle.OpenTime.Add(time.Hour)) {
		t.Fatal("signal availability does not wait for confirmation candle finality")
	}
	if !signal.EmittedAt.After(*candidate.ResolvedAt) {
		t.Fatal("fixture must distinguish geometric detection from final data availability")
	}
	if !signal.ExecutionAt.Equal(candle.OpenTime) {
		t.Fatal("signal did not use next candle open")
	}
	portfolioSignal, err := signal.ToPortfolioSignal(SignalValidationContext{Definition: definition, Candidate: candidate, Scope: scope, Range: evaluationRange, ConfirmationCandle: confirmationCandle, ExecutionCandle: candle})
	if err != nil {
		t.Fatalf("ToPortfolioSignal: %v", err)
	}
	if !portfolioSignal.ConfirmedAt.Equal(candle.OpenTime) || portfolioSignal.StructuralStop != "95" {
		t.Fatalf("unexpected M13 adapter: %+v", portfolioSignal)
	}
}

func TestSignalRejectsUnconfirmedCandidate(t *testing.T) {
	definition, candidate, scope, evaluationRange, confirmationCandle, candle, resolver := signalFixture()
	candidate.Status = patterns.CandidatePending
	if _, err := BuildSignal(definition, candidate, scope, evaluationRange, backtest.OutcomeSideLong, confirmationCandle, candle, resolver); err == nil {
		t.Fatal("pending candidate accepted")
	}
}

func TestSignalRejectsLookaheadAndScopeMismatches(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*Definition, *patterns.PatternCandidate, *backtest.InstrumentScope, *backtest.PortfolioCandle, *fixedStopResolver)
	}{
		{"emitted after candidate", func(_ *Definition, c *patterns.PatternCandidate, _ *backtest.InstrumentScope, _ *backtest.PortfolioCandle, _ *fixedStopResolver) {
			c.DetectedAt = c.DetectedAt.Add(time.Hour)
		}},
		{"wrong scope", func(_ *Definition, _ *patterns.PatternCandidate, s *backtest.InstrumentScope, _ *backtest.PortfolioCandle, _ *fixedStopResolver) {
			s.InstrumentID = "ETHUSDT"
		}},
		{"wrong execution candle", func(_ *Definition, _ *patterns.PatternCandidate, _ *backtest.InstrumentScope, c *backtest.PortfolioCandle, _ *fixedStopResolver) {
			c.OpenTime = c.OpenTime.Add(time.Hour)
		}},
		{"unfinalized candle", func(_ *Definition, _ *patterns.PatternCandidate, _ *backtest.InstrumentScope, c *backtest.PortfolioCandle, _ *fixedStopResolver) {
			c.IsFinal = false
		}},
		{"wrong market", func(d *Definition, _ *patterns.PatternCandidate, s *backtest.InstrumentScope, _ *backtest.PortfolioCandle, _ *fixedStopResolver) {
			s.MarketType = "perpetual"
			d.MarketTypes = []string{"spot"}
		}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			d, c, s, _, confirmation, k, r := signalFixture()
			test.mutate(&d, &c, &s, &k, &r)
			if _, err := BuildSignal(d, c, s, backtest.EvaluationRange{Start: c.DetectedAt.Add(-24 * time.Hour), End: c.DetectedAt.Add(24 * time.Hour)}, backtest.OutcomeSideLong, confirmation, k, r); err == nil {
				t.Fatal("invalid signal context accepted")
			}
		})
	}
}

func TestSignalRejectsInvalidStopEvidence(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*ResolvedStop)
	}{
		{"wrong swing type", func(s *ResolvedStop) { s.Evidence.SwingType = patterns.SwingHigh }},
		{"future evidence", func(s *ResolvedStop) { s.Evidence.ConfirmedAt = s.Evidence.ConfirmedAt.Add(time.Hour) }},
		{"unrelated pivot", func(s *ResolvedStop) { s.Evidence.PivotIndex = 99 }},
		{"stop differs from evidence", func(s *ResolvedStop) { s.Price = "94" }},
		{"stop above long entry", func(s *ResolvedStop) { s.Price = "101"; s.Evidence.Price = "101" }},
		{"missing resolver version", func(s *ResolvedStop) { s.Resolver.Version = 0 }},
		{"resolver identity mismatch", func(s *ResolvedStop) { s.Resolver.ID = "other-resolver" }},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			d, c, s, r, confirmation, k, resolver := signalFixture()
			test.mutate(&resolver.result)
			if _, err := BuildSignal(d, c, s, r, backtest.OutcomeSideLong, confirmation, k, resolver); err == nil {
				t.Fatal("invalid stop evidence accepted")
			}
		})
	}
}

func TestSignalRejectsNonPositiveOrMalformedStopDecimal(t *testing.T) {
	invalid := []string{"", "0", "0.0", "-1", "abc", "1/2", "1e2", " 95", "95 "}
	for _, value := range invalid {
		t.Run(value, func(t *testing.T) {
			definition, candidate, scope, evaluationRange, confirmationCandle, candle, resolver := signalFixture()
			resolver.result.Price = value
			resolver.result.Evidence.Price = value
			if _, err := BuildSignal(definition, candidate, scope, evaluationRange, backtest.OutcomeSideLong, confirmationCandle, candle, resolver); err == nil {
				t.Fatalf("invalid stop decimal %q accepted", value)
			}
		})
	}
}

func TestSignalRejectsStopOnWrongSideOfEntry(t *testing.T) {
	definition, candidate, scope, evaluationRange, confirmationCandle, candle, resolver := signalFixture()
	candidate.Points[1].Price = 101
	resolver.result.Price = "101"
	resolver.result.Evidence.Price = "101"
	if _, err := BuildSignal(definition, candidate, scope, evaluationRange, backtest.OutcomeSideLong, confirmationCandle, candle, resolver); err == nil {
		t.Fatal("long stop at or above entry was accepted")
	}
}

func TestStopResolverRegistryRequiresExactVersion(t *testing.T) {
	_, _, _, _, _, _, resolver := signalFixture()
	registry := NewStopResolverRegistry()
	if err := registry.Register(resolver); err != nil {
		t.Fatal(err)
	}
	if _, err := registry.Resolve(resolver.identity); err != nil {
		t.Fatalf("resolve exact: %v", err)
	}
	if _, err := registry.Resolve(ResolverIdentity{ID: resolver.identity.ID, Version: 2}); err == nil {
		t.Fatal("unknown resolver version accepted")
	}
	if err := registry.Register(resolver); err == nil {
		t.Fatal("duplicate resolver version accepted")
	}
}
