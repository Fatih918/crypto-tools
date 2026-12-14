package experiment

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math/big"
	"regexp"
	"sort"
	"strings"

	"github.com/Fatih918/crypto-tools/internal/backtest"
)

const SelectionSchemaVersion = 2

type SelectionMetric string

const (
	SelectionMetricTotalReturnPercent    SelectionMetric = "total_return_percent"
	SelectionMetricNetExpectancyPerTrade SelectionMetric = "net_expectancy_per_trade"
	SelectionMetricAverageRealizedR      SelectionMetric = "average_realized_r"
	SelectionMetricMaxDrawdownPercent    SelectionMetric = "max_drawdown_percent"
	SelectionMetricExposurePercent       SelectionMetric = "exposure_percent"
	SelectionMetricProfitFactor          SelectionMetric = "profit_factor"
)

type SelectionDirection string

const (
	SelectionMaximize SelectionDirection = "maximize"
	SelectionMinimize SelectionDirection = "minimize"
)

type SelectionPolicy struct {
	ID                       string             `json:"id"`
	Version                  int                `json:"version"`
	PrimaryMetric            SelectionMetric    `json:"primary_metric"`
	Direction                SelectionDirection `json:"direction"`
	MinTrainSamples          int                `json:"min_train_samples"`
	MinValidationSamples     int                `json:"min_validation_samples"`
	MaxValidationDrawdownPct string             `json:"max_validation_drawdown_percent,omitempty"`
	MaxValidationExposurePct string             `json:"max_validation_exposure_percent,omitempty"`
}

func (p SelectionPolicy) Validate() error {
	if strings.TrimSpace(p.ID) == "" || p.ID != strings.TrimSpace(p.ID) || p.Version <= 0 {
		return fmt.Errorf("%w: selection policy identity is invalid", ErrInvalidExperiment)
	}
	switch p.PrimaryMetric {
	case SelectionMetricTotalReturnPercent, SelectionMetricNetExpectancyPerTrade,
		SelectionMetricAverageRealizedR, SelectionMetricMaxDrawdownPercent,
		SelectionMetricExposurePercent, SelectionMetricProfitFactor:
	default:
		return fmt.Errorf("%w: unsupported selection metric %q", ErrInvalidExperiment, p.PrimaryMetric)
	}
	if p.Direction != SelectionMaximize && p.Direction != SelectionMinimize {
		return fmt.Errorf("%w: selection direction must be maximize or minimize", ErrInvalidExperiment)
	}
	if p.MinTrainSamples <= 0 || p.MinValidationSamples <= 0 {
		return fmt.Errorf("%w: minimum train and validation sample counts must be positive", ErrInvalidExperiment)
	}
	for name, value := range map[string]string{
		"maximum validation drawdown": p.MaxValidationDrawdownPct,
		"maximum validation exposure": p.MaxValidationExposurePct,
	} {
		if value == "" {
			continue
		}
		number, err := parseSelectionDecimal(value)
		if err != nil || number.Sign() < 0 {
			return fmt.Errorf("%w: %s must be a non-negative canonical decimal", ErrInvalidExperiment, name)
		}
	}
	return nil
}

type TrialTerminalStatus string

const (
	TrialSucceeded TrialTerminalStatus = "succeeded"
	TrialFailed    TrialTerminalStatus = "failed"
	TrialCancelled TrialTerminalStatus = "cancelled"
)

// PartitionSelectionEvidence is immutable evidence from one M13 execution.
// Range must equal the partition's usable range after purge/embargo.
type PartitionSelectionEvidence struct {
	Partition                       PartitionName               `json:"partition"`
	RunID                           string                      `json:"run_id"`
	ResultFingerprint               string                      `json:"result_fingerprint"`
	InputFingerprint                string                      `json:"input_fingerprint"`
	Range                           backtest.EvaluationRange    `json:"range"`
	DatasetFingerprint              string                      `json:"dataset_fingerprint"`
	Strategy                        backtest.StrategyIdentity   `json:"strategy"`
	ImplementationID                string                      `json:"implementation_id"`
	ParameterFingerprint            string                      `json:"parameter_fingerprint"`
	ExecutionAssumptionsFingerprint string                      `json:"execution_assumptions_fingerprint"`
	EngineVersion                   string                      `json:"engine_version"`
	PerformancePolicy               backtest.PerformancePolicy  `json:"performance_policy"`
	SampleValidation                SampleWindowValidation      `json:"sample_validation"`
	Metrics                         backtest.PerformanceMetrics `json:"metrics"`
}

type TrialSelectionEvidence struct {
	TrialID              string                      `json:"trial_id"`
	Ordinal              int                         `json:"ordinal"`
	ParameterFingerprint string                      `json:"parameter_fingerprint"`
	Status               TrialTerminalStatus         `json:"status"`
	FailureReason        string                      `json:"failure_reason,omitempty"`
	Train                *PartitionSelectionEvidence `json:"train,omitempty"`
	Validation           *PartitionSelectionEvidence `json:"validation,omitempty"`
}

type SelectionDecision struct {
	TrialID                   string              `json:"trial_id"`
	Ordinal                   int                 `json:"ordinal"`
	ParameterFingerprint      string              `json:"parameter_fingerprint"`
	Status                    TrialTerminalStatus `json:"status"`
	Eligible                  bool                `json:"eligible"`
	Reason                    string              `json:"reason,omitempty"`
	ValidationMetric          string              `json:"validation_metric,omitempty"`
	TrainEvidence             string              `json:"train_evidence_fingerprint,omitempty"`
	ValidationEvidence        string              `json:"validation_evidence_fingerprint,omitempty"`
	TrainAcceptedSamples      int                 `json:"train_accepted_samples"`
	TrainRejectedSamples      int                 `json:"train_rejected_samples"`
	ValidationAcceptedSamples int                 `json:"validation_accepted_samples"`
	ValidationRejectedSamples int                 `json:"validation_rejected_samples"`
}

type SelectionResult struct {
	SchemaVersion           int                 `json:"schema_version"`
	PlanFingerprint         string              `json:"plan_fingerprint"`
	DatasetFingerprint      string              `json:"dataset_fingerprint"`
	SourceSplit             string              `json:"source_split_fingerprint"`
	LeakageSafeSplit        string              `json:"leakage_safe_split_fingerprint"`
	Policy                  SelectionPolicy     `json:"policy"`
	PolicyFingerprint       string              `json:"policy_fingerprint"`
	CandidateSetFingerprint string              `json:"candidate_set_fingerprint"`
	Decisions               []SelectionDecision `json:"decisions"`
	SelectedTrialID         string              `json:"selected_trial_id,omitempty"`
	NoSelectionReason       string              `json:"no_selection_reason,omitempty"`
	Fingerprint             string              `json:"fingerprint"`
}

var selectionDecimalPattern = regexp.MustCompile(`^-?(0|[1-9][0-9]*)(\.[0-9]+)?$`)

func parseSelectionDecimal(value string) (*big.Rat, error) {
	if !selectionDecimalPattern.MatchString(value) || value == "-0" ||
		(strings.Contains(value, ".") && strings.HasSuffix(value, "0")) {
		return nil, fmt.Errorf("invalid decimal %q", value)
	}
	number, ok := new(big.Rat).SetString(value)
	if !ok {
		return nil, fmt.Errorf("invalid decimal %q", value)
	}
	return number, nil
}

// BuildSelection deterministically selects one trial using validation metrics
// only. Every enumerated plan trial must be represented by one terminal
// outcome. Train and validation evidence are independently provenance-checked;
// test partition data is neither accepted nor consulted by this API.
func BuildSelection(plan Plan, split LeakageSafeSplit, policy SelectionPolicy, candidates []TrialSelectionEvidence) (SelectionResult, error) {
	if err := policy.Validate(); err != nil {
		return SelectionResult{}, err
	}
	if err := validatePlanForSelection(plan); err != nil {
		return SelectionResult{}, err
	}
	if err := validateLeakageSafeSplit(split); err != nil {
		return SelectionResult{}, fmt.Errorf("%w: leakage-safe split: %v", ErrInvalidExperiment, err)
	}
	if split.DatasetFingerprint != plan.DatasetFingerprint {
		return SelectionResult{}, fmt.Errorf("%w: split dataset does not match experiment plan", ErrInvalidExperiment)
	}
	if !split.Partitions[0].SourceRange.Start.Equal(plan.BaseInput.Range.Start) ||
		!split.Partitions[len(split.Partitions)-1].SourceRange.End.Equal(plan.BaseInput.Range.End) {
		return SelectionResult{}, fmt.Errorf("%w: chronological split range does not match experiment plan", ErrInvalidExperiment)
	}
	if len(candidates) != plan.TrialCount {
		return SelectionResult{}, fmt.Errorf("%w: candidate outcome count %d does not cover all %d plan trials", ErrInvalidExperiment, len(candidates), plan.TrialCount)
	}
	executionFingerprint, err := selectionExecutionFingerprint(plan.BaseInput)
	if err != nil {
		return SelectionResult{}, fmt.Errorf("%w: execution assumptions: %v", ErrInvalidExperiment, err)
	}
	trialsByID := make(map[string]Trial, len(plan.Trials))
	for _, trial := range plan.Trials {
		trialsByID[trial.ID] = trial
	}
	seenIDs := make(map[string]struct{}, len(candidates))
	seenParameters := make(map[string]struct{}, len(candidates))
	ordered := append([]TrialSelectionEvidence(nil), candidates...)
	sort.Slice(ordered, func(i, j int) bool {
		if ordered[i].Ordinal != ordered[j].Ordinal {
			return ordered[i].Ordinal < ordered[j].Ordinal
		}
		return ordered[i].TrialID < ordered[j].TrialID
	})

	result := SelectionResult{
		SchemaVersion: SelectionSchemaVersion, PlanFingerprint: plan.Fingerprint,
		DatasetFingerprint: plan.DatasetFingerprint, SourceSplit: split.SourceSplit,
		LeakageSafeSplit: split.Fingerprint, Policy: policy,
		Decisions: make([]SelectionDecision, 0, len(ordered)),
	}
	result.PolicyFingerprint, err = fingerprintSelectionPolicy(policy)
	if err != nil {
		return SelectionResult{}, err
	}

	type ranked struct {
		decision SelectionDecision
		value    *big.Rat
	}
	eligible := make([]ranked, 0, len(ordered))
	for _, candidate := range ordered {
		trial, exists := trialsByID[candidate.TrialID]
		if !exists || trial.Ordinal != candidate.Ordinal || trial.ParameterFingerprint != candidate.ParameterFingerprint {
			return SelectionResult{}, fmt.Errorf("%w: candidate does not match an exact enumerated plan trial", ErrInvalidExperiment)
		}
		if _, duplicate := seenIDs[candidate.TrialID]; duplicate {
			return SelectionResult{}, fmt.Errorf("%w: duplicate trial outcome %q", ErrInvalidExperiment, candidate.TrialID)
		}
		seenIDs[candidate.TrialID] = struct{}{}
		if _, duplicate := seenParameters[candidate.ParameterFingerprint]; duplicate {
			return SelectionResult{}, fmt.Errorf("%w: duplicate normalized parameter fingerprint", ErrInvalidExperiment)
		}
		seenParameters[candidate.ParameterFingerprint] = struct{}{}

		decision := SelectionDecision{
			TrialID: candidate.TrialID, Ordinal: candidate.Ordinal,
			ParameterFingerprint: candidate.ParameterFingerprint, Status: candidate.Status,
		}
		switch candidate.Status {
		case TrialFailed, TrialCancelled:
			if strings.TrimSpace(candidate.FailureReason) == "" || len(candidate.FailureReason) > 2048 || candidate.Train != nil || candidate.Validation != nil {
				return SelectionResult{}, fmt.Errorf("%w: unsuccessful trial %q requires a failure reason", ErrInvalidExperiment, candidate.TrialID)
			}
			decision.Reason = string(candidate.Status) + ": " + strings.TrimSpace(candidate.FailureReason)
			if candidate.Train != nil {
				if err := validatePartitionEvidence(*candidate.Train, PartitionTrain, plan, split, trial, executionFingerprint); err != nil {
					return SelectionResult{}, err
				}
				decision.TrainEvidence = fingerprintEvidence(*candidate.Train)
				decision.TrainAcceptedSamples, decision.TrainRejectedSamples = sampleValidationCounts(candidate.Train.SampleValidation, PartitionTrain)
			}
			if candidate.Validation != nil {
				if err := validatePartitionEvidence(*candidate.Validation, PartitionValidation, plan, split, trial, executionFingerprint); err != nil {
					return SelectionResult{}, err
				}
				decision.ValidationEvidence = fingerprintEvidence(*candidate.Validation)
				decision.ValidationAcceptedSamples, decision.ValidationRejectedSamples = sampleValidationCounts(candidate.Validation.SampleValidation, PartitionValidation)
			}
		case TrialSucceeded:
			if candidate.FailureReason != "" || candidate.Train == nil || candidate.Validation == nil {
				return SelectionResult{}, fmt.Errorf("%w: successful trial %q requires train and validation evidence", ErrInvalidExperiment, candidate.TrialID)
			}
			if err := validatePartitionEvidence(*candidate.Train, PartitionTrain, plan, split, trial, executionFingerprint); err != nil {
				return SelectionResult{}, err
			}
			if err := validatePartitionEvidence(*candidate.Validation, PartitionValidation, plan, split, trial, executionFingerprint); err != nil {
				return SelectionResult{}, err
			}
			decision.TrainEvidence = fingerprintEvidence(*candidate.Train)
			decision.ValidationEvidence = fingerprintEvidence(*candidate.Validation)
			decision.TrainAcceptedSamples, decision.TrainRejectedSamples = sampleValidationCounts(candidate.Train.SampleValidation, PartitionTrain)
			decision.ValidationAcceptedSamples, decision.ValidationRejectedSamples = sampleValidationCounts(candidate.Validation.SampleValidation, PartitionValidation)

			trainAccepted, trainRejected := sampleValidationCounts(candidate.Train.SampleValidation, PartitionTrain)
			validationAccepted, validationRejected := sampleValidationCounts(candidate.Validation.SampleValidation, PartitionValidation)
			if trainRejected > 0 || validationRejected > 0 {
				decision.Reason = "sample provenance rejected outcomes; aggregate metrics cannot isolate accepted samples"
			} else if trainAccepted < policy.MinTrainSamples {
				decision.Reason = "train accepted sample count is below policy minimum"
			} else if validationAccepted < policy.MinValidationSamples {
				decision.Reason = "validation accepted sample count is below policy minimum"
			} else if overLimit(candidate.Validation.Metrics.MaxDrawdownPercent, policy.MaxValidationDrawdownPct) {
				decision.Reason = "validation maximum drawdown exceeds policy limit"
			} else if overLimit(candidate.Validation.Metrics.ExposurePercent, policy.MaxValidationExposurePct) {
				decision.Reason = "validation exposure exceeds policy limit"
			} else {
				value, metricErr := selectionMetricValue(candidate.Validation.Metrics, policy.PrimaryMetric)
				if metricErr != nil {
					decision.Reason = "validation primary metric unavailable: " + metricErr.Error()
				} else {
					decision.Eligible = true
					decision.ValidationMetric = selectionMetricRawValue(candidate.Validation.Metrics, policy.PrimaryMetric)
					eligible = append(eligible, ranked{decision: decision, value: value})
				}
			}
		default:
			return SelectionResult{}, fmt.Errorf("%w: trial %q is non-terminal or has unknown status %q", ErrInvalidExperiment, candidate.TrialID, candidate.Status)
		}
		result.Decisions = append(result.Decisions, decision)
	}
	if len(eligible) == 0 {
		result.NoSelectionReason = "no candidate satisfies the declared eligibility policy"
	} else {
		sort.Slice(eligible, func(i, j int) bool {
			comparison := eligible[i].value.Cmp(eligible[j].value)
			if comparison == 0 {
				return eligible[i].decision.TrialID < eligible[j].decision.TrialID
			}
			if policy.Direction == SelectionMaximize {
				return comparison > 0
			}
			return comparison < 0
		})
		result.SelectedTrialID = eligible[0].decision.TrialID
	}
	candidatePayload, err := json.Marshal(result.Decisions)
	if err != nil {
		return SelectionResult{}, err
	}
	candidateSum := sha256.Sum256(candidatePayload)
	result.CandidateSetFingerprint = hex.EncodeToString(candidateSum[:])
	result.Fingerprint, err = fingerprintSelectionResult(result)
	if err != nil {
		return SelectionResult{}, err
	}
	return result, nil
}

func validatePlanForSelection(plan Plan) error {
	if plan.SchemaVersion != ExperimentSchemaVersion || plan.TrialCount <= 0 ||
		plan.TrialCount != len(plan.Trials) || plan.TrialCount > HardMaxTrials ||
		plan.Fingerprint == "" || plan.DatasetFingerprint == "" || plan.DatasetCandleCount <= 0 ||
		plan.Strategy.ID == "" || plan.Strategy.Version <= 0 || plan.ImplementationID == "" {
		return fmt.Errorf("%w: experiment plan is incomplete", ErrInvalidExperiment)
	}
	if err := plan.Limits.Validate(); err != nil {
		return fmt.Errorf("%w: resource limits: %v", ErrInvalidExperiment, err)
	}
	if plan.DatasetCandleCount > plan.Limits.MaxCandlesPerTrial {
		return fmt.Errorf("%w: dataset candle count exceeds per-trial limit", ErrExperimentTooLarge)
	}
	if err := plan.BaseInput.Validate(); err != nil {
		return fmt.Errorf("%w: base backtest input: %v", ErrInvalidExperiment, err)
	}
	if plan.BaseInput.Dataset.Fingerprint != plan.DatasetFingerprint ||
		plan.BaseInput.Strategy.Identity != plan.Strategy ||
		plan.BaseInput.Strategy.ImplementationID != plan.ImplementationID {
		return fmt.Errorf("%w: experiment plan immutable identity mismatch", ErrInvalidExperiment)
	}
	if err := validateSelectionFingerprint(plan.Fingerprint); err != nil {
		return fmt.Errorf("%w: plan fingerprint: %v", ErrInvalidExperiment, err)
	}
	if err := validateSelectionFingerprint(plan.DatasetFingerprint); err != nil {
		return fmt.Errorf("%w: dataset fingerprint: %v", ErrInvalidExperiment, err)
	}
	seenIDs := make(map[string]struct{}, len(plan.Trials))
	seenParameters := make(map[string]struct{}, len(plan.Trials))
	for ordinal, trial := range plan.Trials {
		if trial.ID != trialID(plan.Fingerprint, ordinal) || trial.Ordinal != ordinal || trial.ParameterFingerprint == "" || trial.BacktestInputFingerprint == "" {
			return fmt.Errorf("%w: experiment plan contains invalid trial identity", ErrInvalidExperiment)
		}
		if err := validateSelectionFingerprint(trial.ParameterFingerprint); err != nil {
			return fmt.Errorf("%w: trial %d parameter fingerprint: %v", ErrInvalidExperiment, ordinal, err)
		}
		if err := validateSelectionFingerprint(trial.BacktestInputFingerprint); err != nil {
			return fmt.Errorf("%w: trial %d input fingerprint: %v", ErrInvalidExperiment, ordinal, err)
		}
		if !json.Valid(trial.Parameters) {
			return fmt.Errorf("%w: trial %q normalized parameters are invalid JSON", ErrInvalidExperiment, trial.ID)
		}
		canonicalParameters, err := canonicalizeJSON(trial.Parameters)
		if err != nil {
			return fmt.Errorf("%w: trial %q normalized parameters cannot be canonicalized: %v", ErrInvalidExperiment, trial.ID, err)
		}
		parameterSum := sha256.Sum256(canonicalParameters)
		if hex.EncodeToString(parameterSum[:]) != trial.ParameterFingerprint {
			return fmt.Errorf("%w: trial %q normalized parameters or fingerprint are invalid", ErrInvalidExperiment, trial.ID)
		}
		if _, exists := seenIDs[trial.ID]; exists {
			return fmt.Errorf("%w: experiment plan contains duplicate trial IDs", ErrInvalidExperiment)
		}
		if _, exists := seenParameters[trial.ParameterFingerprint]; exists {
			return fmt.Errorf("%w: experiment plan contains duplicate parameter fingerprints", ErrInvalidExperiment)
		}
		seenIDs[trial.ID] = struct{}{}
		seenParameters[trial.ParameterFingerprint] = struct{}{}
		if _, err := plan.InputForTrial(ordinal); err != nil {
			return fmt.Errorf("%w: invalid plan trial %d: %v", ErrInvalidExperiment, ordinal, err)
		}
	}
	payload := struct {
		SchemaVersion      int                       `json:"schema_version"`
		Strategy           backtest.StrategyIdentity `json:"strategy"`
		ImplementationID   string                    `json:"implementation_id"`
		DatasetFingerprint string                    `json:"dataset_fingerprint"`
		DatasetCandleCount int64                     `json:"dataset_candle_count"`
		Limits             ResourceLimits            `json:"limits"`
		TrialInputs        []string                  `json:"trial_inputs"`
	}{ExperimentSchemaVersion, plan.Strategy, plan.ImplementationID, plan.DatasetFingerprint, plan.DatasetCandleCount, plan.Limits, make([]string, len(plan.Trials))}
	for i := range plan.Trials {
		payload.TrialInputs[i] = plan.Trials[i].BacktestInputFingerprint
	}
	fingerprint, err := hashSelectionValue(payload)
	if err != nil || fingerprint != plan.Fingerprint {
		return fmt.Errorf("%w: experiment plan fingerprint mismatch", ErrInvalidExperiment)
	}
	return nil
}

func validatePartitionEvidence(evidence PartitionSelectionEvidence, expectedPartition PartitionName, plan Plan, split LeakageSafeSplit, trial Trial, executionFingerprint string) error {
	if evidence.Partition != expectedPartition {
		return fmt.Errorf("%w: trial %q evidence partition mismatch", ErrInvalidExperiment, trial.ID)
	}
	var partition LeakageSafePartition
	found := false
	for _, item := range split.Partitions {
		if item.Name == expectedPartition {
			partition, found = item, true
			break
		}
	}
	if !found || evidence.Range != partition.UsableRange {
		return fmt.Errorf("%w: trial %q %s range does not match leakage-safe usable range", ErrInvalidExperiment, trial.ID, expectedPartition)
	}
	if evidence.RunID == "" || evidence.DatasetFingerprint != plan.DatasetFingerprint ||
		evidence.Strategy != plan.Strategy || evidence.ImplementationID != plan.ImplementationID ||
		evidence.ParameterFingerprint != trial.ParameterFingerprint ||
		evidence.ExecutionAssumptionsFingerprint != executionFingerprint ||
		evidence.EngineVersion != plan.BaseInput.EngineVersion ||
		evidence.PerformancePolicy != plan.BaseInput.Performance {
		return fmt.Errorf("%w: trial %q %s evidence immutable identity mismatch", ErrInvalidExperiment, trial.ID, expectedPartition)
	}
	for name, fingerprint := range map[string]string{
		"result": evidence.ResultFingerprint, "input": evidence.InputFingerprint,
		"sample validation": evidence.SampleValidation.Fingerprint,
	} {
		if err := validateSelectionFingerprint(fingerprint); err != nil {
			return fmt.Errorf("%w: trial %q %s %s fingerprint: %v", ErrInvalidExperiment, trial.ID, expectedPartition, name, err)
		}
	}
	expectedInput, err := plan.InputForTrial(trial.Ordinal)
	if err != nil {
		return fmt.Errorf("%w: trial %q input reconstruction: %v", ErrInvalidExperiment, trial.ID, err)
	}
	expectedInput.Range = partition.UsableRange
	expectedInputFingerprint, err := backtest.FingerprintBacktestInput(expectedInput)
	if err != nil || evidence.InputFingerprint != expectedInputFingerprint {
		return fmt.Errorf("%w: trial %q %s run input fingerprint mismatch", ErrInvalidExperiment, trial.ID, expectedPartition)
	}
	if evidence.SampleValidation.DatasetFingerprint != plan.DatasetFingerprint || evidence.SampleValidation.LeakageSplit != split.Fingerprint {
		return fmt.Errorf("%w: trial %q %s sample validation identity mismatch", ErrInvalidExperiment, trial.ID, expectedPartition)
	}
	validationFingerprint, err := fingerprintSampleWindowValidation(evidence.SampleValidation)
	if err != nil || validationFingerprint != evidence.SampleValidation.Fingerprint {
		return fmt.Errorf("%w: trial %q %s sample validation fingerprint mismatch", ErrInvalidExperiment, trial.ID, expectedPartition)
	}
	if err := validatePartitionSampleValidation(evidence.SampleValidation, expectedPartition, split); err != nil {
		return fmt.Errorf("%w: trial %q %s sample validation: %v", ErrInvalidExperiment, trial.ID, expectedPartition, err)
	}
	accepted, rejected := sampleValidationCounts(evidence.SampleValidation, expectedPartition)
	if evidence.Metrics.TradeCount != accepted+rejected {
		return fmt.Errorf("%w: trial %q %s metric trade count does not reconcile with sample provenance", ErrInvalidExperiment, trial.ID, expectedPartition)
	}
	if evidence.Metrics.Policy != plan.BaseInput.Performance {
		return fmt.Errorf("%w: trial %q %s metrics policy mismatch", ErrInvalidExperiment, trial.ID, expectedPartition)
	}
	if err := validateSelectionMetrics(evidence.Metrics); err != nil {
		return fmt.Errorf("%w: trial %q %s metrics: %v", ErrInvalidExperiment, trial.ID, expectedPartition, err)
	}
	if _, err := selectionMetricValue(evidence.Metrics, SelectionMetricTotalReturnPercent); err != nil {
		return fmt.Errorf("%w: trial %q %s total return metric: %v", ErrInvalidExperiment, trial.ID, expectedPartition, err)
	}
	return nil
}

func validatePartitionSampleValidation(validation SampleWindowValidation, expected PartitionName, split LeakageSafeSplit) error {
	if validation.SchemaVersion != SampleWindowValidationSchemaVersion ||
		len(validation.Accepted)+len(validation.Rejected) == 0 ||
		len(validation.Accepted)+len(validation.Rejected) > MaxSampleWindows {
		return fmt.Errorf("sample validation schema or sample count is invalid")
	}
	counts := make(map[PartitionName]PartitionSampleCount, len(validation.Counts))
	for _, count := range validation.Counts {
		if _, exists := counts[count.Partition]; exists || count.Accepted < 0 || count.Rejected < 0 {
			return fmt.Errorf("sample validation partition counts are duplicated or negative")
		}
		counts[count.Partition] = count
	}
	if len(counts) != 3 {
		return fmt.Errorf("sample validation must contain exactly three partition counts")
	}
	for _, name := range []PartitionName{PartitionTrain, PartitionValidation, PartitionTest} {
		count, exists := counts[name]
		if !exists {
			return fmt.Errorf("sample validation partition counts are incomplete")
		}
		if name != expected && (count.Accepted != 0 || count.Rejected != 0) {
			return fmt.Errorf("partition evidence contains samples from another partition")
		}
	}
	partitionIndex := map[PartitionName]int{PartitionTrain: 0, PartitionValidation: 1, PartitionTest: 2}[expected]
	usable := backtestRange{start: split.Partitions[partitionIndex].UsableRange.Start, end: split.Partitions[partitionIndex].UsableRange.End}
	seen := make(map[string]struct{}, len(validation.Accepted)+len(validation.Rejected))
	for _, sample := range validation.Accepted {
		if sample.Partition != expected || strings.TrimSpace(sample.SampleID) == "" || sample.SampleID != strings.TrimSpace(sample.SampleID) {
			return fmt.Errorf("accepted sample has invalid identity or partition")
		}
		if _, exists := seen[sample.SampleID]; exists {
			return fmt.Errorf("sample ID is duplicated")
		}
		seen[sample.SampleID] = struct{}{}
		if reason := validateSampleWindow(sample, usable); reason != "" {
			return fmt.Errorf("accepted sample %q fails temporal validation: %s", sample.SampleID, reason)
		}
	}
	for _, sample := range validation.Rejected {
		if sample.Partition != expected || strings.TrimSpace(sample.SampleID) == "" ||
			sample.SampleID != strings.TrimSpace(sample.SampleID) || strings.TrimSpace(sample.Reason) == "" {
			return fmt.Errorf("rejected sample has invalid identity, partition, or reason")
		}
		if _, exists := seen[sample.SampleID]; exists {
			return fmt.Errorf("sample ID is duplicated")
		}
		seen[sample.SampleID] = struct{}{}
	}
	count := counts[expected]
	if count.Accepted != len(validation.Accepted) || count.Rejected != len(validation.Rejected) {
		return fmt.Errorf("partition counts do not reconcile with sample records")
	}
	return nil
}

func validateSelectionMetrics(metrics backtest.PerformanceMetrics) error {
	if metrics.TradeCount < 0 {
		return fmt.Errorf("trade count cannot be negative")
	}
	if (metrics.TradeCount > 0 && metrics.TradeMetricsStatus != backtest.MetricAvailable) ||
		(metrics.TradeCount == 0 && metrics.TradeMetricsStatus != backtest.MetricUnavailable) {
		return fmt.Errorf("trade metric availability does not reconcile with trade count")
	}
	if (metrics.TradeCount > 0 && metrics.ProfitFactorStatus == backtest.MetricUnavailable) ||
		(metrics.TradeCount == 0 && metrics.ProfitFactorStatus != backtest.MetricUnavailable) {
		return fmt.Errorf("profit factor availability does not reconcile with trade count")
	}
	for name, status := range map[string]backtest.MetricAvailability{
		"trade metrics": metrics.TradeMetricsStatus,
		"profit factor": metrics.ProfitFactorStatus,
	} {
		if status != backtest.MetricAvailable && status != backtest.MetricUnavailable && status != backtest.MetricUndefined {
			return fmt.Errorf("%s availability status is invalid", name)
		}
	}
	for name, value := range map[string]string{
		"total return":     metrics.TotalReturnPercent,
		"maximum drawdown": metrics.MaxDrawdownPercent,
		"exposure":         metrics.ExposurePercent,
	} {
		if _, err := parseSelectionDecimal(value); err != nil {
			return fmt.Errorf("%s metric: %w", name, err)
		}
	}
	if metrics.TradeMetricsStatus == backtest.MetricAvailable {
		for name, value := range map[string]string{
			"net expectancy":     metrics.NetExpectancyPerTrade,
			"average realized R": metrics.AverageRealizedR,
		} {
			if _, err := parseSelectionDecimal(value); err != nil {
				return fmt.Errorf("%s metric: %w", name, err)
			}
		}
	}
	if metrics.ProfitFactorStatus == backtest.MetricAvailable {
		if _, err := parseSelectionDecimal(metrics.ProfitFactor); err != nil {
			return fmt.Errorf("profit factor metric: %w", err)
		}
	}
	return nil
}

func sampleValidationCounts(validation SampleWindowValidation, partition PartitionName) (int, int) {
	for _, count := range validation.Counts {
		if count.Partition == partition {
			return count.Accepted, count.Rejected
		}
	}
	return 0, 0
}

func selectionMetricValue(metrics backtest.PerformanceMetrics, metric SelectionMetric) (*big.Rat, error) {
	var value string
	switch metric {
	case SelectionMetricTotalReturnPercent:
		value = metrics.TotalReturnPercent
	case SelectionMetricNetExpectancyPerTrade:
		if metrics.TradeMetricsStatus != backtest.MetricAvailable {
			return nil, fmt.Errorf("trade metrics status is %s", metrics.TradeMetricsStatus)
		}
		value = metrics.NetExpectancyPerTrade
	case SelectionMetricAverageRealizedR:
		if metrics.TradeMetricsStatus != backtest.MetricAvailable {
			return nil, fmt.Errorf("trade metrics status is %s", metrics.TradeMetricsStatus)
		}
		value = metrics.AverageRealizedR
	case SelectionMetricMaxDrawdownPercent:
		value = metrics.MaxDrawdownPercent
	case SelectionMetricExposurePercent:
		value = metrics.ExposurePercent
	case SelectionMetricProfitFactor:
		if metrics.ProfitFactorStatus != backtest.MetricAvailable {
			return nil, fmt.Errorf("profit factor status is %s", metrics.ProfitFactorStatus)
		}
		value = metrics.ProfitFactor
	default:
		return nil, fmt.Errorf("unsupported metric %q", metric)
	}
	number, err := parseSelectionDecimal(value)
	if err != nil {
		return nil, fmt.Errorf("metric value is missing or invalid")
	}
	return number, nil
}

func selectionMetricRawValue(metrics backtest.PerformanceMetrics, metric SelectionMetric) string {
	switch metric {
	case SelectionMetricTotalReturnPercent:
		return metrics.TotalReturnPercent
	case SelectionMetricNetExpectancyPerTrade:
		return metrics.NetExpectancyPerTrade
	case SelectionMetricAverageRealizedR:
		return metrics.AverageRealizedR
	case SelectionMetricMaxDrawdownPercent:
		return metrics.MaxDrawdownPercent
	case SelectionMetricExposurePercent:
		return metrics.ExposurePercent
	case SelectionMetricProfitFactor:
		return metrics.ProfitFactor
	default:
		return ""
	}
}

func overLimit(value, limit string) bool {
	if limit == "" {
		return false
	}
	actual, err := parseSelectionDecimal(value)
	if err != nil {
		return true
	}
	maximum, err := parseSelectionDecimal(limit)
	return err != nil || actual.Cmp(maximum) > 0
}

func selectionExecutionFingerprint(input backtest.BacktestReproducibilityInput) (string, error) {
	payload := struct {
		UniversePolicy string                     `json:"universe_policy"`
		Execution      backtest.ExecutionPolicy   `json:"execution"`
		Portfolio      backtest.PortfolioConfig   `json:"portfolio"`
		TradingCosts   backtest.TradingCostPolicy `json:"trading_costs"`
		CarryCosts     backtest.CarryCostPolicy   `json:"carry_costs"`
		EngineVersion  string                     `json:"engine_version"`
		Performance    backtest.PerformancePolicy `json:"performance"`
	}{input.UniversePolicy, input.Execution, input.Portfolio, input.TradingCosts, input.CarryCosts, input.EngineVersion, input.Performance}
	return hashSelectionValue(payload)
}

func fingerprintSelectionPolicy(policy SelectionPolicy) (string, error) {
	return hashSelectionValue(policy)
}

func fingerprintEvidence(evidence PartitionSelectionEvidence) string {
	sum, _ := hashSelectionValue(evidence)
	return sum
}

func fingerprintSelectionResult(result SelectionResult) (string, error) {
	payload := struct {
		SchemaVersion           int                 `json:"schema_version"`
		PlanFingerprint         string              `json:"plan_fingerprint"`
		DatasetFingerprint      string              `json:"dataset_fingerprint"`
		SourceSplit             string              `json:"source_split_fingerprint"`
		LeakageSafeSplit        string              `json:"leakage_safe_split_fingerprint"`
		PolicyFingerprint       string              `json:"policy_fingerprint"`
		CandidateSetFingerprint string              `json:"candidate_set_fingerprint"`
		Decisions               []SelectionDecision `json:"decisions"`
		SelectedTrialID         string              `json:"selected_trial_id,omitempty"`
		NoSelectionReason       string              `json:"no_selection_reason,omitempty"`
	}{result.SchemaVersion, result.PlanFingerprint, result.DatasetFingerprint, result.SourceSplit, result.LeakageSafeSplit, result.PolicyFingerprint, result.CandidateSetFingerprint, result.Decisions, result.SelectedTrialID, result.NoSelectionReason}
	return hashSelectionValue(payload)
}

func hashSelectionValue(value any) (string, error) {
	encoded, err := json.Marshal(value)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(encoded)
	return hex.EncodeToString(sum[:]), nil
}

func validateSelectionFingerprint(value string) error {
	if len(value) != sha256.Size*2 {
		return fmt.Errorf("must be a SHA-256 digest")
	}
	if _, err := hex.DecodeString(value); err != nil {
		return fmt.Errorf("must be hexadecimal")
	}
	return nil
}
