package backtest

import (
	"context"
	"errors"
	"testing"
	"time"

	domain "github.com/Fatih918/crypto-tools/internal/backtest"
	"github.com/Fatih918/crypto-tools/internal/marketdata"
)

type executionRunReaderStub struct {
	manifest domain.BacktestRunManifest
	err      error
}

func (s executionRunReaderStub) Get(context.Context, string) (domain.BacktestRunManifest, error) {
	return s.manifest, s.err
}

type executionDatasetStub struct {
	snapshot DatasetSnapshot
	err      error
}

func (s executionDatasetStub) Resolve(context.Context, domain.BacktestRunManifest) (DatasetSnapshot, error) {
	return s.snapshot, s.err
}

type executionStrategyStub struct {
	identity domain.StrategyIdentity
	signals  []domain.PortfolioSignal
	err      error
}

func (s executionStrategyStub) Identity() domain.StrategyIdentity { return s.identity }
func (s executionStrategyStub) Execute(context.Context, StrategyExecutionInput) ([]domain.PortfolioSignal, error) {
	return s.signals, s.err
}

func TestExecutionPipelineRunsStrategyPortfolioAndMetrics(t *testing.T) {
	manifest := submissionManifest(t, "pipeline-run")
	manifest.Status = domain.BacktestRunRunning
	start := manifest.CreatedAt.Add(time.Second)
	manifest.StartedAt = &start

	snapshot := executionPipelineSnapshot(manifest)
	registry := NewStrategyExecutorRegistry()
	strategy := executionStrategyStub{identity: manifest.Input.Strategy.Identity}
	if err := registry.Register(strategy); err != nil {
		t.Fatalf("register strategy: %v", err)
	}
	pipeline, err := NewExecutionPipeline(
		executionRunReaderStub{manifest: manifest},
		executionDatasetStub{snapshot: snapshot},
		registry,
	)
	if err != nil {
		t.Fatalf("construct pipeline: %v", err)
	}

	output, err := pipeline.Execute(context.Background(), manifest.RunID)
	if err != nil {
		t.Fatalf("execute pipeline: %v", err)
	}
	if output.Simulation.RunID != manifest.RunID {
		t.Fatalf("simulation run ID = %q", output.Simulation.RunID)
	}
	if len(output.Simulation.Equity) == 0 {
		t.Fatal("simulation must contain equity observations")
	}
	if output.Metrics.TradeCount != 0 {
		t.Fatalf("trade count = %d, want zero for empty deterministic strategy", output.Metrics.TradeCount)
	}
}

func TestExecutionPipelineRejectsUnsupportedEngineVersion(t *testing.T) {
	manifest := submissionManifest(t, "pipeline-unknown-engine")
	manifest.Input.EngineVersion = "cip-backtest-engine-v999"
	fingerprint, err := domain.FingerprintBacktestInput(manifest.Input)
	if err != nil {
		t.Fatalf("fingerprint unsupported engine fixture: %v", err)
	}
	manifest.InputFingerprint = fingerprint
	manifest.Status = domain.BacktestRunRunning
	start := manifest.CreatedAt.Add(time.Second)
	manifest.StartedAt = &start
	registry := NewStrategyExecutorRegistry()
	if err := registry.Register(executionStrategyStub{identity: manifest.Input.Strategy.Identity}); err != nil {
		t.Fatalf("register strategy: %v", err)
	}
	pipeline, err := NewExecutionPipeline(
		executionRunReaderStub{manifest: manifest},
		executionDatasetStub{snapshot: executionPipelineSnapshot(manifest)},
		registry,
	)
	if err != nil {
		t.Fatalf("construct pipeline: %v", err)
	}
	_, err = pipeline.Execute(context.Background(), manifest.RunID)
	if !errors.Is(err, domain.ErrUnsupportedBacktestEngineVersion) {
		t.Fatalf("execute error = %v, want ErrUnsupportedBacktestEngineVersion", err)
	}
}

func TestExecutionPipelineRejectsUnsupportedCarryConfigurationBeforeResolution(t *testing.T) {
	manifest := submissionManifest(t, "pipeline-unsupported-carry")
	manifest.Status = domain.BacktestRunRunning
	start := manifest.CreatedAt.Add(time.Second)
	manifest.StartedAt = &start
	manifest.Input.Portfolio.AllowShort = true
	fingerprint, err := domain.FingerprintBacktestInput(manifest.Input)
	if err != nil {
		t.Fatalf("fingerprint unsupported fixture: %v", err)
	}
	manifest.InputFingerprint = fingerprint
	registry := NewStrategyExecutorRegistry()
	pipeline, err := NewExecutionPipeline(executionRunReaderStub{manifest: manifest}, executionDatasetStub{}, registry)
	if err != nil {
		t.Fatalf("construct pipeline: %v", err)
	}
	_, err = pipeline.Execute(context.Background(), manifest.RunID)
	if !errors.Is(err, domain.ErrUnsupportedCarryMarketConfiguration) {
		t.Fatalf("execute error = %v, want ErrUnsupportedCarryMarketConfiguration", err)
	}
}

func TestExecutionPipelineRejectsUnsupportedCarryMarketType(t *testing.T) {
	manifest := submissionManifest(t, "pipeline-unsupported-market")
	manifest.Status = domain.BacktestRunRunning
	start := manifest.CreatedAt.Add(time.Second)
	manifest.StartedAt = &start
	manifest.Input.Scopes[0].MarketType = "perpetual"
	fingerprint, err := domain.FingerprintBacktestInput(manifest.Input)
	if err != nil {
		t.Fatalf("fingerprint unsupported fixture: %v", err)
	}
	manifest.InputFingerprint = fingerprint
	registry := NewStrategyExecutorRegistry()
	pipeline, err := NewExecutionPipeline(executionRunReaderStub{manifest: manifest}, executionDatasetStub{}, registry)
	if err != nil {
		t.Fatalf("construct pipeline: %v", err)
	}
	_, err = pipeline.Execute(context.Background(), manifest.RunID)
	if !errors.Is(err, domain.ErrUnsupportedCarryMarketConfiguration) {
		t.Fatalf("execute error = %v, want ErrUnsupportedCarryMarketConfiguration", err)
	}
}

func TestExecutionPipelineRejectsUnknownStrategyVersion(t *testing.T) {
	manifest := submissionManifest(t, "pipeline-unknown-strategy")
	manifest.Status = domain.BacktestRunRunning
	start := manifest.CreatedAt.Add(time.Second)
	manifest.StartedAt = &start
	registry := NewStrategyExecutorRegistry()
	pipeline, err := NewExecutionPipeline(
		executionRunReaderStub{manifest: manifest},
		executionDatasetStub{snapshot: executionPipelineSnapshot(manifest)},
		registry,
	)
	if err != nil {
		t.Fatalf("construct pipeline: %v", err)
	}
	_, err = pipeline.Execute(context.Background(), manifest.RunID)
	if !errors.Is(err, ErrStrategyExecutorNotFound) {
		t.Fatalf("execute error = %v, want ErrStrategyExecutorNotFound", err)
	}
}

func TestExecutionPipelineRejectsNonRunningRun(t *testing.T) {
	manifest := submissionManifest(t, "pipeline-queued")
	registry := NewStrategyExecutorRegistry()
	pipeline, err := NewExecutionPipeline(
		executionRunReaderStub{manifest: manifest},
		executionDatasetStub{},
		registry,
	)
	if err != nil {
		t.Fatalf("construct pipeline: %v", err)
	}
	_, err = pipeline.Execute(context.Background(), manifest.RunID)
	if !errors.Is(err, ErrBacktestRunNotRunning) {
		t.Fatalf("execute error = %v, want ErrBacktestRunNotRunning", err)
	}
}

func TestExecutionPipelineRejectsDatasetFingerprintMismatch(t *testing.T) {
	manifest := submissionManifest(t, "pipeline-dataset-mismatch")
	manifest.Status = domain.BacktestRunRunning
	start := manifest.CreatedAt.Add(time.Second)
	manifest.StartedAt = &start
	registry := NewStrategyExecutorRegistry()
	if err := registry.Register(executionStrategyStub{identity: manifest.Input.Strategy.Identity}); err != nil {
		t.Fatalf("register strategy: %v", err)
	}
	snapshot := executionPipelineSnapshot(manifest)
	snapshot.Fingerprint = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	pipeline, err := NewExecutionPipeline(executionRunReaderStub{manifest: manifest}, executionDatasetStub{snapshot: snapshot}, registry)
	if err != nil {
		t.Fatalf("construct pipeline: %v", err)
	}
	_, err = pipeline.Execute(context.Background(), manifest.RunID)
	if !errors.Is(err, ErrExecutionDatasetMismatch) {
		t.Fatalf("execute error = %v, want ErrExecutionDatasetMismatch", err)
	}
}

func executionPipelineSnapshot(manifest domain.BacktestRunManifest) DatasetSnapshot {
	observations := make([]marketdata.Candle, 0, 24)
	portfolioCandles := make([]domain.PortfolioCandle, 0, 24)
	for i := 0; i < 24; i++ {
		at := manifest.Input.Range.Start.Add(time.Duration(i) * time.Hour)
		observations = append(observations, marketdata.Candle{
			ID: "candle-" + at.Format("150405"), InstrumentID: manifest.Input.Scopes[0].InstrumentID,
			ProviderID: manifest.Input.Dataset.ProviderID, Timeframe: "1h", IntervalSeconds: 3600,
			OpenTime: at, CloseTime: at.Add(time.Hour - time.Millisecond),
			Open: "10", High: "11", Low: "9", Close: "10", Volume: "100",
			IsFinal: true, QualityStatus: "valid",
		})
		portfolioCandles = append(portfolioCandles, domain.PortfolioCandle{
			InstrumentID: manifest.Input.Scopes[0].InstrumentID, Timeframe: "1h", OpenTime: at,
			Open: "10", High: "11", Low: "9", Close: "10", IsFinal: true, QualityStatus: "valid",
		})
	}
	return DatasetSnapshot{
		Fingerprint:  manifest.Input.Dataset.Fingerprint,
		Observations: observations, PortfolioCandles: portfolioCandles,
	}
}
