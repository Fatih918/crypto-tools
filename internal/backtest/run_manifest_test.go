package backtest

import (
	"strings"
	"testing"
	"time"
)

func validBacktestReproducibilityInput() BacktestReproducibilityInput {
	return BacktestReproducibilityInput{
		Strategy: StrategyConfiguration{
			Identity:   StrategyIdentity{ID: "mean-reversion", Version: 3},
			Parameters: []byte(`{"period":20,"threshold":1.5}`),
		},
		Dataset: DatasetIdentity{
			ID: "dataset-btc-1h", Fingerprint: strings.Repeat("a", 64), ProviderID: "binance_spot",
		},
		Scopes: []InstrumentScope{
			{InstrumentID: "instrument-b", VenueID: "binance", MarketType: "spot", Timeframe: "1h"},
			{InstrumentID: "instrument-a", VenueID: "binance", MarketType: "spot", Timeframe: "1h"},
		},
		Range: EvaluationRange{
			Start: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
			End:   time.Date(2026, 2, 1, 0, 0, 0, 0, time.UTC),
		},
		UniversePolicy: "fixed-universe-v1",
		Execution:      DefaultExecutionPolicy(),
		Portfolio: PortfolioConfig{
			QuoteCurrency: "USDT", InitialCash: "10000", AllowShort: false,
			MaxOpenPositions: 2,
			Sizing: PositionSizingPolicy{
				Method: "fixed_risk", RiskBudgetBPS: 100, MaxNotionalBPS: 5000,
				QuantityStep: "0.001", MinimumQuantity: "0.001",
			},
		},
		TradingCosts:  DefaultTradingCostPolicy(),
		CarryCosts:    DefaultCarryCostPolicy(),
		EngineVersion: "cip-backtest-v1",
		Performance:   DefaultPerformancePolicy(),
	}
}

func TestFingerprintBacktestInputCanonicalizesJSONAndScopeOrder(t *testing.T) {
	first := validBacktestReproducibilityInput()
	second := validBacktestReproducibilityInput()
	second.Strategy.Parameters = []byte("{ \"threshold\" : 1.5, \"period\" : 20 }")
	second.Scopes[0], second.Scopes[1] = second.Scopes[1], second.Scopes[0]

	firstFingerprint, err := FingerprintBacktestInput(first)
	if err != nil {
		t.Fatal(err)
	}
	secondFingerprint, err := FingerprintBacktestInput(second)
	if err != nil {
		t.Fatal(err)
	}
	if firstFingerprint != secondFingerprint {
		t.Fatalf("canonical inputs produced different fingerprints: %s != %s", firstFingerprint, secondFingerprint)
	}
	if len(firstFingerprint) != 64 {
		t.Fatalf("fingerprint length = %d, want 64", len(firstFingerprint))
	}
}

func TestFingerprintBacktestInputChangesWithEngineVersion(t *testing.T) {
	first := validBacktestReproducibilityInput()
	second := validBacktestReproducibilityInput()
	second.EngineVersion = "cip-backtest-v2"

	firstFingerprint, err := FingerprintBacktestInput(first)
	if err != nil {
		t.Fatal(err)
	}
	secondFingerprint, err := FingerprintBacktestInput(second)
	if err != nil {
		t.Fatal(err)
	}
	if firstFingerprint == secondFingerprint {
		t.Fatal("engine version change did not change input fingerprint")
	}
}

func TestFingerprintBacktestInputRejectsDuplicateScope(t *testing.T) {
	input := validBacktestReproducibilityInput()
	input.Scopes = append(input.Scopes, input.Scopes[0])
	if _, err := FingerprintBacktestInput(input); err == nil {
		t.Fatal("expected duplicate scope to be rejected")
	}
}

func TestFingerprintBacktestInputRejectsNonObjectOrTrailingJSON(t *testing.T) {
	for _, parameters := range []string{`[]`, `{"period":20} {}`} {
		input := validBacktestReproducibilityInput()
		input.Strategy.Parameters = []byte(parameters)
		if _, err := FingerprintBacktestInput(input); err == nil {
			t.Fatalf("expected invalid strategy parameters %q to be rejected", parameters)
		}
	}
}

func TestBacktestRunManifestValidatesLifecycleAndFingerprint(t *testing.T) {
	input := validBacktestReproducibilityInput()
	fingerprint, err := FingerprintBacktestInput(input)
	if err != nil {
		t.Fatal(err)
	}
	created := time.Date(2026, 2, 1, 0, 0, 0, 0, time.UTC)
	started := created.Add(time.Minute)
	finished := started.Add(time.Hour)

	manifest := BacktestRunManifest{
		SchemaVersion:    BacktestRunManifestSchemaVersion,
		RunID:            "run-001",
		Input:            input,
		InputFingerprint: fingerprint,
		Status:           BacktestRunSucceeded,
		CreatedAt:        created,
		StartedAt:        &started,
		FinishedAt:       &finished,
		Warnings:         []string{"one source had limited coverage"},
		MissingData: []BacktestMissingData{{
			InstrumentID: "instrument-a", Timeframe: "1h",
			Start:  input.Range.Start.Add(time.Hour),
			End:    input.Range.Start.Add(2 * time.Hour),
			Reason: "provider returned no candle",
		}},
	}
	if err := manifest.Validate(); err != nil {
		t.Fatalf("valid manifest rejected: %v", err)
	}

	manifest.InputFingerprint = strings.Repeat("b", 64)
	if err := manifest.Validate(); err == nil {
		t.Fatal("expected fingerprint mismatch to be rejected")
	}
}

func TestBacktestRunManifestStatusTimestampRules(t *testing.T) {
	input := validBacktestReproducibilityInput()
	fingerprint, err := FingerprintBacktestInput(input)
	if err != nil {
		t.Fatal(err)
	}
	created := time.Date(2026, 2, 1, 0, 0, 0, 0, time.UTC)
	started := created.Add(time.Minute)
	finished := started.Add(time.Hour)
	queuedCancelled := created.Add(time.Minute)

	tests := []struct {
		name     string
		status   BacktestRunStatus
		started  *time.Time
		finished *time.Time
		wantErr  bool
	}{
		{name: "queued", status: BacktestRunQueued},
		{name: "running", status: BacktestRunRunning, started: &started},
		{name: "running without start", status: BacktestRunRunning, wantErr: true},
		{name: "succeeded without finish", status: BacktestRunSucceeded, started: &started, wantErr: true},
		{name: "cancelled before start", status: BacktestRunCancelled, finished: &queuedCancelled},
		{name: "cancelled after start", status: BacktestRunCancelled, started: &started, finished: &finished},
		{name: "cancelled without finish", status: BacktestRunCancelled, wantErr: true},
		{name: "unknown", status: "unknown", wantErr: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			manifest := BacktestRunManifest{
				SchemaVersion: BacktestRunManifestSchemaVersion,
				RunID:         "run-001", Input: input, InputFingerprint: fingerprint,
				Status: test.status, CreatedAt: created,
				StartedAt: test.started, FinishedAt: test.finished,
			}
			err := manifest.Validate()
			if (err != nil) != test.wantErr {
				t.Fatalf("Validate() error = %v, wantErr %v", err, test.wantErr)
			}
		})
	}
}

func TestBacktestMissingDataMustMatchScopeAndEvaluationRange(t *testing.T) {
	input := validBacktestReproducibilityInput()
	missing := BacktestMissingData{
		InstrumentID: "instrument-a", Timeframe: "1h",
		Start: input.Range.Start.Add(time.Hour), End: input.Range.Start.Add(2 * time.Hour),
		Reason: "missing interval",
	}
	if err := missing.Validate(input.Scopes, input.Range); err != nil {
		t.Fatalf("valid missing-data interval rejected: %v", err)
	}
	missing.InstrumentID = "unknown"
	if err := missing.Validate(input.Scopes, input.Range); err == nil {
		t.Fatal("expected unknown scope to be rejected")
	}
}


func TestFingerprintBacktestInputChangesWithStrategyImplementationID(t *testing.T) {
	first := validBacktestReproducibilityInput()
	second := validBacktestReproducibilityInput()
	first.Strategy.ImplementationID = "reference-strategy.v1"
	second.Strategy.ImplementationID = "reference-strategy.v2"

	firstFingerprint, err := FingerprintBacktestInput(first)
	if err != nil {
		t.Fatal(err)
	}
	secondFingerprint, err := FingerprintBacktestInput(second)
	if err != nil {
		t.Fatal(err)
	}
	if firstFingerprint == secondFingerprint {
		t.Fatal("strategy implementation ID change did not change input fingerprint")
	}
}
