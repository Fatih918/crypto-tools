package experiment

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Fatih918/crypto-tools/internal/backtest"
	domain "github.com/Fatih918/crypto-tools/internal/experiment"
	"github.com/Fatih918/crypto-tools/internal/platform/database"
)

type comparisonRunStub map[string]backtest.BacktestRunManifest

func (s comparisonRunStub) Get(_ context.Context, id string) (backtest.BacktestRunManifest, error) {
	v, ok := s[id]
	if !ok {
		return backtest.BacktestRunManifest{}, errors.New("missing run")
	}
	return v, nil
}

type comparisonResultStub struct {
	metrics      backtest.PerformanceMetrics
	fingerprints map[string]string
	err          error
}

func (s comparisonResultStub) GetWithFingerprint(_ context.Context, id string) (backtest.PortfolioSimulationResult, backtest.PerformanceMetrics, string, error) {
	return backtest.PortfolioSimulationResult{}, s.metrics, s.fingerprints[id], s.err
}

type comparisonFinalEvidenceStub map[string]database.TestPartitionEvidenceArtifact

func (s comparisonFinalEvidenceStub) Get(_ context.Context, id string) (database.TestPartitionEvidenceArtifact, error) {
	v, ok := s[id]
	if !ok {
		return v, errors.New("missing evidence")
	}
	return v, nil
}

type comparisonWalkEvidenceStub map[string]database.WalkForwardWindowTestEvidenceArtifact

func (s comparisonWalkEvidenceStub) Get(_ context.Context, id string) (database.WalkForwardWindowTestEvidenceArtifact, error) {
	value, ok := s[id]
	if !ok {
		return value, errors.New("missing walk-forward evidence")
	}
	return value, nil
}

type comparisonReportStub struct {
	artifact domain.ResearchComparisonReportArtifact
	created  bool
	err      error
}

func (s *comparisonReportStub) Store(_ context.Context, _ string, a domain.ResearchComparisonReportArtifact, _ time.Time) (bool, error) {
	s.artifact = a
	return s.created, s.err
}

func comparisonManifest(t *testing.T, id string) backtest.BacktestRunManifest {
	t.Helper()
	input := backtest.BacktestReproducibilityInput{
		Strategy: backtest.StrategyConfiguration{
			Identity:         backtest.StrategyIdentity{ID: "test-strategy", Version: 1},
			ImplementationID: "test-impl", Parameters: []byte(`{}`),
		},
		Dataset: backtest.DatasetIdentity{ID: "dataset", Fingerprint: strings.Repeat("a", 64), ProviderID: "test"},
		Scopes: []backtest.InstrumentScope{{
			InstrumentID: "BTCUSDT", VenueID: "binance", MarketType: "spot", Timeframe: "1h",
		}},
		Range: backtest.EvaluationRange{
			Start: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
			End:   time.Date(2026, 2, 1, 0, 0, 0, 0, time.UTC),
		},
		UniversePolicy: "fixed",
		Execution:      backtest.DefaultExecutionPolicy(),
		Portfolio: backtest.PortfolioConfig{
			QuoteCurrency: "USDT", InitialCash: "10000", MaxOpenPositions: 1,
			Sizing: backtest.PositionSizingPolicy{
				Method: "fixed_risk", RiskBudgetBPS: 100, MaxNotionalBPS: 5000,
				QuantityStep: "0.001", MinimumQuantity: "0.001",
			},
		},
		TradingCosts:  backtest.DefaultTradingCostPolicy(),
		CarryCosts:    backtest.DefaultCarryCostPolicy(),
		EngineVersion: "cip-backtest-v1",
		Performance:   backtest.DefaultPerformancePolicy(),
	}
	fingerprint, err := backtest.FingerprintBacktestInput(input)
	if err != nil {
		t.Fatal(err)
	}
	created := time.Date(2026, 2, 1, 0, 0, 0, 0, time.UTC)
	started := created.Add(time.Minute)
	finished := started.Add(time.Hour)
	return backtest.BacktestRunManifest{
		SchemaVersion: backtest.BacktestRunManifestSchemaVersion,
		RunID:         id, Input: input, InputFingerprint: fingerprint,
		Status: backtest.BacktestRunSucceeded, CreatedAt: created,
		StartedAt: &started, FinishedAt: &finished,
	}
}

func comparisonMetrics() backtest.PerformanceMetrics {
	return backtest.PerformanceMetrics{
		Policy:             backtest.DefaultPerformancePolicy(),
		TradeMetricsStatus: backtest.MetricUnavailable, TradeCount: 0,
		ProfitFactorStatus: backtest.MetricUnavailable,
		TotalReturnPercent: "1.25", MaxDrawdownPercent: "2", ExposurePercent: "10",
		BenchmarkStatus: backtest.MetricUnavailable,
	}
}

func comparisonAssemblerFixture(t *testing.T) (*ResearchComparisonAssembler, comparisonFinalEvidenceStub, string, string) {
	t.Helper()
	runs := comparisonRunStub{
		"run-a": comparisonManifest(t, "run-a"),
		"run-b": comparisonManifest(t, "run-b"),
	}
	fpA, fpB := strings.Repeat("b", 64), strings.Repeat("c", 64)
	evidence := comparisonFinalEvidenceStub{
		"evidence-a": {
			ExecutionID: "evidence-a", ExperimentID: "experiment-1", BacktestRunID: "run-a",
			InputFingerprint: runs["run-a"].InputFingerprint, ResultFingerprint: fpA, SHA256: strings.Repeat("d", 64),
		},
		"evidence-b": {
			ExecutionID: "evidence-b", ExperimentID: "experiment-1", BacktestRunID: "run-b",
			InputFingerprint: runs["run-b"].InputFingerprint, ResultFingerprint: fpB, SHA256: strings.Repeat("e", 64),
		},
	}
	writer := &comparisonReportStub{created: true}
	assembler, err := NewResearchComparisonAssembler(
		runs,
		comparisonResultStub{metrics: comparisonMetrics(), fingerprints: map[string]string{"run-a": fpA, "run-b": fpB}},
		evidence, comparisonWalkEvidenceStub{}, writer,
	)
	if err != nil {
		t.Fatal(err)
	}
	assembler.now = func() time.Time { return time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC) }
	return assembler, evidence, fpA, fpB
}

func TestResearchComparisonAssemblerBuildsFromVerifiedSources(t *testing.T) {
	assembler, _, _, _ := comparisonAssemblerFixture(t)
	result, err := assembler.Assemble(context.Background(), AssembleResearchComparisonRequest{
		ExperimentID: "experiment-1",
		Sources: []ComparisonEvidenceReference{
			{Kind: ComparisonFinalTestEvidence, ID: "evidence-a"},
			{Kind: ComparisonFinalTestEvidence, ID: "evidence-b"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !result.Created || result.Artifact.Report.SourceCount != 2 || len(result.Artifact.Sources) != 2 {
		t.Fatalf("unexpected assembled result: %+v", result)
	}
	if err := result.Artifact.Validate(); err != nil {
		t.Fatalf("assembled artifact invalid: %v", err)
	}
}

func TestResearchComparisonAssemblerAcceptsWalkForwardEvidence(t *testing.T) {
	base, finalEvidence, fpA, fpB := comparisonAssemblerFixture(t)
	runs := base.runs.(comparisonRunStub)
	walkEvidence := comparisonWalkEvidenceStub{
		"window-execution-b": {
			ExecutionID: "window-execution-b", ExperimentID: "experiment-1",
			BacktestRunID: "run-b", InputFingerprint: runs["run-b"].InputFingerprint,
			ResultFingerprint: fpB, SHA256: strings.Repeat("f", 64),
		},
	}
	writer := &comparisonReportStub{created: true}
	assembler, err := NewResearchComparisonAssembler(
		runs,
		base.results,
		finalEvidence,
		walkEvidence,
		writer,
	)
	if err != nil {
		t.Fatal(err)
	}
	result, err := assembler.Assemble(context.Background(), AssembleResearchComparisonRequest{
		ExperimentID: "experiment-1",
		Sources: []ComparisonEvidenceReference{
			{Kind: ComparisonFinalTestEvidence, ID: "evidence-a"},
			{Kind: ComparisonWalkForwardEvidence, ID: "window-execution-b"},
		},
	})
	if err != nil {
		t.Fatalf("assemble mixed final-test and walk-forward evidence: %v", err)
	}
	if result.Artifact.Report.SourceCount != 2 {
		t.Fatalf("source count = %d, want 2", result.Artifact.Report.SourceCount)
	}
	_ = fpA
}

func TestResearchComparisonAssemblerFailsClosed(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*ResearchComparisonAssembler, comparisonFinalEvidenceStub) (AssembleResearchComparisonRequest, comparisonFinalEvidenceStub)
		want   string
	}{
		{
			name: "missing evidence",
			mutate: func(_ *ResearchComparisonAssembler, evidence comparisonFinalEvidenceStub) (AssembleResearchComparisonRequest, comparisonFinalEvidenceStub) {
				return AssembleResearchComparisonRequest{ExperimentID: "experiment-1", Sources: []ComparisonEvidenceReference{
					{Kind: ComparisonFinalTestEvidence, ID: "missing"},
					{Kind: ComparisonFinalTestEvidence, ID: "evidence-b"},
				}}, evidence
			},
			want: "resolve final-test evidence",
		},
		{
			name: "result fingerprint mismatch",
			mutate: func(_ *ResearchComparisonAssembler, evidence comparisonFinalEvidenceStub) (AssembleResearchComparisonRequest, comparisonFinalEvidenceStub) {
				value := evidence["evidence-a"]
				value.ResultFingerprint = strings.Repeat("f", 64)
				evidence["evidence-a"] = value
				return AssembleResearchComparisonRequest{ExperimentID: "experiment-1", Sources: []ComparisonEvidenceReference{
					{Kind: ComparisonFinalTestEvidence, ID: "evidence-a"},
					{Kind: ComparisonFinalTestEvidence, ID: "evidence-b"},
				}}, evidence
			},
			want: "result fingerprint",
		},

		{
			name: "input fingerprint mismatch",
			mutate: func(_ *ResearchComparisonAssembler, evidence comparisonFinalEvidenceStub) (AssembleResearchComparisonRequest, comparisonFinalEvidenceStub) {
				value := evidence["evidence-a"]
				value.InputFingerprint = strings.Repeat("f", 64)
				evidence["evidence-a"] = value
				return AssembleResearchComparisonRequest{ExperimentID: "experiment-1", Sources: []ComparisonEvidenceReference{
					{Kind: ComparisonFinalTestEvidence, ID: "evidence-a"},
					{Kind: ComparisonFinalTestEvidence, ID: "evidence-b"},
				}}, evidence
			},
			want: "input fingerprint",
		},
		{
			name: "incompatible source identity",
			mutate: func(assembler *ResearchComparisonAssembler, evidence comparisonFinalEvidenceStub) (AssembleResearchComparisonRequest, comparisonFinalEvidenceStub) {
				runs := assembler.runs.(comparisonRunStub)
				manifest := runs["run-b"]
				manifest.Input.Strategy.ImplementationID = "different-implementation"
				fingerprint, err := backtest.FingerprintBacktestInput(manifest.Input)
				if err != nil {
					t.Fatal(err)
				}
				manifest.InputFingerprint = fingerprint
				runs["run-b"] = manifest
				value := evidence["evidence-b"]
				value.InputFingerprint = fingerprint
				evidence["evidence-b"] = value
				return AssembleResearchComparisonRequest{ExperimentID: "experiment-1", Sources: []ComparisonEvidenceReference{
					{Kind: ComparisonFinalTestEvidence, ID: "evidence-a"},
					{Kind: ComparisonFinalTestEvidence, ID: "evidence-b"},
				}}, evidence
			},
			want: "incompatible with the comparison cohort",
		},
		{
			name: "wrong experiment",
			mutate: func(_ *ResearchComparisonAssembler, evidence comparisonFinalEvidenceStub) (AssembleResearchComparisonRequest, comparisonFinalEvidenceStub) {
				value := evidence["evidence-a"]
				value.ExperimentID = "other"
				evidence["evidence-a"] = value
				return AssembleResearchComparisonRequest{ExperimentID: "experiment-1", Sources: []ComparisonEvidenceReference{
					{Kind: ComparisonFinalTestEvidence, ID: "evidence-a"},
					{Kind: ComparisonFinalTestEvidence, ID: "evidence-b"},
				}}, evidence
			},
			want: "another experiment",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			assembler, evidence, _, _ := comparisonAssemblerFixture(t)
			request, evidence := test.mutate(assembler, evidence)
			assembler.finalEvidence = evidence
			if _, err := assembler.Assemble(context.Background(), request); err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("Assemble() error = %v, want substring %q", err, test.want)
			}
		})
	}
}
