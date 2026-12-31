package experiment

import (
	"context"
	"errors"
	"fmt"
	"math/big"
	"reflect"
	"sort"
	"strings"
	"time"

	"github.com/Fatih918/crypto-tools/internal/backtest"
	domain "github.com/Fatih918/crypto-tools/internal/experiment"
)

var ErrInvalidExecutionStressSources = errors.New("invalid execution stress source evidence")

type executionStressRunReader interface {
	Get(context.Context, string) (backtest.BacktestRunManifest, error)
}

type executionStressResultReader interface {
	GetWithFingerprint(context.Context, string) (backtest.PortfolioSimulationResult, backtest.PerformanceMetrics, string, error)
}

// ExecutionStressEvidenceResolver accepts only immutable M13 runs. It verifies
// every run/result through their repositories and derives scenario values; no
// caller-supplied PnL or fingerprints enter the resulting evidence.
type ExecutionStressEvidenceResolver struct {
	runs    executionStressRunReader
	results executionStressResultReader
}

func NewExecutionStressEvidenceResolver(
	runs executionStressRunReader,
	results executionStressResultReader,
) (*ExecutionStressEvidenceResolver, error) {
	if runs == nil || results == nil {
		return nil, errors.New("M13 run and result repositories are required")
	}
	return &ExecutionStressEvidenceResolver{runs: runs, results: results}, nil
}

func (r *ExecutionStressEvidenceResolver) Resolve(
	ctx context.Context,
	baselineRunID string,
	stressRunIDs []string,
) (string, []domain.ExecutionStressScenario, error) {
	if r == nil || r.runs == nil || r.results == nil ||
		strings.TrimSpace(baselineRunID) != baselineRunID || baselineRunID == "" {
		return "", nil, ErrInvalidExecutionStressSources
	}
	if len(stressRunIDs) < 2 || len(stressRunIDs) > 16 {
		return "", nil, fmt.Errorf("%w: require 2..16 stress run IDs", ErrInvalidExecutionStressSources)
	}
	baseline, err := r.runs.Get(ctx, baselineRunID)
	if err != nil {
		return "", nil, fmt.Errorf("%w: resolve baseline run: %v", ErrInvalidExecutionStressSources, err)
	}
	if baseline.RunID != baselineRunID || baseline.Validate() != nil || baseline.Status != backtest.BacktestRunSucceeded {
		return "", nil, fmt.Errorf("%w: baseline run is not succeeded", ErrInvalidExecutionStressSources)
	}
	baselineSimulation, _, baselineResultFingerprint, err := r.results.GetWithFingerprint(ctx, baselineRunID)
	if err != nil {
		return "", nil, fmt.Errorf("%w: integrity-read baseline result: %v", ErrInvalidExecutionStressSources, err)
	}
	if !isStressSHA256(baselineResultFingerprint) || baselineSimulation.Validate() != nil ||
		baselineSimulation.RunID != baseline.RunID ||
		baselineSimulation.DatasetFingerprint != baseline.Input.Dataset.Fingerprint ||
		!reflect.DeepEqual(baselineSimulation.TradingCosts, baseline.Input.TradingCosts) ||
		!reflect.DeepEqual(baselineSimulation.CarryCosts, baseline.Input.CarryCosts) {
		return "", nil, fmt.Errorf("%w: baseline result identity mismatch", ErrInvalidExecutionStressSources)
	}
	nonCostFingerprint, err := domain.FingerprintNonCostBacktestInputs(baseline.Input)
	if err != nil {
		return "", nil, fmt.Errorf("%w: fingerprint baseline non-cost inputs: %v", ErrInvalidExecutionStressSources, err)
	}
	baselineCosts := baseline.Input.TradingCosts
	if err := baselineCosts.Validate(); err != nil {
		return "", nil, fmt.Errorf("%w: invalid baseline cost policy: %v", ErrInvalidExecutionStressSources, err)
	}

	ids := append([]string(nil), stressRunIDs...)
	sort.Strings(ids)
	seen := make(map[string]struct{}, len(ids))
	scenarios := make([]domain.ExecutionStressScenario, 0, len(ids))
	for _, runID := range ids {
		if strings.TrimSpace(runID) != runID || runID == "" || runID == baselineRunID {
			return "", nil, fmt.Errorf("%w: invalid or baseline stress run ID", ErrInvalidExecutionStressSources)
		}
		if _, exists := seen[runID]; exists {
			return "", nil, fmt.Errorf("%w: duplicate stress run ID", ErrInvalidExecutionStressSources)
		}
		seen[runID] = struct{}{}
		run, err := r.runs.Get(ctx, runID)
		if err != nil {
			return "", nil, fmt.Errorf("%w: resolve stress run %s: %v", ErrInvalidExecutionStressSources, runID, err)
		}
		if run.RunID != runID || run.Validate() != nil || run.Status != backtest.BacktestRunSucceeded {
			return "", nil, fmt.Errorf("%w: stress run %s is not succeeded", ErrInvalidExecutionStressSources, runID)
		}
		candidateNonCost, err := domain.FingerprintNonCostBacktestInputs(run.Input)
		if err != nil || candidateNonCost != nonCostFingerprint {
			return "", nil, fmt.Errorf("%w: stress run %s changes non-cost assumptions", ErrInvalidExecutionStressSources, runID)
		}
		if !strictlyMoreAdverseTradingCosts(run.Input.TradingCosts, baselineCosts) {
			return "", nil, fmt.Errorf("%w: stress run %s does not increase at least one cost dimension without reducing another", ErrInvalidExecutionStressSources, runID)
		}
		if run.Input.Execution.IntrabarCollisionRule != "stop_first" {
			return "", nil, fmt.Errorf("%w: stress run %s does not use stop-first collision handling", ErrInvalidExecutionStressSources, runID)
		}
		simulation, _, resultFingerprint, err := r.results.GetWithFingerprint(ctx, runID)
		if err != nil {
			return "", nil, fmt.Errorf("%w: integrity-read stress result %s: %v", ErrInvalidExecutionStressSources, runID, err)
		}
		if simulation.Validate() != nil || simulation.RunID != run.RunID || simulation.DatasetFingerprint != run.Input.Dataset.Fingerprint ||
			!reflect.DeepEqual(simulation.TradingCosts, run.Input.TradingCosts) ||
			!reflect.DeepEqual(simulation.CarryCosts, run.Input.CarryCosts) {
			return "", nil, fmt.Errorf("%w: stress result %s identity mismatch", ErrInvalidExecutionStressSources, runID)
		}
		if !isStressSHA256(resultFingerprint) {
			return "", nil, fmt.Errorf("%w: stress result %s has invalid verified fingerprint", ErrInvalidExecutionStressSources, runID)
		}
		scenarioPnL := stressNetPnL(simulation.Trades)
		if scenarioPnL == "" {
			return "", nil, fmt.Errorf("%w: stress run %s contains invalid realized net PnL", ErrInvalidExecutionStressSources, runID)
		}
		costFingerprint, err := domain.FingerprintTradingCostPolicy(run.Input.TradingCosts)
		if err != nil {
			return "", nil, fmt.Errorf("%w: fingerprint stress cost policy: %v", ErrInvalidExecutionStressSources, err)
		}
		scenarios = append(scenarios, domain.ExecutionStressScenario{
			ID: runID, RunID: runID, InputFingerprint: run.InputFingerprint,
			ResultFingerprint: resultFingerprint, NonCostInputFingerprint: nonCostFingerprint,
			CostPolicyFingerprint: costFingerprint, NetPnL: scenarioPnL,
			Adverse: true, AmbiguousOHLCRule: run.Input.Execution.IntrabarCollisionRule,
		})
	}
	baselinePnL := stressNetPnL(baselineSimulation.Trades)
	if baselinePnL == "" {
		return "", nil, fmt.Errorf("%w: baseline run contains invalid realized net PnL", ErrInvalidExecutionStressSources)
	}
	return baselinePnL, scenarios, nil
}

func strictlyMoreAdverseTradingCosts(candidate, baseline backtest.TradingCostPolicy) bool {
	if candidate.Validate() != nil || baseline.Validate() != nil {
		return false
	}
	candidateFee, okCandidate := new(big.Rat).SetString(candidate.FeeRate)
	baselineFee, okBaseline := new(big.Rat).SetString(baseline.FeeRate)
	if !okCandidate || !okBaseline || candidateFee.Cmp(baselineFee) < 0 ||
		candidate.SpreadBPS < baseline.SpreadBPS || candidate.SlippageBPS < baseline.SlippageBPS {
		return false
	}
	return candidateFee.Cmp(baselineFee) > 0 ||
		candidate.SpreadBPS > baseline.SpreadBPS ||
		candidate.SlippageBPS > baseline.SlippageBPS
}

func stressNetPnL(trades []backtest.TradeRecord) string {
	total := new(big.Rat)
	for _, trade := range trades {
		value, ok := new(big.Rat).SetString(trade.NetPnL)
		if !ok {
			return ""
		}
		total.Add(total, value)
	}
	formatted := total.FloatString(18)
	formatted = strings.TrimRight(strings.TrimRight(formatted, "0"), ".")
	if formatted == "" || formatted == "-0" {
		return "0"
	}
	return formatted
}

func isStressSHA256(value string) bool {
	if len(value) != 64 {
		return false
	}
	for _, char := range value {
		if !(char >= '0' && char <= '9') && !(char >= 'a' && char <= 'f') {
			return false
		}
	}
	return true
}

// ResolveArtifact reconstructs a complete stress artifact from the immutable
// run selection and integrity-verifying M13 repositories.
func (r *ExecutionStressEvidenceResolver) ResolveArtifact(
	ctx context.Context,
	experimentID string,
	plan domain.ExecutionStressPlan,
) (domain.ExecutionStressEvidenceArtifact, error) {
	if r == nil || r.runs == nil || r.results == nil {
		return domain.ExecutionStressEvidenceArtifact{}, ErrInvalidExecutionStressSources
	}
	if err := plan.Validate(); err != nil {
		return domain.ExecutionStressEvidenceArtifact{}, fmt.Errorf("%w: invalid selection plan: %v", ErrInvalidExecutionStressSources, err)
	}
	baseline, err := r.runs.Get(ctx, plan.BaselineRunID)
	if err != nil || baseline.RunID != plan.BaselineRunID || baseline.Validate() != nil || baseline.Status != backtest.BacktestRunSucceeded {
		return domain.ExecutionStressEvidenceArtifact{}, fmt.Errorf("%w: resolve succeeded baseline run", ErrInvalidExecutionStressSources)
	}
	simulation, _, resultFingerprint, err := r.results.GetWithFingerprint(ctx, plan.BaselineRunID)
	if err != nil || !isStressSHA256(resultFingerprint) || simulation.Validate() != nil ||
		simulation.RunID != baseline.RunID || simulation.DatasetFingerprint != baseline.Input.Dataset.Fingerprint ||
		!reflect.DeepEqual(simulation.TradingCosts, baseline.Input.TradingCosts) ||
		!reflect.DeepEqual(simulation.CarryCosts, baseline.Input.CarryCosts) {
		return domain.ExecutionStressEvidenceArtifact{}, fmt.Errorf("%w: integrity-read baseline result", ErrInvalidExecutionStressSources)
	}
	nonCostFingerprint, err := domain.FingerprintNonCostBacktestInputs(baseline.Input)
	if err != nil {
		return domain.ExecutionStressEvidenceArtifact{}, fmt.Errorf("%w: fingerprint baseline non-cost inputs: %v", ErrInvalidExecutionStressSources, err)
	}
	costFingerprint, err := domain.FingerprintTradingCostPolicy(baseline.Input.TradingCosts)
	if err != nil {
		return domain.ExecutionStressEvidenceArtifact{}, fmt.Errorf("%w: fingerprint baseline cost policy: %v", ErrInvalidExecutionStressSources, err)
	}
	baselinePnL, scenarios, err := r.Resolve(ctx, plan.BaselineRunID, plan.StressRunIDs)
	if err != nil {
		return domain.ExecutionStressEvidenceArtifact{}, err
	}
	artifact, err := domain.BuildExecutionStressEvidenceArtifact(
		experimentID, plan, baseline.InputFingerprint, resultFingerprint, nonCostFingerprint, costFingerprint, baselinePnL, scenarios,
	)
	if err != nil {
		return domain.ExecutionStressEvidenceArtifact{}, fmt.Errorf("%w: build verified stress evidence: %v", ErrInvalidExecutionStressSources, err)
	}
	return artifact, nil
}

type executionStressArtifactRepository interface {
	Store(context.Context, domain.ExecutionStressEvidenceArtifact, time.Time) (bool, error)
	Get(context.Context, string, string) (domain.ExecutionStressEvidenceArtifact, error)
	GetByBaselineRun(context.Context, string, string) (domain.ExecutionStressEvidenceArtifact, error)
}

type executionStressFinalTestBindingReader interface {
	GetFinalTestRunBinding(context.Context, string, string) (string, string, error)
}

// ExecutionStressEvidenceService persists and re-resolves stress artifacts.
// The repository's digest protects stored bytes; source re-resolution protects
// the claim that those bytes still match immutable M13 records.
type ExecutionStressEvidenceService struct {
	resolver   *ExecutionStressEvidenceResolver
	artifacts  executionStressArtifactRepository
	finalTests executionStressFinalTestBindingReader
}

func NewExecutionStressEvidenceService(
	resolver *ExecutionStressEvidenceResolver,
	artifacts executionStressArtifactRepository,
	finalTests executionStressFinalTestBindingReader,
) (*ExecutionStressEvidenceService, error) {
	if resolver == nil || artifacts == nil || finalTests == nil {
		return nil, errors.New("execution stress resolver, artifact repository, and final-test source reader are required")
	}
	return &ExecutionStressEvidenceService{resolver: resolver, artifacts: artifacts, finalTests: finalTests}, nil
}

func (s *ExecutionStressEvidenceService) Store(
	ctx context.Context, experimentID, protocolFingerprint string, stressRunIDs []string, createdAt time.Time,
) (domain.ExecutionStressEvidenceArtifact, bool, error) {
	if s == nil || s.resolver == nil || s.artifacts == nil || s.finalTests == nil {
		return domain.ExecutionStressEvidenceArtifact{}, false, ErrInvalidExecutionStressSources
	}
	baselineRunID, finalTestInputFingerprint, err := s.finalTests.GetFinalTestRunBinding(ctx, experimentID, protocolFingerprint)
	if err != nil {
		return domain.ExecutionStressEvidenceArtifact{}, false, fmt.Errorf("%w: resolve protocol final-test run: %v", ErrInvalidExecutionStressSources, err)
	}
	plan, err := domain.BuildExecutionStressPlan(baselineRunID, stressRunIDs)
	if err != nil {
		return domain.ExecutionStressEvidenceArtifact{}, false, err
	}
	artifact, err := s.resolver.ResolveArtifact(ctx, experimentID, plan)
	if err != nil {
		return domain.ExecutionStressEvidenceArtifact{}, false, err
	}
	if artifact.BaselineInputFingerprint != finalTestInputFingerprint {
		return domain.ExecutionStressEvidenceArtifact{}, false, fmt.Errorf("%w: baseline input differs from protocol final-test manifest", ErrInvalidExecutionStressSources)
	}
	created, err := s.artifacts.Store(ctx, artifact, createdAt)
	if err != nil {
		return domain.ExecutionStressEvidenceArtifact{}, false, err
	}
	return artifact, created, nil
}

// GetVerifiedForProtocol returns the unique stress artifact bound to the
// persisted final-test run, then re-resolves every M13 source before exposing it.
func (s *ExecutionStressEvidenceService) GetVerifiedForProtocol(
	ctx context.Context, experimentID, protocolFingerprint string,
) (domain.ExecutionStressEvidenceArtifact, error) {
	if s == nil || s.resolver == nil || s.artifacts == nil || s.finalTests == nil {
		return domain.ExecutionStressEvidenceArtifact{}, ErrInvalidExecutionStressSources
	}
	baselineRunID, inputFingerprint, err := s.finalTests.GetFinalTestRunBinding(ctx, experimentID, protocolFingerprint)
	if err != nil {
		return domain.ExecutionStressEvidenceArtifact{}, fmt.Errorf("%w: resolve protocol final-test run: %v", ErrInvalidExecutionStressSources, err)
	}
	stored, err := s.artifacts.GetByBaselineRun(ctx, experimentID, baselineRunID)
	if err != nil {
		return domain.ExecutionStressEvidenceArtifact{}, err
	}
	if stored.Plan.BaselineRunID != baselineRunID || stored.BaselineInputFingerprint != inputFingerprint {
		return domain.ExecutionStressEvidenceArtifact{}, fmt.Errorf("%w: stress artifact baseline differs from protocol final-test binding", ErrInvalidExecutionStressSources)
	}
	return s.GetVerified(ctx, experimentID, protocolFingerprint, stored.Plan.Fingerprint)
}

func (s *ExecutionStressEvidenceService) GetVerified(
	ctx context.Context, experimentID, protocolFingerprint, planFingerprint string,
) (domain.ExecutionStressEvidenceArtifact, error) {
	if s == nil || s.resolver == nil || s.artifacts == nil || s.finalTests == nil {
		return domain.ExecutionStressEvidenceArtifact{}, ErrInvalidExecutionStressSources
	}
	stored, err := s.artifacts.Get(ctx, experimentID, planFingerprint)
	if err != nil {
		return domain.ExecutionStressEvidenceArtifact{}, err
	}
	baselineRunID, finalTestInputFingerprint, err := s.finalTests.GetFinalTestRunBinding(ctx, experimentID, protocolFingerprint)
	if err != nil || stored.Plan.BaselineRunID != baselineRunID || stored.BaselineInputFingerprint != finalTestInputFingerprint {
		return domain.ExecutionStressEvidenceArtifact{}, fmt.Errorf("%w: stored baseline is not the protocol final-test run", ErrInvalidExecutionStressSources)
	}
	expected, err := s.resolver.ResolveArtifact(ctx, experimentID, stored.Plan)
	if err != nil {
		return domain.ExecutionStressEvidenceArtifact{}, err
	}
	if !reflect.DeepEqual(stored, expected) {
		return domain.ExecutionStressEvidenceArtifact{}, fmt.Errorf("%w: persisted stress evidence differs from M13 source reconstruction", ErrInvalidExecutionStressSources)
	}
	return stored, nil
}
