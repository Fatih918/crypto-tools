package experiment

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/Fatih918/crypto-tools/internal/backtest"
	domainexperiment "github.com/Fatih918/crypto-tools/internal/experiment"
)

const (
	marketRegimeReportArtifactLookback = 365 * 24 * time.Hour
	marketRegimeReportArtifactLimit    = 10000
)

type marketRegimeReportRunReader interface {
	Get(context.Context, string) (backtest.BacktestRunManifest, error)
}

type marketRegimeReportResultReader interface {
	GetWithFingerprint(context.Context, string) (backtest.PortfolioSimulationResult, backtest.PerformanceMetrics, string, error)
}

type marketRegimeReportArtifactReader interface {
	ListForScope(context.Context, string, string, string, string, time.Time, time.Time, int) ([]domainexperiment.MarketRegimeArtifact, error)
}

type MarketRegimePerformanceReportService struct {
	runs      marketRegimeReportRunReader
	results   marketRegimeReportResultReader
	artifacts marketRegimeReportArtifactReader
}

func NewMarketRegimePerformanceReportService(
	runs marketRegimeReportRunReader,
	results marketRegimeReportResultReader,
	artifacts marketRegimeReportArtifactReader,
) (*MarketRegimePerformanceReportService, error) {
	if runs == nil || results == nil || artifacts == nil {
		return nil, errors.New("run, result, and market-regime artifact readers are required")
	}
	return &MarketRegimePerformanceReportService{runs: runs, results: results, artifacts: artifacts}, nil
}

// Get assembles a read-only report from an integrity-verified run result and
// immutable regime artifacts. Attribution is evaluated at trade entry time.
func (s *MarketRegimePerformanceReportService) Get(
	ctx context.Context,
	runID, policyFingerprint string,
) (domainexperiment.MarketRegimePerformanceReport, error) {
	if s == nil || s.runs == nil || s.results == nil || s.artifacts == nil {
		return domainexperiment.MarketRegimePerformanceReport{}, errors.New("market-regime report service is not initialized")
	}
	if runID == "" || policyFingerprint == "" {
		return domainexperiment.MarketRegimePerformanceReport{}, fmt.Errorf("%w: run ID and policy fingerprint are required", domainexperiment.ErrInvalidExperiment)
	}
	manifest, err := s.runs.Get(ctx, runID)
	if err != nil {
		return domainexperiment.MarketRegimePerformanceReport{}, fmt.Errorf("resolve report run: %w", err)
	}
	if manifest.Status != backtest.BacktestRunSucceeded {
		return domainexperiment.MarketRegimePerformanceReport{}, fmt.Errorf("%w: report run is not succeeded", domainexperiment.ErrInvalidExperiment)
	}
	simulation, _, resultFingerprint, err := s.results.GetWithFingerprint(ctx, runID)
	if err != nil {
		return domainexperiment.MarketRegimePerformanceReport{}, fmt.Errorf("integrity-read report backtest result: %w", err)
	}
	if simulation.RunID != manifest.RunID || simulation.DatasetFingerprint != manifest.Input.Dataset.Fingerprint {
		return domainexperiment.MarketRegimePerformanceReport{}, fmt.Errorf("%w: verified result does not match run manifest", domainexperiment.ErrInvalidExperiment)
	}
	from := manifest.Input.Range.Start.Add(-marketRegimeReportArtifactLookback)
	to := manifest.Input.Range.End
	artifacts := make([]domainexperiment.MarketRegimeArtifact, 0)
	for _, scope := range manifest.Input.Scopes {
		items, err := s.artifacts.ListForScope(
			ctx, manifest.Input.Dataset.ProviderID, scope.InstrumentID, scope.Timeframe,
			policyFingerprint, from, to, marketRegimeReportArtifactLimit,
		)
		if err != nil {
			return domainexperiment.MarketRegimePerformanceReport{}, fmt.Errorf("integrity-read regime artifacts for %s/%s: %w", scope.InstrumentID, scope.Timeframe, err)
		}
		artifacts = append(artifacts, items...)
	}
	report, err := domainexperiment.BuildMarketRegimePerformanceReport(manifest, simulation, resultFingerprint, policyFingerprint, artifacts)
	if err != nil {
		return domainexperiment.MarketRegimePerformanceReport{}, fmt.Errorf("build market-regime performance report: %w", err)
	}
	return report, nil
}
