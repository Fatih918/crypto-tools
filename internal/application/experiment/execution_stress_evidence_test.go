package experiment

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Fatih918/crypto-tools/internal/backtest"
	domain "github.com/Fatih918/crypto-tools/internal/experiment"
)

type executionStressRunStub map[string]backtest.BacktestRunManifest

func (s executionStressRunStub) Get(_ context.Context, id string) (backtest.BacktestRunManifest, error) {
	run, ok := s[id]
	if !ok {
		return backtest.BacktestRunManifest{}, errors.New("run not found")
	}
	return run, nil
}

type executionStressResultValue struct {
	simulation  backtest.PortfolioSimulationResult
	fingerprint string
	err         error
}

type executionStressResultStub map[string]executionStressResultValue

func (s executionStressResultStub) GetWithFingerprint(_ context.Context, id string) (backtest.PortfolioSimulationResult, backtest.PerformanceMetrics, string, error) {
	value, ok := s[id]
	if !ok {
		return backtest.PortfolioSimulationResult{}, backtest.PerformanceMetrics{}, "", errors.New("result not found")
	}
	return value.simulation, backtest.PerformanceMetrics{}, value.fingerprint, value.err
}

func stressManifest(t *testing.T, id, fee string, spread, slippage int) backtest.BacktestRunManifest {
	t.Helper()
	manifest := comparisonManifest(t, id)
	manifest.Input.TradingCosts = backtest.TradingCostPolicy{
		ID: "stress-" + id, Version: 1, FeeRate: fee, SpreadBPS: spread, SlippageBPS: slippage,
	}
	fingerprint, err := backtest.FingerprintBacktestInput(manifest.Input)
	if err != nil {
		t.Fatal(err)
	}
	manifest.InputFingerprint = fingerprint
	return manifest
}

func stressSimulation(manifest backtest.BacktestRunManifest) backtest.PortfolioSimulationResult {
	trade := backtest.TradeRecord{
		TradeID: "trade-" + manifest.RunID, RunID: manifest.RunID, InstrumentID: "BTCUSDT", Timeframe: "1h",
		Side: backtest.OutcomeSideLong, Quantity: "1", EntryPrice: "100", ExitPrice: "110",
		ExecutedEntryPrice: "100", ExecutedExitPrice: "110",
		EntryFee: "0", ExitFee: "0", EntrySpreadCost: "0", ExitSpreadCost: "0",
		EntrySlippageCost: "0", ExitSlippageCost: "0", TotalTradingCost: "0",
		TotalCarryCost: "0", InitialRiskAmount: "5", EntryAt: manifest.Input.Range.Start,
		ExitAt: manifest.Input.Range.Start.Add(timeHour), ExitReason: "take_profit", GrossPnL: "8", NetPnL: "8",
	}
	return backtest.PortfolioSimulationResult{
		RunID: manifest.RunID, DatasetFingerprint: manifest.Input.Dataset.Fingerprint,
		TradingCosts: manifest.Input.TradingCosts, CarryCosts: manifest.Input.CarryCosts,
		Trades: []backtest.TradeRecord{trade}, Equity: []backtest.PortfolioEquityPoint{},
		CarryRecords: []backtest.PortfolioCarryRecord{}, Rejections: []backtest.PortfolioOrderRejection{},
	}
}

const timeHour = 60 * 60 * 1e9

func TestExecutionStressEvidenceResolverDerivesOnlyVerifiedAdverseRuns(t *testing.T) {
	baseline := stressManifest(t, "baseline-run", "0", 0, 0)
	stressA := stressManifest(t, "stress-run-a", "0.001", 10, 10)
	stressB := stressManifest(t, "stress-run-b", "0.002", 20, 20)
	runs := executionStressRunStub{
		baseline.RunID: baseline, stressA.RunID: stressA, stressB.RunID: stressB,
	}
	results := executionStressResultStub{
		baseline.RunID: {simulation: stressSimulation(baseline), fingerprint: strings.Repeat("a", 64)},
		stressA.RunID:  {simulation: stressSimulation(stressA), fingerprint: strings.Repeat("b", 64)},
		stressB.RunID:  {simulation: stressSimulation(stressB), fingerprint: strings.Repeat("c", 64)},
	}
	resolver, err := NewExecutionStressEvidenceResolver(runs, results)
	if err != nil {
		t.Fatal(err)
	}
	baselinePnL, scenarios, err := resolver.Resolve(context.Background(), baseline.RunID, []string{stressB.RunID, stressA.RunID})
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if baselinePnL != "8" || len(scenarios) != 2 {
		t.Fatalf("unexpected result: baseline=%q scenarios=%+v", baselinePnL, scenarios)
	}
	if scenarios[0].RunID != stressA.RunID || scenarios[0].NetPnL != "8" ||
		scenarios[0].ResultFingerprint != strings.Repeat("b", 64) || !scenarios[0].Adverse {
		t.Fatalf("scenario values were not derived deterministically: %+v", scenarios[0])
	}
}

func TestExecutionStressEvidenceResolverRejectsNonAdverseOrChangedInputs(t *testing.T) {
	baseline := stressManifest(t, "baseline-run", "0", 0, 0)
	stressA := stressManifest(t, "stress-run-a", "0.001", 10, 10)
	stressB := stressManifest(t, "stress-run-b", "0.002", 20, 20)
	runs := executionStressRunStub{baseline.RunID: baseline, stressA.RunID: stressA, stressB.RunID: stressB}
	results := executionStressResultStub{
		baseline.RunID: {simulation: stressSimulation(baseline), fingerprint: strings.Repeat("a", 64)},
		stressA.RunID:  {simulation: stressSimulation(stressA), fingerprint: strings.Repeat("b", 64)},
		stressB.RunID:  {simulation: stressSimulation(stressB), fingerprint: strings.Repeat("c", 64)},
	}
	resolver, err := NewExecutionStressEvidenceResolver(runs, results)
	if err != nil {
		t.Fatal(err)
	}

	lessAdverse := stressManifest(t, "unchanged-costs", "0", 0, 0)
	runs[lessAdverse.RunID] = lessAdverse
	results[lessAdverse.RunID] = executionStressResultValue{simulation: stressSimulation(lessAdverse), fingerprint: strings.Repeat("d", 64)}
	if _, _, err := resolver.Resolve(context.Background(), baseline.RunID, []string{lessAdverse.RunID, stressB.RunID}); !errors.Is(err, ErrInvalidExecutionStressSources) {
		t.Fatalf("unchanged costs error=%v", err)
	}

	changed := stressManifest(t, "changed-inputs", "0.003", 30, 30)
	changed.Input.Portfolio.InitialCash = "20000"
	changed.InputFingerprint, err = backtest.FingerprintBacktestInput(changed.Input)
	if err != nil {
		t.Fatal(err)
	}
	runs[changed.RunID] = changed
	results[changed.RunID] = executionStressResultValue{simulation: stressSimulation(changed), fingerprint: strings.Repeat("e", 64)}
	if _, _, err := resolver.Resolve(context.Background(), baseline.RunID, []string{changed.RunID, stressB.RunID}); !errors.Is(err, ErrInvalidExecutionStressSources) {
		t.Fatalf("changed non-cost input error=%v", err)
	}
}

func TestExecutionStressEvidenceResolverRejectsUnfinishedAndTamperedResults(t *testing.T) {
	baseline := stressManifest(t, "baseline-run", "0", 0, 0)
	stressA := stressManifest(t, "stress-run-a", "0.001", 10, 10)
	stressB := stressManifest(t, "stress-run-b", "0.002", 20, 20)
	runs := executionStressRunStub{baseline.RunID: baseline, stressA.RunID: stressA, stressB.RunID: stressB}
	results := executionStressResultStub{
		baseline.RunID: {simulation: stressSimulation(baseline), fingerprint: strings.Repeat("a", 64)},
		stressA.RunID:  {simulation: stressSimulation(stressA), fingerprint: "not-a-digest"},
		stressB.RunID:  {simulation: stressSimulation(stressB), fingerprint: strings.Repeat("c", 64)},
	}
	resolver, err := NewExecutionStressEvidenceResolver(runs, results)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := resolver.Resolve(context.Background(), baseline.RunID, []string{stressA.RunID, stressB.RunID}); !errors.Is(err, ErrInvalidExecutionStressSources) {
		t.Fatalf("tampered result fingerprint error=%v", err)
	}
	stressA.Status = backtest.BacktestRunRunning
	runs[stressA.RunID] = stressA
	if _, _, err := resolver.Resolve(context.Background(), baseline.RunID, []string{stressA.RunID, stressB.RunID}); !errors.Is(err, ErrInvalidExecutionStressSources) {
		t.Fatalf("unfinished stress run error=%v", err)
	}
}

func TestExecutionStressEvidenceResolverRejectsDuplicateAndMissingRunIDs(t *testing.T) {
	baseline := stressManifest(t, "baseline-run", "0", 0, 0)
	stressA := stressManifest(t, "stress-run-a", "0.001", 10, 10)
	stressB := stressManifest(t, "stress-run-b", "0.002", 20, 20)
	resolver, err := NewExecutionStressEvidenceResolver(
		executionStressRunStub{baseline.RunID: baseline, stressA.RunID: stressA, stressB.RunID: stressB},
		executionStressResultStub{},
	)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := resolver.Resolve(context.Background(), baseline.RunID, []string{stressA.RunID, stressA.RunID}); !errors.Is(err, ErrInvalidExecutionStressSources) {
		t.Fatalf("duplicate ID error=%v", err)
	}
	if _, _, err := resolver.Resolve(context.Background(), baseline.RunID, []string{"missing-run", stressB.RunID}); !errors.Is(err, ErrInvalidExecutionStressSources) {
		t.Fatalf("missing run error=%v", err)
	}
}

var _ = domain.ExecutionStressScenario{}

type executionStressFinalTestBindingStub struct {
	runID            string
	inputFingerprint string
	err              error
}

func (s executionStressFinalTestBindingStub) GetFinalTestRunBinding(_ context.Context, _, _ string) (string, string, error) {
	return s.runID, s.inputFingerprint, s.err
}

type memoryExecutionStressArtifactRepository struct {
	value  domain.ExecutionStressEvidenceArtifact
	exists bool
}

func (m *memoryExecutionStressArtifactRepository) Store(_ context.Context, artifact domain.ExecutionStressEvidenceArtifact, _ time.Time) (bool, error) {
	if m.exists {
		if m.value.Fingerprint != artifact.Fingerprint {
			return false, errors.New("immutable conflict")
		}
		return false, nil
	}
	m.value, m.exists = artifact, true
	return true, nil
}

func (m *memoryExecutionStressArtifactRepository) Get(_ context.Context, experimentID, planFingerprint string) (domain.ExecutionStressEvidenceArtifact, error) {
	if !m.exists || m.value.ExperimentID != experimentID || m.value.Plan.Fingerprint != planFingerprint {
		return domain.ExecutionStressEvidenceArtifact{}, errors.New("not found")
	}
	return m.value, nil
}

func (m *memoryExecutionStressArtifactRepository) GetByBaselineRun(_ context.Context, experimentID, baselineRunID string) (domain.ExecutionStressEvidenceArtifact, error) {
	if !m.exists || m.value.ExperimentID != experimentID || m.value.Plan.BaselineRunID != baselineRunID {
		return domain.ExecutionStressEvidenceArtifact{}, errors.New("not found")
	}
	return m.value, nil
}

func TestExecutionStressEvidenceServicePersistsAndReresolvesM13Sources(t *testing.T) {
	baseline := stressManifest(t, "baseline-run", "0", 0, 0)
	stressA := stressManifest(t, "stress-run-a", "0.001", 10, 10)
	stressB := stressManifest(t, "stress-run-b", "0.002", 20, 20)
	runs := executionStressRunStub{baseline.RunID: baseline, stressA.RunID: stressA, stressB.RunID: stressB}
	results := executionStressResultStub{
		baseline.RunID: {simulation: stressSimulation(baseline), fingerprint: strings.Repeat("a", 64)},
		stressA.RunID:  {simulation: stressSimulation(stressA), fingerprint: strings.Repeat("b", 64)},
		stressB.RunID:  {simulation: stressSimulation(stressB), fingerprint: strings.Repeat("c", 64)},
	}
	resolver, err := NewExecutionStressEvidenceResolver(runs, results)
	if err != nil {
		t.Fatal(err)
	}
	repository := &memoryExecutionStressArtifactRepository{}
	service, err := NewExecutionStressEvidenceService(resolver, repository, executionStressFinalTestBindingStub{
		runID: baseline.RunID, inputFingerprint: baseline.InputFingerprint,
	})
	if err != nil {
		t.Fatal(err)
	}
	createdAt := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)
	artifact, created, err := service.Store(context.Background(), "00000000-0000-4000-8000-000000000001", "protocol-fingerprint", []string{stressB.RunID, stressA.RunID}, createdAt)
	if err != nil || !created {
		t.Fatalf("Store=(created %v, err %v)", created, err)
	}
	verified, err := service.GetVerified(context.Background(), artifact.ExperimentID, "protocol-fingerprint", artifact.Plan.Fingerprint)
	if err != nil {
		t.Fatalf("GetVerified: %v", err)
	}
	if verified.Fingerprint != artifact.Fingerprint {
		t.Fatal("verified artifact fingerprint changed")
	}
	verifiedForProtocol, err := service.GetVerifiedForProtocol(context.Background(), artifact.ExperimentID, "protocol-fingerprint")
	if err != nil || verifiedForProtocol.Fingerprint != artifact.Fingerprint {
		t.Fatalf("GetVerifiedForProtocol=(%+v,%v)", verifiedForProtocol, err)
	}

	changed := stressManifest(t, "stress-run-a", "0.003", 30, 30)
	runs[changed.RunID] = changed
	if _, err := service.GetVerified(context.Background(), artifact.ExperimentID, "protocol-fingerprint", artifact.Plan.Fingerprint); err == nil {
		t.Fatal("source drift must invalidate persisted evidence")
	}
}
