package experiment

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"reflect"
	"sort"
	"strings"

	"github.com/Fatih918/crypto-tools/internal/backtest"
)

const ValidationReportArtifactSchemaVersion = 1

type ValidationReportSourceReference struct {
	Kind        string `json:"kind"`
	ID          string `json:"id"`
	Fingerprint string `json:"fingerprint"`
}

type ValidationReportEvaluation struct {
	Manifest          ValidationEvaluationManifest      `json:"manifest"`
	ManifestPersisted bool                              `json:"manifest_persisted"`
	Attempts          []ValidationEvaluationAttempt     `json:"attempts"`
	RunID             string                            `json:"run_id,omitempty"`
	RunStatus         string                            `json:"run_status"`
	ResultFingerprint string                            `json:"result_fingerprint,omitempty"`
	Metrics           *backtest.PerformanceMetrics      `json:"metrics,omitempty"`
	Sources           []ValidationReportSourceReference `json:"sources"`
}

type ValidationReportUncertainty struct {
	Status            string   `json:"status"`
	Method            string   `json:"method,omitempty"`
	ConfidenceLevel   string   `json:"confidence_level,omitempty"`
	LowerBound        string   `json:"lower_bound,omitempty"`
	UpperBound        string   `json:"upper_bound,omitempty"`
	SourceID          string   `json:"source_id,omitempty"`
	SourceFingerprint string   `json:"source_fingerprint,omitempty"`
	Limitations       []string `json:"limitations"`
}

type ValidationPromotionPolicy struct {
	Version                      int    `json:"version"`
	MinimumFinalTestTrades       int    `json:"minimum_final_test_trades"`
	MaximumFinalTestDrawdownPct  string `json:"maximum_final_test_drawdown_percent"`
	MinimumFinalTestExcessReturn string `json:"minimum_final_test_excess_return_percent"`
	RequireBenchmark             bool   `json:"require_benchmark"`
	RequireRobustnessDiagnostics bool   `json:"require_robustness_diagnostics"`
	RequireUncertaintyAssessment bool   `json:"require_uncertainty_assessment"`
}

func DefaultValidationPromotionPolicy() ValidationPromotionPolicy {
	return ValidationPromotionPolicy{
		Version: 1, MinimumFinalTestTrades: 30,
		MaximumFinalTestDrawdownPct:  "20",
		MinimumFinalTestExcessReturn: "0",
		RequireBenchmark:             true, RequireRobustnessDiagnostics: true,
		RequireUncertaintyAssessment: true,
	}
}

func (p ValidationPromotionPolicy) Validate() error {
	if p.Version != 1 || p.MinimumFinalTestTrades < 1 {
		return fmt.Errorf("%w: invalid validation promotion policy bounds", ErrInvalidExperiment)
	}
	for name, value := range map[string]string{
		"maximum drawdown":      p.MaximumFinalTestDrawdownPct,
		"minimum excess return": p.MinimumFinalTestExcessReturn,
	} {
		if _, ok := new(big.Rat).SetString(value); !ok {
			return fmt.Errorf("%w: %s threshold must be a decimal", ErrInvalidExperiment, name)
		}
	}
	maximumDrawdown, ok := new(big.Rat).SetString(p.MaximumFinalTestDrawdownPct)
	if !ok || maximumDrawdown.Sign() < 0 {
		return fmt.Errorf("%w: maximum drawdown threshold must be non-negative", ErrInvalidExperiment)
	}
	return nil
}

type ValidationReportCheck struct {
	Code   string `json:"code"`
	Status string `json:"status"`
	Reason string `json:"reason"`
}

type ValidationReportArtifact struct {
	SchemaVersion     int                          `json:"schema_version"`
	ExperimentID      string                       `json:"experiment_id"`
	Protocol          ValidationProtocol           `json:"protocol"`
	Evaluations       []ValidationReportEvaluation `json:"evaluations"`
	Robustness        *BiasRobustnessReport        `json:"robustness,omitempty"`
	Uncertainty       ValidationReportUncertainty  `json:"uncertainty"`
	Policy            ValidationPromotionPolicy    `json:"policy"`
	Checks            []ValidationReportCheck      `json:"checks"`
	PromotionEligible bool                         `json:"promotion_eligible"`
	Fingerprint       string                       `json:"fingerprint"`
}

func BuildValidationReportArtifact(
	experimentID string,
	protocol ValidationProtocol,
	evaluations []ValidationReportEvaluation,
	robustness *BiasRobustnessReport,
	uncertainty ValidationReportUncertainty,
	policy ValidationPromotionPolicy,
) (ValidationReportArtifact, error) {
	if strings.TrimSpace(experimentID) != experimentID || experimentID == "" {
		return ValidationReportArtifact{}, fmt.Errorf("%w: experiment ID is required", ErrInvalidExperiment)
	}
	if err := protocol.Validate(); err != nil {
		return ValidationReportArtifact{}, fmt.Errorf("%w: protocol: %v", ErrInvalidExperiment, err)
	}
	if err := policy.Validate(); err != nil {
		return ValidationReportArtifact{}, err
	}
	expected, err := expectedValidationEvaluationManifests(protocol)
	if err != nil {
		return ValidationReportArtifact{}, err
	}
	ordered := append([]ValidationReportEvaluation(nil), evaluations...)
	sort.Slice(ordered, func(i, j int) bool { return ordered[i].Manifest.EvaluationID < ordered[j].Manifest.EvaluationID })
	for i := range ordered {
		ordered[i].Attempts = append([]ValidationEvaluationAttempt(nil), ordered[i].Attempts...)
		sort.Slice(ordered[i].Attempts, func(a, b int) bool {
			return ordered[i].Attempts[a].AttemptNumber < ordered[i].Attempts[b].AttemptNumber
		})
		ordered[i].Sources = append([]ValidationReportSourceReference(nil), ordered[i].Sources...)
		sort.Slice(ordered[i].Sources, func(a, b int) bool {
			if ordered[i].Sources[a].Kind != ordered[i].Sources[b].Kind {
				return ordered[i].Sources[a].Kind < ordered[i].Sources[b].Kind
			}
			if ordered[i].Sources[a].ID != ordered[i].Sources[b].ID {
				return ordered[i].Sources[a].ID < ordered[i].Sources[b].ID
			}
			return ordered[i].Sources[a].Fingerprint < ordered[i].Sources[b].Fingerprint
		})
		if ordered[i].Metrics != nil {
			metrics := *ordered[i].Metrics
			ordered[i].Metrics = &metrics
		}
	}
	if len(ordered) != len(expected) {
		return ValidationReportArtifact{}, fmt.Errorf("%w: report has %d evaluations, protocol requires %d", ErrInvalidExperiment, len(ordered), len(expected))
	}
	for i := range ordered {
		if err := ordered[i].Manifest.Validate(protocol); err != nil {
			return ValidationReportArtifact{}, fmt.Errorf("%w: evaluation manifest %s: %v", ErrInvalidExperiment, ordered[i].Manifest.EvaluationID, err)
		}
		if ordered[i].Manifest.EvaluationID != expected[i].EvaluationID {
			return ValidationReportArtifact{}, fmt.Errorf("%w: evaluation set differs from protocol declaration", ErrInvalidExperiment)
		}
		if err := validateValidationReportEvaluation(ordered[i]); err != nil {
			return ValidationReportArtifact{}, fmt.Errorf("%w: evaluation %s: %v", ErrInvalidExperiment, ordered[i].Manifest.EvaluationID, err)
		}
	}
	if robustness != nil {
		fingerprint, err := fingerprintBiasRobustnessReport(*robustness)
		if err != nil || !isValidationSHA256(robustness.Fingerprint) || fingerprint != robustness.Fingerprint {
			return ValidationReportArtifact{}, fmt.Errorf("%w: robustness report fingerprint is invalid", ErrInvalidExperiment)
		}
		var finalTest *ValidationReportEvaluation
		for i := range ordered {
			if ordered[i].Manifest.Role == ValidationRoleFinalTest {
				finalTest = &ordered[i]
				break
			}
		}
		if finalTest == nil || finalTest.RunStatus != "succeeded" ||
			robustness.RunID != finalTest.RunID || robustness.InputFingerprint != finalTest.Manifest.InputFingerprint ||
			robustness.ResultFingerprint != finalTest.ResultFingerprint ||
			robustness.DatasetFingerprint != finalTest.Manifest.Input.Dataset.Fingerprint {
			return ValidationReportArtifact{}, fmt.Errorf("%w: robustness report is not bound to the protocol final-test evaluation", ErrInvalidExperiment)
		}
	}
	if err := validateValidationReportUncertainty(uncertainty); err != nil {
		return ValidationReportArtifact{}, fmt.Errorf("%w: uncertainty evidence: %v", ErrInvalidExperiment, err)
	}
	uncertainty = cloneValidationUncertainty(uncertainty)
	report := ValidationReportArtifact{
		SchemaVersion: ValidationReportArtifactSchemaVersion, ExperimentID: experimentID,
		Protocol: protocol, Evaluations: ordered, Robustness: cloneBiasRobustnessReport(robustness),
		Uncertainty: uncertainty, Policy: policy,
	}
	report.Checks = evaluateValidationPromotion(report)
	report.PromotionEligible = validationPromotionChecksPass(report.Checks)
	fingerprint, err := report.calculateFingerprint()
	if err != nil {
		return ValidationReportArtifact{}, err
	}
	report.Fingerprint = fingerprint
	return report, nil
}

func expectedValidationEvaluationManifests(protocol ValidationProtocol) ([]ValidationEvaluationManifest, error) {
	type declaration struct {
		role ValidationWindowRole
		id   string
	}
	declared := []declaration{{ValidationRoleDevelopment, protocol.Development.ID}, {ValidationRoleValidation, protocol.Validation.ID}}
	for _, window := range protocol.WalkForward {
		declared = append(declared,
			declaration{ValidationRoleWalkForwardTrain, window.ID},
			declaration{ValidationRoleWalkForwardValidation, window.ID},
			declaration{ValidationRoleWalkForwardTest, window.ID})
	}
	declared = append(declared, declaration{ValidationRoleFinalTest, protocol.FinalTest.ID})
	out := make([]ValidationEvaluationManifest, 0, len(declared))
	for _, item := range declared {
		manifest, err := BuildValidationEvaluationManifest(protocol, item.role, item.id)
		if err != nil {
			return nil, err
		}
		out = append(out, manifest)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].EvaluationID < out[j].EvaluationID })
	return out, nil
}

func validateValidationReportEvaluation(e ValidationReportEvaluation) error {
	if e.RunStatus != "not_started" && e.RunStatus != "queued" && e.RunStatus != "running" &&
		e.RunStatus != "succeeded" && e.RunStatus != "failed" && e.RunStatus != "cancelled" {
		return errors.New("unsupported run status")
	}
	attempts := append([]ValidationEvaluationAttempt(nil), e.Attempts...)
	sort.Slice(attempts, func(i, j int) bool { return attempts[i].AttemptNumber < attempts[j].AttemptNumber })
	for i, attempt := range attempts {
		if err := attempt.Validate(); err != nil {
			return err
		}
		if attempt.EvaluationID != e.Manifest.EvaluationID {
			return errors.New("attempt belongs to another evaluation")
		}
		if i > 0 && attempt.AttemptNumber != attempts[i-1].AttemptNumber+1 {
			return errors.New("attempt history contains a gap")
		}
		if i == 0 && attempt.AttemptNumber != 1 {
			return errors.New("attempt history must start at one")
		}
		if i > 0 && !attempt.OccurredAt.After(attempts[i-1].OccurredAt) {
			return errors.New("attempt timestamps must increase")
		}
	}
	if e.RunStatus == "succeeded" {
		if strings.TrimSpace(e.RunID) == "" || !isValidationSHA256(e.ResultFingerprint) || e.Metrics == nil {
			return errors.New("succeeded evaluation requires run, result fingerprint, and metrics")
		}
		if err := e.Metrics.Policy.Validate(); err != nil {
			return err
		}
		accepted := false
		for _, attempt := range attempts {
			if attempt.Outcome == ValidationAttemptAccepted && attempt.JobID != "" {
				accepted = true
			}
		}
		if !accepted {
			return errors.New("succeeded evaluation requires an accepted queue attempt")
		}
	} else {
		if e.ResultFingerprint != "" || e.Metrics != nil {
			return errors.New("non-succeeded evaluation cannot expose successful result metrics")
		}
		if (e.RunStatus == "not_started" || e.RunStatus == "queued") && e.RunID != "" {
			return errors.New("not-started or queued evaluation cannot have an M13 run binding")
		}
		if (e.RunStatus == "running" || e.RunStatus == "failed" || e.RunStatus == "cancelled") && e.RunID == "" {
			return errors.New("started evaluation lifecycle requires an M13 run binding")
		}
	}
	seen := make(map[string]struct{}, len(e.Sources))
	runSource, resultSource, manifestSource := false, false, false
	attemptSources := make(map[string]string, len(attempts))
	for _, attempt := range attempts {
		attemptSources[fmt.Sprintf("%s:%d", attempt.EvaluationID, attempt.AttemptNumber)] = attempt.Fingerprint
	}
	for _, source := range e.Sources {
		if source.Kind == "" || source.ID == "" || !isValidationSHA256(source.Fingerprint) {
			return errors.New("source references require kind, ID, and SHA-256 fingerprint")
		}
		key := source.Kind + "\x00" + source.ID
		if _, ok := seen[key]; ok {
			return errors.New("duplicate source reference")
		}
		seen[key] = struct{}{}
		switch source.Kind {
		case "validation_manifest":
			manifestSource = source.ID == e.Manifest.EvaluationID && source.Fingerprint == e.Manifest.Fingerprint
		case "validation_attempt":
			if expected, ok := attemptSources[source.ID]; ok && expected == source.Fingerprint {
				delete(attemptSources, source.ID)
			}
		case "m13_run":
			runSource = source.ID == e.RunID && source.Fingerprint == e.Manifest.InputFingerprint
		case "m13_result":
			resultSource = source.ID == e.RunID && source.Fingerprint == e.ResultFingerprint
		default:
			return errors.New("unsupported validation report source reference kind")
		}
	}
	if e.ManifestPersisted != manifestSource {
		return errors.New("manifest persistence flag does not match its source reference")
	}
	if len(attemptSources) != 0 {
		return errors.New("every persisted submission attempt requires a matching source reference")
	}
	if e.RunID != "" && !runSource {
		return errors.New("bound evaluation run requires a matching persisted run source reference")
	}
	if e.RunStatus == "succeeded" && !resultSource {
		return errors.New("succeeded evaluation requires a matching persisted result source reference")
	}
	return nil
}

func validateValidationReportUncertainty(u ValidationReportUncertainty) error {
	switch u.Status {
	case "unavailable":
		if u.Method != "" || u.ConfidenceLevel != "" || u.LowerBound != "" || u.UpperBound != "" || u.SourceID != "" || u.SourceFingerprint != "" {
			return errors.New("unavailable uncertainty cannot contain unverified statistical values")
		}
		if len(u.Limitations) == 0 {
			return errors.New("unavailable uncertainty must disclose its limitation")
		}
	case "available":
		if strings.TrimSpace(u.Method) == "" || strings.TrimSpace(u.SourceID) == "" || !isValidationSHA256(u.SourceFingerprint) {
			return errors.New("available uncertainty requires method and persisted source identity")
		}
		confidence, ok := new(big.Rat).SetString(u.ConfidenceLevel)
		if !ok || confidence.Sign() <= 0 || confidence.Cmp(big.NewRat(100, 1)) >= 0 {
			return errors.New("uncertainty confidence level must be greater than zero and less than 100 percent")
		}
		lower, ok := new(big.Rat).SetString(u.LowerBound)
		if !ok {
			return errors.New("uncertainty lower bound must be a decimal")
		}
		upper, ok := new(big.Rat).SetString(u.UpperBound)
		if !ok || lower.Cmp(upper) > 0 {
			return errors.New("uncertainty upper bound must be a decimal not below lower bound")
		}
	default:
		return errors.New("uncertainty status must be available or unavailable")
	}
	return nil
}

func evaluateValidationPromotion(report ValidationReportArtifact) []ValidationReportCheck {
	checks := make([]ValidationReportCheck, 0, 6)
	allSucceeded := true
	for _, evaluation := range report.Evaluations {
		if evaluation.RunStatus != "succeeded" {
			allSucceeded = false
			break
		}
	}
	if allSucceeded {
		checks = append(checks, ValidationReportCheck{"all_evaluations_succeeded", "pass", "every protocol-declared evaluation has a succeeded M13 run"})
	} else {
		checks = append(checks, ValidationReportCheck{"all_evaluations_succeeded", "incomplete", "one or more protocol-declared evaluations are not succeeded"})
	}
	var final *ValidationReportEvaluation
	for i := range report.Evaluations {
		if report.Evaluations[i].Manifest.Role == ValidationRoleFinalTest {
			final = &report.Evaluations[i]
			break
		}
	}
	if final == nil || final.Metrics == nil {
		checks = append(checks, ValidationReportCheck{"final_test_thresholds", "incomplete", "final-test metrics are unavailable"})
	} else {
		metrics := final.Metrics
		reason := "final-test trade count, drawdown, and excess return meet policy"
		status := "pass"
		if metrics.TradeCount < report.Policy.MinimumFinalTestTrades {
			status = "fail"
			reason = "final-test trade count is below policy minimum"
		}
		drawdown, ok := new(big.Rat).SetString(metrics.MaxDrawdownPercent)
		maxDrawdown, _ := new(big.Rat).SetString(report.Policy.MaximumFinalTestDrawdownPct)
		if !ok || drawdown.Cmp(maxDrawdown) > 0 {
			status = "fail"
			reason = "final-test drawdown exceeds policy or is unavailable"
		}
		if report.Policy.RequireBenchmark && metrics.BenchmarkStatus != backtest.MetricAvailable {
			status = "incomplete"
			reason = "benchmark return evidence is required but unavailable"
		}
		if metrics.BenchmarkStatus == backtest.MetricAvailable {
			excess, ok := new(big.Rat).SetString(metrics.ExcessReturnPercent)
			minimum, _ := new(big.Rat).SetString(report.Policy.MinimumFinalTestExcessReturn)
			if !ok || excess.Cmp(minimum) < 0 {
				status = "fail"
				reason = "final-test excess return is below policy"
			}
		}
		checks = append(checks, ValidationReportCheck{"final_test_thresholds", status, reason})
	}
	if report.Policy.RequireRobustnessDiagnostics {
		if report.Robustness == nil {
			checks = append(checks, ValidationReportCheck{"bias_robustness", "incomplete", "persisted M15.4 robustness evidence is unavailable"})
		} else if biasRobustnessHasFailure(report.Robustness.Checks) {
			checks = append(checks, ValidationReportCheck{"bias_robustness", "fail", "one or more bias/robustness diagnostics failed"})
		} else if !report.Robustness.PromotionEligible || !biasRobustnessChecksEligible(report.Robustness.Checks) {
			checks = append(checks, ValidationReportCheck{"bias_robustness", "incomplete", "one or more bias/robustness evidence sources are incomplete"})
		} else {
			checks = append(checks, ValidationReportCheck{"bias_robustness", "pass", "all bias and robustness diagnostics passed"})
		}
	}
	if report.Policy.RequireUncertaintyAssessment {
		if report.Uncertainty.Status != "available" || report.Uncertainty.Method == "" || !isValidationSHA256(report.Uncertainty.SourceFingerprint) {
			checks = append(checks, ValidationReportCheck{"uncertainty", "incomplete", "a persisted uncertainty assessment with method and source fingerprint is required"})
		} else {
			checks = append(checks, ValidationReportCheck{"uncertainty", "pass", "uncertainty assessment is linked to persisted source evidence"})
		}
	}
	return checks
}

func biasRobustnessHasFailure(checks []BiasRobustnessCheck) bool {
	for _, check := range checks {
		if check.Status == "fail" {
			return true
		}
	}
	return false
}

func validationPromotionChecksPass(checks []ValidationReportCheck) bool {
	if len(checks) == 0 {
		return false
	}
	for _, check := range checks {
		if check.Status != "pass" {
			return false
		}
	}
	return true
}

func cloneValidationUncertainty(u ValidationReportUncertainty) ValidationReportUncertainty {
	u.Limitations = append([]string(nil), u.Limitations...)
	sort.Strings(u.Limitations)
	return u
}
func cloneBiasRobustnessReport(r *BiasRobustnessReport) *BiasRobustnessReport {
	if r == nil {
		return nil
	}
	encoded, _ := json.Marshal(r)
	var cloned BiasRobustnessReport
	_ = json.Unmarshal(encoded, &cloned)
	return &cloned
}
func (r ValidationReportArtifact) Validate() error {
	if r.SchemaVersion != ValidationReportArtifactSchemaVersion {
		return errors.New("unsupported validation report schema")
	}
	expected, err := BuildValidationReportArtifact(r.ExperimentID, r.Protocol, r.Evaluations, r.Robustness, r.Uncertainty, r.Policy)
	if err != nil {
		return err
	}
	if !reflect.DeepEqual(expected.Checks, r.Checks) || expected.PromotionEligible != r.PromotionEligible {
		return errors.New("validation report promotion decision differs from source evidence")
	}
	fp, err := r.calculateFingerprint()
	if err != nil {
		return err
	}
	if !isValidationSHA256(r.Fingerprint) || fp != r.Fingerprint {
		return errors.New("validation report fingerprint mismatch")
	}
	return nil
}
func (r ValidationReportArtifact) calculateFingerprint() (string, error) {
	r.Fingerprint = ""
	payload, err := json.Marshal(r)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(payload)
	return hex.EncodeToString(sum[:]), nil
}
