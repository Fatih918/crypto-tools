package backtest

import (
	"context"
	"errors"
	"fmt"

	domain "github.com/Fatih918/crypto-tools/internal/backtest"
)

var (
	ErrBacktestRunNotRunning    = errors.New("backtest run is not running")
	ErrExecutionDatasetMismatch = errors.New("resolved dataset does not match run manifest")
)

type runManifestReader interface {
	Get(context.Context, string) (domain.BacktestRunManifest, error)
}

type executionDatasetResolver interface {
	Resolve(context.Context, domain.BacktestRunManifest) (DatasetSnapshot, error)
}

type ExecutionOutput struct {
	Simulation domain.PortfolioSimulationResult
	Metrics    domain.PerformanceMetrics
}

// ExecutionPipeline coordinates immutable run inputs with the deterministic
// Go strategy, portfolio, and performance engines. It performs no persistence;
// callers own lease-aware finalization.
type ExecutionPipeline struct {
	runs       runManifestReader
	datasets   executionDatasetResolver
	strategies *StrategyExecutorRegistry
}

func NewExecutionPipeline(
	runs runManifestReader,
	datasets executionDatasetResolver,
	strategies *StrategyExecutorRegistry,
) (*ExecutionPipeline, error) {
	if runs == nil || datasets == nil || strategies == nil {
		return nil, errors.New("run reader, dataset resolver, and strategy registry are required")
	}
	return &ExecutionPipeline{runs: runs, datasets: datasets, strategies: strategies}, nil
}

// Execute loads a running manifest, resolves its exact strategy version and
// fingerprinted candle snapshot, then calculates simulation and metrics.
func (p *ExecutionPipeline) Execute(ctx context.Context, runID string) (ExecutionOutput, error) {
	if p == nil || p.runs == nil || p.datasets == nil || p.strategies == nil {
		return ExecutionOutput{}, errors.New("backtest execution pipeline is not initialized")
	}
	if runID == "" {
		return ExecutionOutput{}, errors.New("run ID is required")
	}
	if err := ctx.Err(); err != nil {
		return ExecutionOutput{}, err
	}
	manifest, err := p.runs.Get(ctx, runID)
	if err != nil {
		return ExecutionOutput{}, fmt.Errorf("load immutable backtest manifest: %w", err)
	}
	if manifest.RunID != runID || manifest.Status != domain.BacktestRunRunning {
		return ExecutionOutput{}, fmt.Errorf("%w: run %q has status %q", ErrBacktestRunNotRunning, runID, manifest.Status)
	}
	if err := domain.ValidateBacktestEngineVersion(manifest.Input.EngineVersion); err != nil {
		return ExecutionOutput{}, fmt.Errorf("validate requested backtest engine: %w", err)
	}
	if err := domain.ValidateCarryMarketSupport(manifest.Input.Scopes, manifest.Input.Portfolio); err != nil {
		return ExecutionOutput{}, fmt.Errorf("validate source-backed carry support: %w", err)
	}
	strategy, err := p.strategies.Resolve(manifest.Input.Strategy.Identity)
	if err != nil {
		return ExecutionOutput{}, fmt.Errorf("resolve exact strategy implementation: %w", err)
	}
	snapshot, err := p.datasets.Resolve(ctx, manifest)
	if err != nil {
		return ExecutionOutput{}, fmt.Errorf("resolve reproducible market dataset: %w", err)
	}
	if snapshot.Fingerprint != manifest.Input.Dataset.Fingerprint {
		return ExecutionOutput{}, fmt.Errorf("%w: manifest=%s resolved=%s", ErrExecutionDatasetMismatch, manifest.Input.Dataset.Fingerprint, snapshot.Fingerprint)
	}
	if len(snapshot.Observations) == 0 || len(snapshot.PortfolioCandles) == 0 {
		return ExecutionOutput{}, errors.New("resolved dataset contains no executable candles")
	}
	if err := ctx.Err(); err != nil {
		return ExecutionOutput{}, err
	}
	signals, err := strategy.Execute(ctx, StrategyExecutionInput{
		Manifest: manifest,
		Candles:  cloneMarketCandles(snapshot.Observations),
	})
	if err != nil {
		return ExecutionOutput{}, fmt.Errorf("execute strategy %s@%d: %w",
			manifest.Input.Strategy.Identity.ID, manifest.Input.Strategy.Identity.Version, err)
	}
	if err := ctx.Err(); err != nil {
		return ExecutionOutput{}, err
	}

	simulation, err := domain.SimulatePortfolio(domain.PortfolioSimulationRequest{
		RunID: manifest.RunID, DatasetFingerprint: snapshot.Fingerprint,
		Range: manifest.Input.Range, Scopes: append([]domain.InstrumentScope(nil), manifest.Input.Scopes...),
		Config: manifest.Input.Portfolio, Execution: manifest.Input.Execution,
		TradingCosts: manifest.Input.TradingCosts, CarryCosts: manifest.Input.CarryCosts,
		FundingEvents:   []domain.PortfolioFundingEvent{},
		BorrowIntervals: []domain.PortfolioBorrowInterval{},
		Signals:         signals, Candles: append([]domain.PortfolioCandle(nil), snapshot.PortfolioCandles...),
	})
	if err != nil {
		return ExecutionOutput{}, fmt.Errorf("simulate backtest portfolio: %w", err)
	}
	metrics, err := domain.CalculatePerformanceMetrics(domain.PerformanceMetricsRequest{
		Policy:          manifest.Input.Performance,
		InitialEquity:   manifest.Input.Portfolio.InitialCash,
		EvaluationStart: manifest.Input.Range.Start,
		EvaluationEnd:   manifest.Input.Range.End,
		Simulation:      simulation,
	})
	if err != nil {
		return ExecutionOutput{}, fmt.Errorf("calculate backtest performance metrics: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return ExecutionOutput{}, err
	}
	return ExecutionOutput{Simulation: simulation, Metrics: metrics}, nil
}
