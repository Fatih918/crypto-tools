package backtest

import (
	"strings"
	"testing"
	"time"
)

func validRunRequest() BacktestRunRequest {
	return BacktestRunRequest{
		Strategy: StrategyConfiguration{
			Identity:   StrategyIdentity{ID: "breakout", Version: 1},
			Parameters: []byte(`{"period":20}`),
		},
		Dataset: DatasetIdentity{
			ID: "dataset-1", Fingerprint: FingerprintDataset([]byte("canonical dataset")),
			ProviderID: "binance_spot",
		},
		Scope: InstrumentScope{
			InstrumentID: "BTCUSDT", VenueID: "binance_spot", MarketType: "spot", Timeframe: "1h",
		},
		Range: EvaluationRange{
			Start: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
			End:   time.Date(2026, 2, 1, 0, 0, 0, 0, time.UTC),
		},
		Execution: ExecutionAssumptions{
			Model: "next_open", FeeRate: 0.001, SpreadBPS: 2, SlippageBPS: 1,
		},
		UniversePolicy: "point_in_time",
	}
}

func TestBacktestRunRequestValidate(t *testing.T) {
	if err := validRunRequest().Validate(); err != nil {
		t.Fatalf("valid request rejected: %v", err)
	}
}

func TestBacktestRunRequestRejectsInvalidContracts(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*BacktestRunRequest)
		want   string
	}{
		{"invalid strategy params", func(r *BacktestRunRequest) { r.Strategy.Parameters = []byte("[]") }, "JSON object"},
		{"invalid dataset fingerprint", func(r *BacktestRunRequest) { r.Dataset.Fingerprint = "abc" }, "SHA-256"},
		{"invalid timeframe", func(r *BacktestRunRequest) { r.Scope.Timeframe = "0h" }, "timeframe"},
		{"invalid range", func(r *BacktestRunRequest) { r.Range.Start = r.Range.End }, "precede"},
		{"negative fee", func(r *BacktestRunRequest) { r.Execution.FeeRate = -1 }, "fee rate"},
		{"missing universe policy", func(r *BacktestRunRequest) { r.UniversePolicy = " " }, "universe policy"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			request := validRunRequest()
			tt.mutate(&request)
			if err := request.Validate(); err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("expected error containing %q, got %v", tt.want, err)
			}
		})
	}
}

func TestFingerprintDatasetDeterministic(t *testing.T) {
	first := FingerprintDataset([]byte("same"))
	second := FingerprintDataset([]byte("same"))
	if first != second {
		t.Fatalf("fingerprint differs: %s != %s", first, second)
	}
	if len(first) != 64 {
		t.Fatalf("expected SHA-256 hex length 64, got %d", len(first))
	}
}

func TestDefaultPatternOutcomePolicy(t *testing.T) {
	policy := DefaultPatternOutcomePolicy()
	if err := policy.Validate(); err != nil {
		t.Fatalf("default policy invalid: %v", err)
	}
	if policy.StopMethod != "structural" || policy.TargetRiskMultiple != 2 ||
		policy.EvaluationCandles != 20 || policy.AmbiguousIntrabarRule != "stop_first" {
		t.Fatalf("unexpected baseline policy: %+v", policy)
	}
	policy.TargetRiskMultiple = 3
	if err := policy.Validate(); err == nil {
		t.Fatal("expected mutation of immutable v1 policy to be rejected")
	}
}

func TestPatternOutcomeEvaluationRequestValidate(t *testing.T) {
	request := PatternOutcomeEvaluationRequest{
		CandidateID: "candidate-1", DefinitionID: "head-shoulders", DefinitionVersion: 1,
		SignalConfirmedAt:  time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
		DatasetFingerprint: FingerprintDataset([]byte("pattern dataset")),
		Side:               OutcomeSideLong, StructuralStop: 95, StopResolverID: "explicit-structural",
		StopResolverVersion: 1, Policy: DefaultPatternOutcomePolicy(),
	}
	if err := request.Validate(); err != nil {
		t.Fatalf("valid evaluation request rejected: %v", err)
	}
	request.StructuralStop = 0
	if err := request.Validate(); err == nil {
		t.Fatal("expected zero structural stop to be rejected")
	}
}
