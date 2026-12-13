package experiment

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Fatih918/crypto-tools/internal/backtest"
	"github.com/Fatih918/crypto-tools/internal/strategy"
)

func experimentDefinition() strategy.Definition {
	minimum, maximum := 1.0, 10.0
	return strategy.Definition{
		Identity: backtest.StrategyIdentity{ID: "cip.test.grid", Version: 1},
		Name:     "Test Grid Strategy", Hypothesis: "A test-only deterministic hypothesis.",
		MarketTypes: []string{"spot"}, Directions: []string{"long"}, Timeframes: []string{"1h"},
		Parameters: []strategy.ParameterDefinition{
			{Name: "window", Type: strategy.ParameterInteger, Required: true, Minimum: &minimum, Maximum: &maximum},
			{Name: "threshold", Type: strategy.ParameterNumber, Required: true},
			{Name: "enabled", Type: strategy.ParameterBoolean, Default: json.RawMessage("true")},
		},
		RequiredData:       []strategy.DataRequirement{{ID: "ohlcv", Description: "Finalized OHLCV", Finality: "finalized", Quality: "trusted"}},
		SignalAvailability: "After confirmation.", EntrySemantics: "Next open.",
		StopSemantics: "Structural.", InvalidationSemantics: "Structure invalidation.",
		ExitSemantics: "Fixed risk multiple.", UnsupportedBehavior: "Reject unsupported inputs.",
		ImplementationID: "cip.test.grid.v1",
	}
}

func experimentInput() backtest.BacktestReproducibilityInput {
	return backtest.BacktestReproducibilityInput{
		Strategy: backtest.StrategyConfiguration{
			Identity:         backtest.StrategyIdentity{ID: "cip.test.grid", Version: 1},
			ImplementationID: "cip.test.grid.v1",
			Parameters:       json.RawMessage(`{}`),
		},
		Dataset:        backtest.DatasetIdentity{ID: "dataset-1", ProviderID: "binance", Fingerprint: backtest.FingerprintDataset([]byte("fixed-candles"))},
		Scopes:         []backtest.InstrumentScope{{InstrumentID: "BTCUSDT", VenueID: "binance", MarketType: "spot", Timeframe: "1h"}},
		Range:          backtest.EvaluationRange{Start: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), End: time.Date(2026, 2, 1, 0, 0, 0, 0, time.UTC)},
		UniversePolicy: "fixed-universe-v1",
		Execution:      backtest.ExecutionPolicy{ /* populated below by the test helper */ },
		Portfolio:      backtest.PortfolioConfig{},
		TradingCosts:   backtest.TradingCostPolicy{},
		CarryCosts:     backtest.CarryCostPolicy{},
		EngineVersion:  backtest.BacktestEngineVersionV1,
		Performance:    backtest.PerformancePolicy{},
	}
}

func validExperimentInput(t *testing.T) backtest.BacktestReproducibilityInput {
	t.Helper()
	input := experimentInput()
	// Reuse the M13 canonical defaults so the test stays aligned with the
	// production contract instead of inventing execution assumptions.
	input.Execution = backtest.DefaultExecutionPolicy()
	input.Portfolio = backtest.PortfolioConfig{
		QuoteCurrency: "USDT", InitialCash: "10000", AllowShort: false, MaxOpenPositions: 1,
		Sizing: backtest.PositionSizingPolicy{
			Method: "fixed_risk", RiskBudgetBPS: 100, MaxNotionalBPS: 10000,
			QuantityStep: "0.000001", MinimumQuantity: "0.000001",
		},
	}
	input.TradingCosts = backtest.DefaultTradingCostPolicy()
	input.CarryCosts = backtest.DefaultCarryCostPolicy()
	input.Performance = backtest.DefaultPerformancePolicy()
	return input
}

func validGrid() []ParameterGridDimension {
	return []ParameterGridDimension{
		{Name: "threshold", Values: []json.RawMessage{json.RawMessage("1.0"), json.RawMessage("2.0")}},
		{Name: "window", Values: []json.RawMessage{json.RawMessage("3"), json.RawMessage("5")}},
	}
}

func TestBuildPlanEnumeratesDeterministicallyAndNormalizesParameters(t *testing.T) {
	input := validExperimentInput(t)
	first, err := BuildPlan(experimentDefinition(), input, validGrid(), 100, DefaultResourceLimits())
	if err != nil {
		t.Fatalf("build plan: %v", err)
	}
	reordered := validGrid()
	reordered[0], reordered[1] = reordered[1], reordered[0]
	second, err := BuildPlan(experimentDefinition(), input, reordered, 100, DefaultResourceLimits())
	if err != nil {
		t.Fatalf("build reordered plan: %v", err)
	}
	if first.Fingerprint != second.Fingerprint {
		t.Fatalf("grid dimension order changed fingerprint: %s != %s", first.Fingerprint, second.Fingerprint)
	}
	if first.TrialCount != 4 || len(first.Trials) != 4 {
		t.Fatalf("expected four trials, got count=%d rows=%d", first.TrialCount, len(first.Trials))
	}
	if first.Trials[0].Ordinal != 0 || first.Trials[0].ID == "" || first.Trials[0].ParameterFingerprint == "" || first.Trials[0].BacktestInputFingerprint == "" {
		t.Fatalf("trial identity/provenance incomplete: %+v", first.Trials[0])
	}
	for i := range first.Trials {
		if first.Trials[i].ID != second.Trials[i].ID || string(first.Trials[i].Parameters) != string(second.Trials[i].Parameters) {
			t.Fatalf("trial %d differs across equivalent grid dimension order", i)
		}
	}
}

func TestBuildPlanPreservesDeclaredValueOrder(t *testing.T) {
	input := validExperimentInput(t)
	grid := []ParameterGridDimension{
		{Name: "window", Values: []json.RawMessage{json.RawMessage("5"), json.RawMessage("3")}},
		{Name: "threshold", Values: []json.RawMessage{json.RawMessage("1.0")}},
	}
	plan, err := BuildPlan(experimentDefinition(), input, grid, 100, DefaultResourceLimits())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(plan.Trials[0].Parameters), `"window":5`) {
		t.Fatalf("declared first value was not enumerated first: %s", plan.Trials[0].Parameters)
	}
}

func TestBuildPlanRejectsInvalidAndDuplicateGridValues(t *testing.T) {
	tests := []struct {
		name string
		grid []ParameterGridDimension
	}{
		{"unknown parameter", []ParameterGridDimension{{Name: "unknown", Values: []json.RawMessage{json.RawMessage("1")}}}},
		{"empty values", []ParameterGridDimension{{Name: "window"}}},
		{"invalid JSON", []ParameterGridDimension{{Name: "window", Values: []json.RawMessage{json.RawMessage("{")}}}},
		{"duplicate dimension", []ParameterGridDimension{{Name: "window", Values: []json.RawMessage{json.RawMessage("2")}}, {Name: "window", Values: []json.RawMessage{json.RawMessage("3")}}}},
		{"duplicate normalized configuration", []ParameterGridDimension{{Name: "window", Values: []json.RawMessage{json.RawMessage("3"), json.RawMessage("3")}}, {Name: "threshold", Values: []json.RawMessage{json.RawMessage("1.0")}}}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, err := BuildPlan(experimentDefinition(), validExperimentInput(t), test.grid, 100, DefaultResourceLimits())
			if err == nil {
				t.Fatal("expected grid validation error")
			}
		})
	}
}

func TestBuildPlanRejectsMissingRequiredBaseParameter(t *testing.T) {
	grid := []ParameterGridDimension{{Name: "window", Values: []json.RawMessage{json.RawMessage("3")}}}
	_, err := BuildPlan(experimentDefinition(), validExperimentInput(t), grid, 100, DefaultResourceLimits())
	if err == nil {
		t.Fatal("missing required threshold was accepted")
	}
}

func TestBuildPlanRejectsStrategyOrImplementationMismatch(t *testing.T) {
	input := validExperimentInput(t)
	input.Strategy.ImplementationID = "other.v1"
	_, err := BuildPlan(experimentDefinition(), input, validGrid(), 100, DefaultResourceLimits())
	if err == nil {
		t.Fatal("implementation mismatch accepted")
	}
}

func TestBuildPlanRejectsCombinationAndDatasetBudgetsBeforeEnumeration(t *testing.T) {
	limits := DefaultResourceLimits()
	limits.MaxTrials = 3
	_, err := BuildPlan(experimentDefinition(), validExperimentInput(t), validGrid(), 100, limits)
	if !errors.Is(err, ErrExperimentTooLarge) {
		t.Fatalf("expected trial bound error, got %v", err)
	}
	limits = DefaultResourceLimits()
	limits.MaxTotalCandles = 399
	_, err = BuildPlan(experimentDefinition(), validExperimentInput(t), validGrid(), 100, limits)
	if !errors.Is(err, ErrExperimentTooLarge) {
		t.Fatalf("expected aggregate candle bound error, got %v", err)
	}
}

func TestBuildPlanFingerprintBindsImmutableInputsAndLimits(t *testing.T) {
	input := validExperimentInput(t)
	planA, err := BuildPlan(experimentDefinition(), input, validGrid(), 100, DefaultResourceLimits())
	if err != nil {
		t.Fatal(err)
	}
	input.Execution.ID = "ohlcv-next-open-test"
	planB, err := BuildPlan(experimentDefinition(), input, validGrid(), 100, DefaultResourceLimits())
	if err != nil {
		t.Fatal(err)
	}
	if planA.Fingerprint == planB.Fingerprint {
		t.Fatal("execution assumption change did not change experiment fingerprint")
	}
}

func TestResourceLimitsRejectHardCeilingAndInvalidValues(t *testing.T) {
	limits := DefaultResourceLimits()
	limits.MaxParallelWorkers = HardMaxParallelWorkers + 1
	if err := limits.Validate(); err == nil {
		t.Fatal("worker hard ceiling exceeded")
	}
	limits = DefaultResourceLimits()
	limits.MaxTrials = 0
	if err := limits.Validate(); err == nil {
		t.Fatal("zero trial limit accepted")
	}
}


func TestPlanReconstructsExactM13InputForEachTrial(t *testing.T) {
	input := validExperimentInput(t)
	plan, err := BuildPlan(experimentDefinition(), input, validGrid(), 100, DefaultResourceLimits())
	if err != nil {
		t.Fatalf("build plan: %v", err)
	}

	// The plan must own its base input rather than retaining caller-owned slices.
	input.Scopes[0].InstrumentID = "MUTATED"
	if plan.BaseInput.Scopes[0].InstrumentID != "BTCUSDT" {
		t.Fatal("plan retained mutable caller-owned input")
	}

	for _, trial := range plan.Trials {
		reconstructed, err := plan.InputForTrial(trial.Ordinal)
		if err != nil {
			t.Fatalf("reconstruct trial %d: %v", trial.Ordinal, err)
		}
		fingerprint, err := backtest.FingerprintBacktestInput(reconstructed)
		if err != nil {
			t.Fatalf("fingerprint trial %d: %v", trial.Ordinal, err)
		}
		if fingerprint != trial.BacktestInputFingerprint {
			t.Fatalf("trial %d fingerprint = %s, want %s", trial.Ordinal, fingerprint, trial.BacktestInputFingerprint)
		}
		if string(reconstructed.Strategy.Parameters) != string(trial.Parameters) {
			t.Fatalf("trial %d parameters were not reconstructed exactly", trial.Ordinal)
		}
	}
}

func TestInputForTrialRejectsMissingOrdinalAndTamperedFingerprint(t *testing.T) {
	plan, err := BuildPlan(experimentDefinition(), validExperimentInput(t), validGrid(), 100, DefaultResourceLimits())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := plan.InputForTrial(999); err == nil {
		t.Fatal("missing trial ordinal was accepted")
	}

	plan.Trials[0].BacktestInputFingerprint = strings.Repeat("0", 64)
	if _, err := plan.InputForTrial(plan.Trials[0].Ordinal); err == nil {
		t.Fatal("tampered trial fingerprint was accepted")
	}
}
