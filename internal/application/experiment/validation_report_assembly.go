package experiment

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/Fatih918/crypto-tools/internal/backtest"
	domain "github.com/Fatih918/crypto-tools/internal/experiment"
	"github.com/Fatih918/crypto-tools/internal/platform/database"
)

type validationReportProtocolReader interface {
	GetProtocol(context.Context, string, string) (domain.ValidationProtocol, error)
}
type validationReportEvaluationReader interface {
	ListManifests(context.Context, string, string) ([]domain.ValidationEvaluationManifest, error)
	ListAttempts(context.Context, string, string) ([]domain.ValidationEvaluationAttempt, error)
	GetRunBinding(context.Context, string, string) (database.ValidationEvaluationRunBinding, error)
}
type validationReportRunReader interface {
	Get(context.Context, string) (backtest.BacktestRunManifest, error)
}
type validationReportResultReader interface {
	GetWithFingerprint(context.Context, string) (backtest.PortfolioSimulationResult, backtest.PerformanceMetrics, string, error)
}
type validationReportWriter interface {
	Store(context.Context, string, domain.ValidationReportArtifact, time.Time) (bool, error)
}
type validationReportUncertaintyReader interface {
	GetOrBuild(context.Context, string, string, domain.ValidationUncertaintyPolicy, time.Time) (domain.ValidationUncertaintyArtifact, bool, error)
}
type validationReportStressEvidenceReader interface {
	GetVerifiedForProtocol(context.Context, string, string) (domain.ExecutionStressEvidenceArtifact, error)
}
type validationReportMultipleTestingReader interface {
	GetForProtocol(context.Context, string, domain.ValidationProtocol) (domain.MultipleTestingEvidence, error)
}

type ValidationReportAssembler struct {
	protocols       validationReportProtocolReader
	evaluations     validationReportEvaluationReader
	runs            validationReportRunReader
	results         validationReportResultReader
	uncertainties   validationReportUncertaintyReader
	stressEvidence  validationReportStressEvidenceReader
	multipleTesting validationReportMultipleTestingReader
	reports         validationReportWriter
}

type AssembleValidationReportResult struct {
	Artifact domain.ValidationReportArtifact
	Created  bool
}

func NewValidationReportAssembler(
	protocols validationReportProtocolReader,
	evaluations validationReportEvaluationReader,
	runs validationReportRunReader,
	results validationReportResultReader,
	uncertainties validationReportUncertaintyReader,
	stressEvidence validationReportStressEvidenceReader,
	multipleTesting validationReportMultipleTestingReader,
	reports validationReportWriter,
) (*ValidationReportAssembler, error) {
	if protocols == nil || evaluations == nil || runs == nil || results == nil || uncertainties == nil || stressEvidence == nil || multipleTesting == nil || reports == nil {
		return nil, errors.New("validation protocol, evaluation, run, result, uncertainty, stress-evidence, trial-lineage, and report repositories are required")
	}
	return &ValidationReportAssembler{protocols: protocols, evaluations: evaluations, runs: runs, results: results, uncertainties: uncertainties, stressEvidence: stressEvidence, multipleTesting: multipleTesting, reports: reports}, nil
}

// Assemble reconstructs the report from immutable protocol/evaluation records
// and integrity-verifying M13 sources. Uncertainty is exposed only after its
// final-test artifact is persisted and re-resolved. Robustness is assembled
// from the protocol final-test run and verified stress evidence; unavailable
// universe/trial lineage remains explicitly incomplete.
func (a *ValidationReportAssembler) Assemble(ctx context.Context, experimentID, protocolFingerprint string) (AssembleValidationReportResult, error) {
	if a == nil || a.protocols == nil || a.evaluations == nil || a.runs == nil || a.results == nil || a.uncertainties == nil || a.stressEvidence == nil || a.multipleTesting == nil || a.reports == nil {
		return AssembleValidationReportResult{}, errors.New("validation report assembler is not initialized")
	}
	protocol, err := a.protocols.GetProtocol(ctx, experimentID, protocolFingerprint)
	if err != nil {
		return AssembleValidationReportResult{}, fmt.Errorf("integrity-read validation protocol: %w", err)
	}
	manifests, err := a.evaluations.ListManifests(ctx, experimentID, protocolFingerprint)
	if err != nil {
		return AssembleValidationReportResult{}, fmt.Errorf("integrity-read validation manifests: %w", err)
	}
	persistedByID := make(map[string]domain.ValidationEvaluationManifest, len(manifests))
	for _, persisted := range manifests {
		if err := persisted.Validate(protocol); err != nil {
			return AssembleValidationReportResult{}, fmt.Errorf("validate evaluation manifest %s: %w", persisted.EvaluationID, err)
		}
		if _, exists := persistedByID[persisted.EvaluationID]; exists {
			return AssembleValidationReportResult{}, fmt.Errorf("%w: duplicate persisted evaluation manifest", database.ErrInvalidValidationRecord)
		}
		persistedByID[persisted.EvaluationID] = persisted
	}

	type declaration struct {
		role domain.ValidationWindowRole
		id   string
	}
	declarations := []declaration{
		{role: domain.ValidationRoleDevelopment, id: protocol.Development.ID},
		{role: domain.ValidationRoleValidation, id: protocol.Validation.ID},
	}
	for _, window := range protocol.WalkForward {
		declarations = append(declarations,
			declaration{role: domain.ValidationRoleWalkForwardTrain, id: window.ID},
			declaration{role: domain.ValidationRoleWalkForwardValidation, id: window.ID},
			declaration{role: domain.ValidationRoleWalkForwardTest, id: window.ID},
		)
	}
	declarations = append(declarations, declaration{role: domain.ValidationRoleFinalTest, id: protocol.FinalTest.ID})

	items := make([]domain.ValidationReportEvaluation, 0, len(declarations))
	seen := make(map[string]struct{}, len(declarations))
	for _, declared := range declarations {
		expected, err := domain.BuildValidationEvaluationManifest(protocol, declared.role, declared.id)
		if err != nil {
			return AssembleValidationReportResult{}, fmt.Errorf("derive protocol evaluation %s/%s: %w", declared.role, declared.id, err)
		}
		manifest := expected
		sources := []domain.ValidationReportSourceReference(nil)
		if persisted, ok := persistedByID[expected.EvaluationID]; ok {
			manifest = persisted
			sources = append(sources, domain.ValidationReportSourceReference{
				Kind: "validation_manifest", ID: manifest.EvaluationID, Fingerprint: manifest.Fingerprint,
			})
			seen[manifest.EvaluationID] = struct{}{}
		}
		persistedManifest := false
		if _, ok := persistedByID[manifest.EvaluationID]; ok {
			persistedManifest = true
		}
		attempts := []domain.ValidationEvaluationAttempt(nil)
		if persistedManifest {
			attempts, err = a.evaluations.ListAttempts(ctx, experimentID, manifest.EvaluationID)
			if err != nil {
				return AssembleValidationReportResult{}, fmt.Errorf("integrity-read attempts for %s: %w", manifest.EvaluationID, err)
			}
		}
		item := domain.ValidationReportEvaluation{
			Manifest: manifest, ManifestPersisted: persistedManifest, Attempts: attempts, RunStatus: "not_started", Sources: sources,
		}
		if !persistedManifest {
			items = append(items, item)
			continue
		}
		for _, attempt := range attempts {
			item.Sources = append(item.Sources, domain.ValidationReportSourceReference{
				Kind: "validation_attempt", ID: fmt.Sprintf("%s:%d", manifest.EvaluationID, attempt.AttemptNumber), Fingerprint: attempt.Fingerprint,
			})
			if attempt.Outcome == domain.ValidationAttemptAccepted {
				item.RunStatus = "queued"
			}
		}
		binding, err := a.evaluations.GetRunBinding(ctx, experimentID, manifest.EvaluationID)
		if err != nil {
			if !errors.Is(err, database.ErrValidationEvaluationRunNotFound) {
				return AssembleValidationReportResult{}, fmt.Errorf("resolve run binding for %s: %w", manifest.EvaluationID, err)
			}
			items = append(items, item)
			continue
		}
		if binding.InputFingerprint != manifest.InputFingerprint {
			return AssembleValidationReportResult{}, fmt.Errorf("%w: evaluation run input differs from manifest", database.ErrInvalidValidationRecord)
		}
		run, err := a.runs.Get(ctx, binding.RunID)
		if err != nil {
			return AssembleValidationReportResult{}, fmt.Errorf("integrity-read M13 run %s: %w", binding.RunID, err)
		}
		if run.InputFingerprint != manifest.InputFingerprint || run.RunID != binding.RunID {
			return AssembleValidationReportResult{}, fmt.Errorf("%w: M13 run differs from validation binding", database.ErrInvalidValidationRecord)
		}
		item.RunStatus = string(run.Status)
		item.RunID = run.RunID
		item.Sources = append(item.Sources, domain.ValidationReportSourceReference{Kind: "m13_run", ID: run.RunID, Fingerprint: manifest.InputFingerprint})
		if run.Status == backtest.BacktestRunSucceeded {
			simulation, metrics, resultFingerprint, err := a.results.GetWithFingerprint(ctx, run.RunID)
			if err != nil {
				return AssembleValidationReportResult{}, fmt.Errorf("integrity-read M13 result %s: %w", run.RunID, err)
			}
			if simulation.RunID != run.RunID || simulation.DatasetFingerprint != manifest.Input.Dataset.Fingerprint {
				return AssembleValidationReportResult{}, fmt.Errorf("%w: M13 result does not match validation manifest", database.ErrInvalidValidationRecord)
			}
			item.ResultFingerprint = resultFingerprint
			item.Metrics = &metrics
			item.Sources = append(item.Sources, domain.ValidationReportSourceReference{Kind: "m13_result", ID: run.RunID, Fingerprint: resultFingerprint})
		}
		items = append(items, item)
	}
	if len(seen) != len(persistedByID) {
		return AssembleValidationReportResult{}, fmt.Errorf("%w: persisted manifest is not declared by protocol", database.ErrInvalidValidationRecord)
	}
	uncertainty := domain.ValidationReportUncertainty{
		Status: "unavailable",
		Limitations: []string{
			"No succeeded protocol-declared final-test result with at least 30 verified trades is currently available.",
			"M15.4 robustness evidence remains incomplete until point-in-time universe history and complete research-wide trial lineage are resolved from authoritative sources. Persisted execution-stress evidence is attached separately when uniquely bound to the final-test run.",
			"Benchmark availability is reported from the verified M13 metric result; unavailable benchmark data is never imputed.",
		},
	}
	uncertaintyArtifact, _, uncertaintyErr := a.uncertainties.GetOrBuild(
		ctx, experimentID, protocolFingerprint,
		domain.ValidationUncertaintyPolicy{ConfidenceLevel: "0.95", BlockLength: 4, Resamples: 2000, Seed: 20261231},
		time.Now().UTC(),
	)
	if uncertaintyErr == nil {
		confidence := map[string]string{"0.90": "90", "0.95": "95", "0.99": "99"}[uncertaintyArtifact.ConfidenceLevel]
		uncertainty = domain.ValidationReportUncertainty{
			Status: "available", Method: uncertaintyArtifact.Method, ConfidenceLevel: confidence,
			LowerBound: uncertaintyArtifact.LowerBound, UpperBound: uncertaintyArtifact.UpperBound,
			SourceID: uncertaintyArtifact.RunID, SourceFingerprint: uncertaintyArtifact.SourceFingerprint,
			Limitations: append([]string(nil), uncertaintyArtifact.Assumptions...),
		}
	} else if !errors.Is(uncertaintyErr, database.ErrValidationUncertaintyUnavailable) &&
		!errors.Is(uncertaintyErr, database.ErrValidationUncertaintyNotFound) {
		return AssembleValidationReportResult{}, fmt.Errorf("resolve verified final-test uncertainty: %w", uncertaintyErr)
	}
	var robustness *domain.BiasRobustnessReport
	for i := range items {
		item := &items[i]
		if item.Manifest.Role != domain.ValidationRoleFinalTest || item.RunStatus != string(backtest.BacktestRunSucceeded) {
			continue
		}
		run, err := a.runs.Get(ctx, item.RunID)
		if err != nil {
			return AssembleValidationReportResult{}, fmt.Errorf("integrity-read final-test M13 manifest for robustness: %w", err)
		}
		simulation, _, resultFingerprint, err := a.results.GetWithFingerprint(ctx, item.RunID)
		if err != nil {
			return AssembleValidationReportResult{}, fmt.Errorf("integrity-read final-test M13 result for robustness: %w", err)
		}
		if run.InputFingerprint != item.Manifest.InputFingerprint || resultFingerprint != item.ResultFingerprint ||
			simulation.RunID != item.RunID || simulation.DatasetFingerprint != item.Manifest.Input.Dataset.Fingerprint {
			return AssembleValidationReportResult{}, fmt.Errorf("%w: final-test M13 sources changed during robustness assembly", database.ErrInvalidValidationRecord)
		}
		multipleTesting, multipleTestingErr := a.multipleTesting.GetForProtocol(ctx, experimentID, protocol)
		if multipleTestingErr != nil {
			return AssembleValidationReportResult{}, fmt.Errorf("resolve authoritative research trial lineage: %w", multipleTestingErr)
		}
		stressEvidence, stressErr := a.stressEvidence.GetVerifiedForProtocol(ctx, experimentID, protocolFingerprint)
		var stressScenarios []domain.ExecutionStressScenario
		stressFingerprint := ""
		if stressErr == nil {
			stressScenarios = stressEvidence.Scenarios
			stressFingerprint = stressEvidence.Fingerprint
		} else if !errors.Is(stressErr, database.ErrExecutionStressEvidenceNotFound) {
			return AssembleValidationReportResult{}, fmt.Errorf("resolve verified final-test stress evidence: %w", stressErr)
		}
		report, err := domain.BuildBiasRobustnessReport(domain.BiasRobustnessRequest{
			Manifest: run, ResultFingerprint: resultFingerprint, Simulation: simulation,
			Universe: domain.UniverseSelectionEvidence{}, MultipleTesting: multipleTesting,
			StressScenarios: stressScenarios, StressEvidenceFingerprint: stressFingerprint,
			Policy: domain.DefaultBiasRobustnessPolicy(),
		})
		if err != nil {
			return AssembleValidationReportResult{}, fmt.Errorf("build final-test bias/robustness diagnostics: %w", err)
		}
		robustness = &report
		break
	}
	artifact, err := domain.BuildValidationReportArtifact(experimentID, protocol, items, robustness, uncertainty, domain.DefaultValidationPromotionPolicy())
	if err != nil {
		return AssembleValidationReportResult{}, fmt.Errorf("build validation report: %w", err)
	}
	created, err := a.reports.Store(ctx, experimentID, artifact, time.Now().UTC())
	if err != nil {
		return AssembleValidationReportResult{}, fmt.Errorf("persist immutable validation report: %w", err)
	}
	return AssembleValidationReportResult{Artifact: artifact, Created: created}, nil
}
