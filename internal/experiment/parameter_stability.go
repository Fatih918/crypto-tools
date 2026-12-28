package experiment

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math/big"
	"sort"
	"strings"

	"github.com/Fatih918/crypto-tools/internal/backtest"
	"github.com/Fatih918/crypto-tools/internal/strategy"
)

const ParameterStabilityPolicyVersion = 1

type ParameterStabilityClassification string

const (
	StabilityStablePlateau       ParameterStabilityClassification = "stable_plateau"
	StabilityCliff                ParameterStabilityClassification = "cliff"
	StabilitySelectionInstability ParameterStabilityClassification = "selection_instability"
	StabilitySensitive             ParameterStabilityClassification = "sensitive"
	StabilityInsufficientEvidence  ParameterStabilityClassification = "insufficient_evidence"
)

type SensitivityStabilityPolicy struct {
	Version                       int    `json:"version"`
	MinimumAcceptedSamples        int    `json:"minimum_accepted_samples"`
	MinimumCoveragePercent        string `json:"minimum_coverage_percent"`
	PlateauReturnTolerancePercent string `json:"plateau_return_tolerance_percent"`
	PlateauDrawdownTolerancePct   string `json:"plateau_drawdown_tolerance_percent"`
	CliffReturnDropPercent        string `json:"cliff_return_drop_percent"`
	CliffDrawdownIncreasePercent  string `json:"cliff_drawdown_increase_percent"`
	InstabilityReturnGainPercent  string `json:"instability_return_gain_percent"`
}

func (p SensitivityStabilityPolicy) Validate() error {
	if p.Version != ParameterStabilityPolicyVersion || p.MinimumAcceptedSamples <= 0 {
		return fmt.Errorf("%w: stability policy version and minimum sample count are invalid", ErrInvalidExperiment)
	}
	values := []struct {
		name      string
		value     string
		allowZero bool
	}{
		{"minimum coverage", p.MinimumCoveragePercent, false},
		{"plateau return tolerance", p.PlateauReturnTolerancePercent, true},
		{"plateau drawdown tolerance", p.PlateauDrawdownTolerancePct, true},
		{"cliff return drop", p.CliffReturnDropPercent, false},
		{"cliff drawdown increase", p.CliffDrawdownIncreasePercent, false},
		{"instability return gain", p.InstabilityReturnGainPercent, false},
	}
	for _, item := range values {
		value, ok := new(big.Rat).SetString(item.value)
		if !ok || canonicalSensitivityDecimal(value) != item.value ||
			(item.allowZero && value.Sign() < 0) || (!item.allowZero && value.Sign() <= 0) {
			return fmt.Errorf("%w: %s threshold must be a canonical %s decimal", ErrInvalidExperiment, item.name, map[bool]string{true: "non-negative", false: "positive"}[item.allowZero])
		}
			if item.name == "minimum coverage" && value.Cmp(big.NewRat(100, 1)) > 0 {
			return fmt.Errorf("%w: minimum coverage cannot exceed 100 percent", ErrInvalidExperiment)
		}
	}
	plateauReturn, _ := new(big.Rat).SetString(p.PlateauReturnTolerancePercent)
	plateauDrawdown, _ := new(big.Rat).SetString(p.PlateauDrawdownTolerancePct)
	cliffReturn, _ := new(big.Rat).SetString(p.CliffReturnDropPercent)
	cliffDrawdown, _ := new(big.Rat).SetString(p.CliffDrawdownIncreasePercent)
	instabilityGain, _ := new(big.Rat).SetString(p.InstabilityReturnGainPercent)
	if cliffReturn.Cmp(plateauReturn) <= 0 || cliffDrawdown.Cmp(plateauDrawdown) <= 0 || instabilityGain.Cmp(plateauReturn) <= 0 {
		return fmt.Errorf("%w: cliff and instability thresholds must exceed their plateau tolerances", ErrInvalidExperiment)
	}
	return nil
}

// SensitivityStabilityEvidence is an integrity-resolved validation result.
// The application layer must load the referenced M13 result and sample evidence
// from their authoritative repositories before supplying this value.
type SensitivityStabilityEvidence struct {
	RunID                       string                    `json:"run_id"`
	ResultFingerprint           string                    `json:"result_fingerprint"`
	InputFingerprint            string                    `json:"input_fingerprint"`
	SampleValidationFingerprint string                    `json:"sample_validation_fingerprint"`
	AcceptedSamples             int                       `json:"accepted_samples"`
	RejectedSamples             int                       `json:"rejected_samples"`
	Metrics                     backtest.PerformanceMetrics `json:"metrics"`
}

type SensitivityCandidateOutcome struct {
	CandidateID   string                       `json:"candidate_id"`
	Status        TrialTerminalStatus           `json:"status"`
	FailureReason string                       `json:"failure_reason,omitempty"`
	Evidence      *SensitivityStabilityEvidence `json:"evidence,omitempty"`
}

type ParameterStabilityCandidateResult struct {
	CandidateID             string                           `json:"candidate_id"`
	Ordinal                 int                              `json:"ordinal"`
	ParameterName           string                           `json:"parameter_name"`
	Direction               SensitivityDirection             `json:"direction"`
	Status                  TrialTerminalStatus              `json:"status"`
	Classification          ParameterStabilityClassification `json:"classification"`
	Reason                  string                           `json:"reason"`
	AcceptedSamples         int                              `json:"accepted_samples"`
	RejectedSamples         int                              `json:"rejected_samples"`
	CoveragePercent         string                           `json:"coverage_percent,omitempty"`
	TotalReturnDeltaPercent string                           `json:"total_return_delta_percent,omitempty"`
	DrawdownDeltaPercent    string                           `json:"drawdown_delta_percent,omitempty"`
}

type ParameterStabilityReport struct {
	SchemaVersion                int                                `json:"schema_version"`
	Policy                       SensitivityStabilityPolicy         `json:"policy"`
	SourceSensitivityFingerprint string                             `json:"source_sensitivity_fingerprint"`
	SelectionArtifactFingerprint string                             `json:"selection_artifact_fingerprint"`
	DatasetFingerprint           string                             `json:"dataset_fingerprint"`
	BaselineRunID                string                             `json:"baseline_run_id"`
	BaselineResultFingerprint    string                             `json:"baseline_result_fingerprint"`
	BaselineInputFingerprint     string                             `json:"baseline_input_fingerprint"`
	BaselineAcceptedSamples      int                                `json:"baseline_accepted_samples"`
	BaselineRejectedSamples      int                                `json:"baseline_rejected_samples"`
	BaselineCoveragePercent      string                             `json:"baseline_coverage_percent,omitempty"`
	Classification               ParameterStabilityClassification  `json:"classification"`
	CandidateCount               int                                `json:"candidate_count"`
	EvaluatedCount               int                                `json:"evaluated_count"`
	InsufficientCount            int                                `json:"insufficient_count"`
	PlateauCount                 int                                `json:"plateau_count"`
	CliffCount                   int                                `json:"cliff_count"`
	SelectionInstabilityCount    int                                `json:"selection_instability_count"`
	SensitiveCount               int                                `json:"sensitive_count"`
	Candidates                   []ParameterStabilityCandidateResult `json:"candidates"`
	Fingerprint                  string                             `json:"fingerprint"`
}

// BuildParameterStabilityReport compares every one-factor candidate with the
// immutable validation-selected baseline. It does not rerun M13 or access
// final-test evidence. The caller must resolve all referenced results first.
func BuildParameterStabilityReport(
	parent Plan,
	artifact SelectionArtifact,
	sensitivity ParameterSensitivityPlan,
	definition strategy.Definition,
	baseline SensitivityStabilityEvidence,
	outcomes []SensitivityCandidateOutcome,
	policy SensitivityStabilityPolicy,
) (ParameterStabilityReport, error) {
	if err := ValidateParameterSensitivityPlan(sensitivity, parent, artifact, definition); err != nil {
		return ParameterStabilityReport{}, fmt.Errorf("%w: sensitivity source: %v", ErrInvalidExperiment, err)
	}
	if err := policy.Validate(); err != nil {
		return ParameterStabilityReport{}, err
	}
	baselineReference, err := stabilityBaselineReference(artifact, sensitivity)
	if err != nil {
		return ParameterStabilityReport{}, err
	}
	if err := validateStabilityEvidence(baseline, baselineReference.InputFingerprint, baselineReference); err != nil {
		return ParameterStabilityReport{}, fmt.Errorf("%w: baseline evidence: %v", ErrInvalidExperiment, err)
	}
	if len(outcomes) != len(sensitivity.Candidates) {
		return ParameterStabilityReport{}, fmt.Errorf("%w: stability outcomes must cover every sensitivity candidate", ErrInvalidExperiment)
	}
	outcomeByID := make(map[string]SensitivityCandidateOutcome, len(outcomes))
	for _, outcome := range outcomes {
		if outcome.CandidateID == "" {
			return ParameterStabilityReport{}, fmt.Errorf("%w: candidate outcome ID is required", ErrInvalidExperiment)
		}
		if _, exists := outcomeByID[outcome.CandidateID]; exists {
			return ParameterStabilityReport{}, fmt.Errorf("%w: duplicate candidate outcome %q", ErrInvalidExperiment, outcome.CandidateID)
		}
		outcomeByID[outcome.CandidateID] = outcome
	}
	report := ParameterStabilityReport{
		SchemaVersion: ParameterStabilityPolicyVersion, Policy: policy,
		SourceSensitivityFingerprint: sensitivity.Fingerprint,
		SelectionArtifactFingerprint: artifact.Fingerprint,
		DatasetFingerprint: sensitivity.DatasetFingerprint,
		BaselineRunID: baseline.RunID, BaselineResultFingerprint: baseline.ResultFingerprint,
		BaselineInputFingerprint: baseline.InputFingerprint,
		BaselineAcceptedSamples: baseline.AcceptedSamples, BaselineRejectedSamples: baseline.RejectedSamples,
		CandidateCount: len(sensitivity.Candidates),
		Candidates: make([]ParameterStabilityCandidateResult, 0, len(sensitivity.Candidates)),
	}
	baselineCoverage, baselineCovered := stabilityEvidenceCoverage(baseline, policy)
	if baselineCovered {
		report.BaselineCoveragePercent = canonicalSensitivityDecimal(baselineCoverage)
	}
	for _, candidate := range sensitivity.Candidates {
		outcome, exists := outcomeByID[candidate.ID]
		if !exists {
			return ParameterStabilityReport{}, fmt.Errorf("%w: missing outcome for candidate %q", ErrInvalidExperiment, candidate.ID)
		}
		result := ParameterStabilityCandidateResult{
			CandidateID: candidate.ID, Ordinal: candidate.Ordinal,
			ParameterName: candidate.ParameterName, Direction: candidate.Direction,
			Status: outcome.Status,
		}
		switch outcome.Status {
		case TrialSucceeded:
			if strings.TrimSpace(outcome.FailureReason) != "" || outcome.Evidence == nil {
				return ParameterStabilityReport{}, fmt.Errorf("%w: successful candidate %q requires evidence and no failure reason", ErrInvalidExperiment, candidate.ID)
			}
			if err := validateStabilityEvidence(*outcome.Evidence, candidate.InputFingerprint, nil); err != nil {
				return ParameterStabilityReport{}, fmt.Errorf("%w: candidate %q evidence: %v", ErrInvalidExperiment, candidate.ID, err)
			}
			if outcome.Evidence.Metrics.Policy != baseline.Metrics.Policy {
				return ParameterStabilityReport{}, fmt.Errorf("%w: candidate %q performance policy differs from baseline", ErrInvalidExperiment, candidate.ID)
			}
			result.AcceptedSamples = outcome.Evidence.AcceptedSamples
			result.RejectedSamples = outcome.Evidence.RejectedSamples
			coverage, covered := stabilityEvidenceCoverage(*outcome.Evidence, policy)
			if covered {
				result.CoveragePercent = canonicalSensitivityDecimal(coverage)
			}
			if !baselineCovered || !covered {
				result.Classification = StabilityInsufficientEvidence
				result.Reason = "baseline or candidate sample count/coverage is below the declared policy"
				report.InsufficientCount++
			} else {
				classification, returnDelta, drawdownDelta, err := classifyStabilityMetrics(baseline.Metrics, outcome.Evidence.Metrics, policy)
				if err != nil {
					return ParameterStabilityReport{}, fmt.Errorf("%w: candidate %q metrics: %v", ErrInvalidExperiment, candidate.ID, err)
				}
				result.Classification = classification
				result.TotalReturnDeltaPercent = canonicalSensitivityDecimal(returnDelta)
				result.DrawdownDeltaPercent = canonicalSensitivityDecimal(drawdownDelta)
				result.Reason = stabilityClassificationReason(classification)
				report.EvaluatedCount++
				countStabilityClassification(&report, classification)
			}
		case TrialFailed, TrialCancelled:
			if strings.TrimSpace(outcome.FailureReason) == "" || outcome.Evidence != nil {
				return ParameterStabilityReport{}, fmt.Errorf("%w: failed/cancelled candidate %q must remain visible without successful evidence", ErrInvalidExperiment, candidate.ID)
			}
			result.Classification = StabilityInsufficientEvidence
			result.Reason = string(outcome.Status) + ": " + strings.TrimSpace(outcome.FailureReason)
			report.InsufficientCount++
		default:
			return ParameterStabilityReport{}, fmt.Errorf("%w: candidate %q is not terminal", ErrInvalidExperiment, candidate.ID)
		}
		report.Candidates = append(report.Candidates, result)
	}
	if baselineCovered && report.InsufficientCount == 0 && report.CandidateCount > 0 {
		switch {
		case report.CliffCount > 0:
			report.Classification = StabilityCliff
		case report.SelectionInstabilityCount > 0:
			report.Classification = StabilitySelectionInstability
		case report.PlateauCount == report.CandidateCount:
			report.Classification = StabilityStablePlateau
		default:
			report.Classification = StabilitySensitive
		}
	} else {
		report.Classification = StabilityInsufficientEvidence
	}
	fingerprint, err := fingerprintParameterStabilityReport(report)
	if err != nil {
		return ParameterStabilityReport{}, fmt.Errorf("%w: fingerprint stability report: %v", ErrInvalidExperiment, err)
	}
	report.Fingerprint = fingerprint
	return report, nil
}

// ValidateParameterStabilityReport rebuilds the report from immutable source
// artifacts and resolved M13 evidence; it does not trust report classifications.
func ValidateParameterStabilityReport(
	got ParameterStabilityReport,
	parent Plan,
	artifact SelectionArtifact,
	sensitivity ParameterSensitivityPlan,
	definition strategy.Definition,
	baseline SensitivityStabilityEvidence,
	outcomes []SensitivityCandidateOutcome,
) error {
	expected, err := BuildParameterStabilityReport(parent, artifact, sensitivity, definition, baseline, outcomes, got.Policy)
	if err != nil {
		return err
	}
	if expected.Fingerprint != got.Fingerprint {
		return fmt.Errorf("%w: stability report differs from canonical evidence-derived reconstruction", ErrInvalidExperiment)
	}
	return nil
}

func stabilityBaselineReference(artifact SelectionArtifact, sensitivity ParameterSensitivityPlan) (*SelectionPartitionReference, error) {
	for _, candidate := range artifact.Candidates {
		if candidate.TrialID == sensitivity.Baseline.TrialID {
			if candidate.Validation == nil ||
				candidate.Validation.RunID != sensitivity.Baseline.ValidationRunID ||
				candidate.Validation.ResultFingerprint != sensitivity.Baseline.ResultFingerprint ||
				candidate.Validation.InputFingerprint != sensitivity.Baseline.InputFingerprint {
				return nil, fmt.Errorf("%w: selected baseline validation reference mismatch", ErrInvalidExperiment)
			}
			return candidate.Validation, nil
		}
	}
	return nil, fmt.Errorf("%w: selected baseline candidate is missing from selection artifact", ErrInvalidExperiment)
}

func validateStabilityEvidence(evidence SensitivityStabilityEvidence, expectedInput string, reference *SelectionPartitionReference) error {
	if strings.TrimSpace(evidence.RunID) == "" || evidence.InputFingerprint != expectedInput ||
		evidence.AcceptedSamples < 0 || evidence.RejectedSamples < 0 ||
		evidence.AcceptedSamples+evidence.RejectedSamples <= 0 {
		return fmt.Errorf("evidence identity or sample counts are invalid")
	}
	for name, digest := range map[string]string{
		"result": evidence.ResultFingerprint,
		"input": evidence.InputFingerprint,
		"sample validation": evidence.SampleValidationFingerprint,
	} {
		if err := validateSelectionFingerprint(digest); err != nil {
			return fmt.Errorf("%s fingerprint: %v", name, err)
		}
	}
	if reference != nil && (evidence.RunID != reference.RunID ||
		evidence.ResultFingerprint != reference.ResultFingerprint ||
		evidence.InputFingerprint != reference.InputFingerprint ||
		evidence.SampleValidationFingerprint != reference.SampleValidationFingerprint ||
		evidence.AcceptedSamples != reference.AcceptedSamples ||
		evidence.RejectedSamples != reference.RejectedSamples) {
		return fmt.Errorf("evidence does not match immutable selection reference")
	}
	if err := validateStabilityMetrics(evidence.Metrics); err != nil {
		return err
	}
	return nil
}

func validateStabilityMetrics(metrics backtest.PerformanceMetrics) error {
	if err := metrics.Policy.Validate(); err != nil {
		return fmt.Errorf("performance policy: %v", err)
	}
	for name, value := range map[string]string{
		"total return": metrics.TotalReturnPercent,
		"maximum drawdown": metrics.MaxDrawdownPercent,
	} {
		rat, ok := new(big.Rat).SetString(value)
		if !ok || canonicalSensitivityDecimal(rat) != value {
			return fmt.Errorf("%s must be a canonical decimal", name)
		}
		if name == "maximum drawdown" && (rat.Sign() < 0 || rat.Cmp(big.NewRat(100, 1)) > 0) {
			return fmt.Errorf("maximum drawdown must be between 0 and 100 percent")
		}
	}
	return nil
}

func stabilityEvidenceCoverage(evidence SensitivityStabilityEvidence, policy SensitivityStabilityPolicy) (*big.Rat, bool) {
	total := evidence.AcceptedSamples + evidence.RejectedSamples
	if evidence.AcceptedSamples < policy.MinimumAcceptedSamples || total <= 0 {
		return nil, false
	}
	coverage := new(big.Rat).Quo(
		new(big.Rat).Mul(big.NewRat(int64(evidence.AcceptedSamples), 1), big.NewRat(100, 1)),
		big.NewRat(int64(total), 1),
	)
	minimum, _ := new(big.Rat).SetString(policy.MinimumCoveragePercent)
	return coverage, coverage.Cmp(minimum) >= 0
}

func classifyStabilityMetrics(baseline, candidate backtest.PerformanceMetrics, policy SensitivityStabilityPolicy) (ParameterStabilityClassification, *big.Rat, *big.Rat, error) {
	if baseline.Policy != candidate.Policy {
		return "", nil, nil, fmt.Errorf("baseline and candidate performance policies differ")
	}
	if err := validateStabilityMetrics(candidate); err != nil {
		return "", nil, nil, err
	}
	baseReturn, _ := new(big.Rat).SetString(baseline.TotalReturnPercent)
	candidateReturn, _ := new(big.Rat).SetString(candidate.TotalReturnPercent)
	baseDrawdown, _ := new(big.Rat).SetString(baseline.MaxDrawdownPercent)
	candidateDrawdown, _ := new(big.Rat).SetString(candidate.MaxDrawdownPercent)
	returnDelta := new(big.Rat).Sub(candidateReturn, baseReturn)
	drawdownDelta := new(big.Rat).Sub(candidateDrawdown, baseDrawdown)
	plateauReturn, _ := new(big.Rat).SetString(policy.PlateauReturnTolerancePercent)
	plateauDrawdown, _ := new(big.Rat).SetString(policy.PlateauDrawdownTolerancePct)
	cliffReturn, _ := new(big.Rat).SetString(policy.CliffReturnDropPercent)
	cliffDrawdown, _ := new(big.Rat).SetString(policy.CliffDrawdownIncreasePercent)
	instabilityGain, _ := new(big.Rat).SetString(policy.InstabilityReturnGainPercent)
	if returnDelta.Cmp(new(big.Rat).Neg(cliffReturn)) <= 0 || drawdownDelta.Cmp(cliffDrawdown) >= 0 {
		return StabilityCliff, returnDelta, drawdownDelta, nil
	}
	if returnDelta.Cmp(instabilityGain) >= 0 && drawdownDelta.Cmp(plateauDrawdown) <= 0 {
		return StabilitySelectionInstability, returnDelta, drawdownDelta, nil
	}
	if new(big.Rat).Abs(returnDelta).Cmp(plateauReturn) <= 0 &&
		new(big.Rat).Abs(drawdownDelta).Cmp(plateauDrawdown) <= 0 {
		return StabilityStablePlateau, returnDelta, drawdownDelta, nil
	}
	return StabilitySensitive, returnDelta, drawdownDelta, nil
}

func stabilityClassificationReason(classification ParameterStabilityClassification) string {
	switch classification {
	case StabilityCliff:
		return "candidate crosses a declared return-drop or drawdown-increase cliff threshold"
	case StabilitySelectionInstability:
		return "neighbor materially outperforms the selected baseline without material drawdown deterioration"
	case StabilityStablePlateau:
		return "return and drawdown deltas remain within the declared plateau tolerances"
	default:
		return "candidate differs materially from the baseline without meeting a cliff or instability threshold"
	}
}

func countStabilityClassification(report *ParameterStabilityReport, classification ParameterStabilityClassification) {
	switch classification {
	case StabilityStablePlateau:
		report.PlateauCount++
	case StabilityCliff:
		report.CliffCount++
	case StabilitySelectionInstability:
		report.SelectionInstabilityCount++
	case StabilitySensitive:
		report.SensitiveCount++
	}
}

func fingerprintParameterStabilityReport(report ParameterStabilityReport) (string, error) {
	report.Fingerprint = ""
	payload, err := json.Marshal(report)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(payload)
	return hex.EncodeToString(sum[:]), nil
}

// CanonicalStabilityCandidateOutcomes returns a defensive copy in candidate
// ordinal order; callers can use it before persistence or deterministic export.
func CanonicalStabilityCandidateOutcomes(outcomes []SensitivityCandidateOutcome) []SensitivityCandidateOutcome {
	result := append([]SensitivityCandidateOutcome(nil), outcomes...)
	sort.Slice(result, func(i, j int) bool { return result[i].CandidateID < result[j].CandidateID })
	return result
}
