package experiment

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/Fatih918/crypto-tools/internal/backtest"
	domain "github.com/Fatih918/crypto-tools/internal/experiment"
	"github.com/Fatih918/crypto-tools/internal/platform/database"
)

type comparisonRunReader interface {
	Get(context.Context, string) (backtest.BacktestRunManifest, error)
}

type comparisonResultReader interface {
	GetWithFingerprint(context.Context, string) (backtest.PortfolioSimulationResult, backtest.PerformanceMetrics, string, error)
}

type comparisonFinalEvidenceReader interface {
	Get(context.Context, string) (database.TestPartitionEvidenceArtifact, error)
}

type comparisonWalkForwardEvidenceReader interface {
	Get(context.Context, string) (database.WalkForwardWindowTestEvidenceArtifact, error)
}

type comparisonReportWriter interface {
	Store(context.Context, string, domain.ResearchComparisonReportArtifact, time.Time) (bool, error)
}

type ComparisonEvidenceKind string

const (
	ComparisonFinalTestEvidence   ComparisonEvidenceKind = "final_test"
	ComparisonWalkForwardEvidence ComparisonEvidenceKind = "walk_forward_window_test"
)

type ComparisonEvidenceReference struct {
	Kind ComparisonEvidenceKind `json:"kind"`
	ID   string                 `json:"id"`
}

type AssembleResearchComparisonRequest struct {
	ExperimentID string
	Sources      []ComparisonEvidenceReference
}

type AssembleResearchComparisonResult struct {
	Artifact domain.ResearchComparisonReportArtifact
	Created  bool
}

// ResearchComparisonAssembler resolves only persisted source identifiers. All
// metrics and compatibility dimensions are reconstructed from integrity-checked
// repositories; callers cannot submit metrics, fingerprints, or identities.
type ResearchComparisonAssembler struct {
	runs                comparisonRunReader
	results             comparisonResultReader
	finalEvidence       comparisonFinalEvidenceReader
	walkForwardEvidence comparisonWalkForwardEvidenceReader
	reports             comparisonReportWriter
	now                 func() time.Time
}

func NewResearchComparisonAssembler(
	runs comparisonRunReader,
	results comparisonResultReader,
	finalEvidence comparisonFinalEvidenceReader,
	walkForwardEvidence comparisonWalkForwardEvidenceReader,
	reports comparisonReportWriter,
) (*ResearchComparisonAssembler, error) {
	if runs == nil || results == nil || finalEvidence == nil || walkForwardEvidence == nil || reports == nil {
		return nil, errors.New("all verified comparison repositories are required")
	}
	return &ResearchComparisonAssembler{
		runs: runs, results: results, finalEvidence: finalEvidence,
		walkForwardEvidence: walkForwardEvidence, reports: reports,
		now: func() time.Time { return time.Now().UTC() },
	}, nil
}

func (a *ResearchComparisonAssembler) Assemble(
	ctx context.Context,
	request AssembleResearchComparisonRequest,
) (AssembleResearchComparisonResult, error) {
	if a == nil || a.runs == nil || a.results == nil || a.reports == nil {
		return AssembleResearchComparisonResult{}, errors.New("research comparison assembler is not initialized")
	}
	if request.ExperimentID == "" || len(request.Sources) < 2 {
		return AssembleResearchComparisonResult{}, errors.New("experiment ID and at least two evidence sources are required")
	}

	seen := make(map[string]struct{}, len(request.Sources))
	var identity domain.ResearchComparisonIdentity
	metricsSources := make([]domain.ResearchComparisonMetricsSource, 0, len(request.Sources))

	for index, ref := range request.Sources {
		if ref.ID == "" {
			return AssembleResearchComparisonResult{}, fmt.Errorf("source %d has no evidence ID", index)
		}

		var runID, inputFingerprint, resultFingerprint, evidenceFingerprint string
		switch ref.Kind {
		case ComparisonFinalTestEvidence:
			evidence, err := a.finalEvidence.Get(ctx, ref.ID)
			if err != nil {
				return AssembleResearchComparisonResult{}, fmt.Errorf("resolve final-test evidence %s: %w", ref.ID, err)
			}
			if evidence.ExperimentID != request.ExperimentID {
				return AssembleResearchComparisonResult{}, fmt.Errorf("final-test evidence %s belongs to another experiment", ref.ID)
			}
			runID, inputFingerprint, resultFingerprint, evidenceFingerprint =
				evidence.BacktestRunID, evidence.InputFingerprint, evidence.ResultFingerprint, evidence.SHA256
		case ComparisonWalkForwardEvidence:
			evidence, err := a.walkForwardEvidence.Get(ctx, ref.ID)
			if err != nil {
				return AssembleResearchComparisonResult{}, fmt.Errorf("resolve walk-forward evidence %s: %w", ref.ID, err)
			}
			if evidence.ExperimentID != request.ExperimentID {
				return AssembleResearchComparisonResult{}, fmt.Errorf("walk-forward evidence %s belongs to another experiment", ref.ID)
			}
			runID, inputFingerprint, resultFingerprint, evidenceFingerprint =
				evidence.BacktestRunID, evidence.InputFingerprint, evidence.ResultFingerprint, evidence.SHA256
		default:
			return AssembleResearchComparisonResult{}, fmt.Errorf("source %d has unsupported evidence kind %q", index, ref.Kind)
		}

		if _, duplicate := seen[runID]; duplicate {
			return AssembleResearchComparisonResult{}, fmt.Errorf("duplicate comparison run %q", runID)
		}
		seen[runID] = struct{}{}

		manifest, err := a.runs.Get(ctx, runID)
		if err != nil {
			return AssembleResearchComparisonResult{}, fmt.Errorf("resolve backtest manifest %s: %w", runID, err)
		}
		if manifest.RunID != runID {
			return AssembleResearchComparisonResult{}, fmt.Errorf("backtest manifest identity does not match requested run %s", runID)
		}
		if manifest.Status != backtest.BacktestRunSucceeded {
			return AssembleResearchComparisonResult{}, fmt.Errorf("backtest run %s is not succeeded", runID)
		}
		if manifest.InputFingerprint != inputFingerprint {
			return AssembleResearchComparisonResult{}, fmt.Errorf("evidence input fingerprint does not match run %s", runID)
		}

		_, metrics, actualResultFingerprint, err := a.results.GetWithFingerprint(ctx, runID)
		if err != nil {
			return AssembleResearchComparisonResult{}, fmt.Errorf("integrity-read backtest result %s: %w", runID, err)
		}
		if actualResultFingerprint != resultFingerprint {
			return AssembleResearchComparisonResult{}, fmt.Errorf("evidence result fingerprint does not match run %s", runID)
		}

		runIdentity, err := researchComparisonIdentityFromManifest(manifest)
		if err != nil {
			return AssembleResearchComparisonResult{}, fmt.Errorf("derive comparison identity for %s: %w", runID, err)
		}
		if index == 0 {
			identity = runIdentity
		} else if identity != runIdentity {
			return AssembleResearchComparisonResult{}, fmt.Errorf("run %s is incompatible with the comparison cohort", runID)
		}

		identityFingerprint, err := identity.Fingerprint()
		if err != nil {
			return AssembleResearchComparisonResult{}, err
		}
		source := domain.ResearchComparisonSource{
			SourceID: runID, IdentityFingerprint: identityFingerprint,
			InputFingerprint: inputFingerprint, ResultFingerprint: resultFingerprint,
			EvidenceFingerprint: evidenceFingerprint,
		}
		metricsSources = append(metricsSources, domain.ResearchComparisonMetricsSource{Source: source, Metrics: metrics})
	}

	refs := make([]domain.ResearchComparisonSource, 0, len(metricsSources))
	for _, source := range metricsSources {
		refs = append(refs, source.Source)
	}
	cohort, err := domain.BuildResearchComparisonCohort(identity, refs)
	if err != nil {
		return AssembleResearchComparisonResult{}, fmt.Errorf("build verified comparison cohort: %w", err)
	}
	artifact, err := domain.BuildResearchComparisonReportArtifact(identity, cohort, metricsSources)
	if err != nil {
		return AssembleResearchComparisonResult{}, fmt.Errorf("build comparison report artifact: %w", err)
	}

	createdAt := a.now().UTC()
	created, err := a.reports.Store(ctx, request.ExperimentID, artifact, createdAt)
	if err != nil {
		return AssembleResearchComparisonResult{}, fmt.Errorf("persist immutable comparison report: %w", err)
	}
	return AssembleResearchComparisonResult{Artifact: artifact, Created: created}, nil
}

func researchComparisonIdentityFromManifest(manifest backtest.BacktestRunManifest) (domain.ResearchComparisonIdentity, error) {
	input := manifest.Input
	scopes := append([]backtest.InstrumentScope(nil), input.Scopes...)
	sort.Slice(scopes, func(i, j int) bool {
		if scopes[i].InstrumentID != scopes[j].InstrumentID {
			return scopes[i].InstrumentID < scopes[j].InstrumentID
		}
		if scopes[i].VenueID != scopes[j].VenueID {
			return scopes[i].VenueID < scopes[j].VenueID
		}
		if scopes[i].MarketType != scopes[j].MarketType {
			return scopes[i].MarketType < scopes[j].MarketType
		}
		return scopes[i].Timeframe < scopes[j].Timeframe
	})

	scopeFingerprint, err := comparisonFingerprint(scopes)
	if err != nil {
		return domain.ResearchComparisonIdentity{}, err
	}
	universeFingerprint, err := comparisonFingerprint(input.UniversePolicy)
	if err != nil {
		return domain.ResearchComparisonIdentity{}, err
	}
	executionFingerprint, err := comparisonFingerprint(input.Execution)
	if err != nil {
		return domain.ResearchComparisonIdentity{}, err
	}
	costFingerprint, err := comparisonFingerprint(struct {
		Trading backtest.TradingCostPolicy
		Carry   backtest.CarryCostPolicy
	}{input.TradingCosts, input.CarryCosts})
	if err != nil {
		return domain.ResearchComparisonIdentity{}, err
	}
	portfolioFingerprint, err := comparisonFingerprint(input.Portfolio)
	if err != nil {
		return domain.ResearchComparisonIdentity{}, err
	}

	identity := domain.ResearchComparisonIdentity{
		Strategy: input.Strategy.Identity, ImplementationID: input.Strategy.ImplementationID,
		DatasetFingerprint: input.Dataset.Fingerprint, ScopeFingerprint: scopeFingerprint,
		UniversePolicyFingerprint: universeFingerprint, ExecutionFingerprint: executionFingerprint,
		CostFingerprint: costFingerprint, PortfolioFingerprint: portfolioFingerprint,
		EngineVersion: input.EngineVersion, MetricPolicy: input.Performance,
	}
	return identity, identity.Validate()
}

func comparisonFingerprint(value any) (string, error) {
	payload, err := json.Marshal(value)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(payload)
	return hex.EncodeToString(sum[:]), nil
}
