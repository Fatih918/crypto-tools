package experiment

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"regexp"
	"sort"
	"strings"

	"github.com/Fatih918/crypto-tools/internal/backtest"
)

const (
	SelectionPolicySchemaVersion = 1
	SelectionResultSchemaVersion = 1
	MaxSelectionCandidates       = HardMaxTrials
)

type SelectionMetric string

const (
	SelectionMetricTotalReturnPercent    SelectionMetric = "total_return_percent"
	SelectionMetricNetExpectancyPerTrade SelectionMetric = "net_expectancy_per_trade"
	SelectionMetricAverageRealizedR      SelectionMetric = "average_realized_r"
	SelectionMetricProfitFactor          SelectionMetric = "profit_factor"
	SelectionMetricMaxDrawdownPercent    SelectionMetric = "max_drawdown_percent"
	SelectionMetricExposurePercent       SelectionMetric = "exposure_percent"
)

type SelectionDirection string

const (
	SelectionMaximize SelectionDirection = "maximize"
	SelectionMinimize SelectionDirection = "minimize"
)

type SelectionPolicy struct {
	SchemaVersion                    int                `json:"schema_version"`
	ID                               string             `json:"id"`
	Version                          int                `json:"version"`
	PrimaryMetric                    SelectionMetric    `json:"primary_metric"`
	Direction                        SelectionDirection `json:"direction"`
	MinimumTrainSamples              int                `json:"minimum_train_samples"`
	MinimumValidationSamples         int                `json:"minimum_validation_samples"`
	MaximumValidationDrawdownPercent string             `json:"maximum_validation_drawdown_percent,omitempty"`
	MaximumValidationExposurePercent string             `json:"maximum_validation_exposure_percent,omitempty"`
}

func (p SelectionPolicy) Validate() error {
	if p.SchemaVersion != SelectionPolicySchemaVersion || strings.TrimSpace(p.ID) == "" || p.Version <= 0 {
		return errors.New("selection policy schema, ID, and positive version are required")
	}
	switch p.PrimaryMetric {
	case SelectionMetricTotalReturnPercent, SelectionMetricNetExpectancyPerTrade,
		SelectionMetricAverageRealizedR, SelectionMetricProfitFactor,
		SelectionMetricMaxDrawdownPercent, SelectionMetricExposurePercent:
	default:
		return fmt.Errorf("unsupported primary selection metric %q", p.PrimaryMetric)
	}
	if p.Direction != SelectionMaximize && p.Direction != SelectionMinimize {
		return errors.New("selection direction must be maximize or minimize")
	}
	if p.MinimumTrainSamples < 1 || p.MinimumValidationSamples < 1 {
		return errors.New("minimum train and validation sample counts must be positive")
	}
	for name, value := range map[string]string{
		"maximum validation drawdown": p.MaximumValidationDrawdownPercent,
		"maximum validation exposure": p.MaximumValidationExposurePercent,
	} {
		if value == "" {
			continue
		}
		number, err := parseSelectionDecimal(value)
		if err != nil || number.Sign() < 0 {
			return fmt.Errorf("%s must be a non-negative canonical decimal", name)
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

type SelectionPartitionEvidence struct {
	Partition                PartitionName               `json:"partition"`
	BacktestRunID            string                      `json:"backtest_run_id"`
	ResultFingerprint        string                      `json:"result_fingerprint"`
	PlanFingerprint          string                      `json:"plan_fingerprint"`
	TrialID                  string                      `json:"trial_id"`
	BacktestInputFingerprint string                      `json:"backtest_input_fingerprint"`
	ParameterFingerprint     string                      `json:"parameter_fingerprint"`
	DatasetFingerprint       string                      `json:"dataset_fingerprint"`
	SplitFingerprint         string                      `json:"split_fingerprint"`
	ExecutionFingerprint     string                      `json:"execution_fingerprint"`
	Range                    backtest.EvaluationRange    `json:"range"`
	SampleValidation         SampleWindowValidation      `json:"sample_validation"`
	Metrics                  backtest.PerformanceMetrics `json:"metrics"`
}

type SelectionTrialEvidence struct {
	TrialID       string                      `json:"trial_id"`
	Status        TrialTerminalStatus         `json:"status"`
	FailureReason string                      `json:"failure_reason,omitempty"`
	Train         *SelectionPartitionEvidence `json:"train,omitempty"`
	Validation    *SelectionPartitionEvidence `json:"validation,omitempty"`
}

type SelectionCandidateResult struct {
	TrialID                               string              `json:"trial_id"`
	Ordinal                               int                 `json:"ordinal"`
	ParameterFingerprint                  string              `json:"parameter_fingerprint"`
	Status                                TrialTerminalStatus `json:"status"`
	TrainRunID                            string              `json:"train_run_id,omitempty"`
	TrainInputFingerprint                 string              `json:"train_input_fingerprint,omitempty"`
	TrainResultFingerprint                string              `json:"train_result_fingerprint,omitempty"`
	TrainSampleValidationFingerprint      string              `json:"train_sample_validation_fingerprint,omitempty"`
	ValidationRunID                       string              `json:"validation_run_id,omitempty"`
	ValidationInputFingerprint            string              `json:"validation_input_fingerprint,omitempty"`
	ValidationResultFingerprint           string              `json:"validation_result_fingerprint,omitempty"`
	ValidationSampleValidationFingerprint string              `json:"validation_sample_validation_fingerprint,omitempty"`
	ExecutionFingerprint                  string              `json:"execution_fingerprint,omitempty"`
	Eligible                              bool                `json:"eligible"`
	IneligibleReason                      string              `json:"ineligible_reason,omitempty"`
	ValidationMetric                      string              `json:"validation_metric,omitempty"`
}

type SelectionResult struct {
	SchemaVersion      int                        `json:"schema_version"`
	Policy             SelectionPolicy            `json:"policy"`
	PlanFingerprint    string                     `json:"plan_fingerprint"`
	DatasetFingerprint string                     `json:"dataset_fingerprint"`
	SplitFingerprint   string                     `json:"split_fingerprint"`
	Candidates         []SelectionCandidateResult `json:"candidates"`
	SelectedTrialID    string                     `json:"selected_trial_id,omitempty"`
	NoSelectionReason  string                     `json:"no_selection_reason,omitempty"`
	Fingerprint        string                     `json:"fingerprint"`
}

type selectionFingerprintPayload struct {
	SchemaVersion      int                        `json:"schema_version"`
	Policy             SelectionPolicy            `json:"policy"`
	PlanFingerprint    string                     `json:"plan_fingerprint"`
	DatasetFingerprint string                     `json:"dataset_fingerprint"`
	SplitFingerprint   string                     `json:"split_fingerprint"`
	Candidates         []SelectionCandidateResult `json:"candidates"`
	SelectedTrialID    string                     `json:"selected_trial_id,omitempty"`
	NoSelectionReason  string                     `json:"no_selection_reason,omitempty"`
}

// SelectParameters deterministically ranks a complete terminal candidate set
// using validation evidence only. Training evidence is used for provenance and
// predeclared minimum-sample eligibility; test-partition evidence is rejected.
func SelectParameters(plan Plan, split LeakageSafeSplit, policy SelectionPolicy, evidence []SelectionTrialEvidence) (SelectionResult, error) {
	if err := policy.Validate(); err != nil {
		return SelectionResult{}, fmt.Errorf("%w: selection policy: %v", ErrInvalidExperiment, err)
	}
	if err := validateLeakageSafeSplit(split); err != nil {
		return SelectionResult{}, fmt.Errorf("%w: leakage-safe split: %v", ErrInvalidExperiment, err)
	}
	if err := validateSelectionPlan(plan); err != nil {
		return SelectionResult{}, fmt.Errorf("%w: experiment plan: %v", ErrInvalidExperiment, err)
	}
	if plan.DatasetFingerprint != split.DatasetFingerprint {
		return SelectionResult{}, fmt.Errorf("%w: plan and split dataset fingerprints differ", ErrInvalidExperiment)
	}
	if !split.Partitions[0].SourceRange.Start.Equal(plan.BaseInput.Range.Start) ||
		!split.Partitions[2].SourceRange.End.Equal(plan.BaseInput.Range.End) {
		return SelectionResult{}, fmt.Errorf("%w: chronological split source range differs from the immutable experiment input range", ErrInvalidExperiment)
	}
	if len(evidence) != plan.TrialCount || len(evidence) == 0 || len(evidence) > MaxSelectionCandidates {
		return SelectionResult{}, fmt.Errorf("%w: evidence must contain every one of %d plan trials", ErrInvalidExperiment, plan.TrialCount)
	}

	byID := make(map[string]SelectionTrialEvidence, len(evidence))
	for _, item := range evidence {
		if strings.TrimSpace(item.TrialID) == "" {
			return SelectionResult{}, fmt.Errorf("%w: candidate trial ID is required", ErrInvalidExperiment)
		}
		if _, exists := byID[item.TrialID]; exists {
			return SelectionResult{}, fmt.Errorf("%w: duplicate candidate trial %q", ErrInvalidExperiment, item.TrialID)
		}
		if item.Status != TrialSucceeded && item.Status != TrialFailed && item.Status != TrialCancelled {
			return SelectionResult{}, fmt.Errorf("%w: trial %q is not terminal", ErrInvalidExperiment, item.TrialID)
		}
		byID[item.TrialID] = item
	}

	result := SelectionResult{
		SchemaVersion: SelectionResultSchemaVersion, Policy: policy,
		PlanFingerprint: plan.Fingerprint, DatasetFingerprint: plan.DatasetFingerprint,
		SplitFingerprint: split.Fingerprint,
		Candidates:       make([]SelectionCandidateResult, 0, len(plan.Trials)),
	}
	type rankedCandidate struct {
		result SelectionCandidateResult
		value  *big.Rat
	}
	ranked := make([]rankedCandidate, 0, len(plan.Trials))
	var commonExecutionFingerprint string
	var commonMetricPolicy backtest.PerformancePolicy
	var aggregateSampleCount int64
	for _, trial := range plan.Trials {
		item, exists := byID[trial.ID]
		if !exists {
			return SelectionResult{}, fmt.Errorf("%w: missing terminal evidence for trial %q", ErrInvalidExperiment, trial.ID)
		}
		candidate := SelectionCandidateResult{
			TrialID: trial.ID, Ordinal: trial.Ordinal,
			ParameterFingerprint: trial.ParameterFingerprint, Status: item.Status,
		}
		if item.Status != TrialSucceeded {
			if strings.TrimSpace(item.FailureReason) == "" || len(item.FailureReason) > 2048 || item.Train != nil || item.Validation != nil {
				return SelectionResult{}, fmt.Errorf("%w: unsuccessful trial %q must have a reason and no partition results", ErrInvalidExperiment, trial.ID)
			}
			candidate.IneligibleReason = item.FailureReason
			result.Candidates = append(result.Candidates, candidate)
			continue
		}
		if item.FailureReason != "" || item.Train == nil || item.Validation == nil {
			return SelectionResult{}, fmt.Errorf("%w: successful trial %q requires train and validation evidence only", ErrInvalidExperiment, trial.ID)
		}
		if err := validateSelectionPartitionEvidence(*item.Train, PartitionTrain, plan, trial, split); err != nil {
			return SelectionResult{}, fmt.Errorf("%w: trial %q train evidence: %v", ErrInvalidExperiment, trial.ID, err)
		}
		if err := validateSelectionPartitionEvidence(*item.Validation, PartitionValidation, plan, trial, split); err != nil {
			return SelectionResult{}, fmt.Errorf("%w: trial %q validation evidence: %v", ErrInvalidExperiment, trial.ID, err)
		}
		if item.Train.ExecutionFingerprint != item.Validation.ExecutionFingerprint {
			return SelectionResult{}, fmt.Errorf("%w: trial %q train/validation execution assumptions differ", ErrInvalidExperiment, trial.ID)
		}
		if commonExecutionFingerprint == "" {
			commonExecutionFingerprint = item.Train.ExecutionFingerprint
			commonMetricPolicy = item.Train.Metrics.Policy
		}
		if item.Train.ExecutionFingerprint != commonExecutionFingerprint ||
			item.Train.Metrics.Policy != commonMetricPolicy ||
			item.Validation.Metrics.Policy != commonMetricPolicy {
			return SelectionResult{}, fmt.Errorf("%w: candidate execution or metric policies are not comparable", ErrInvalidExperiment)
		}

		candidate.TrainRunID = item.Train.BacktestRunID
		candidate.TrainInputFingerprint = item.Train.BacktestInputFingerprint
		candidate.TrainResultFingerprint = item.Train.ResultFingerprint
		candidate.TrainSampleValidationFingerprint = item.Train.SampleValidation.Fingerprint
		candidate.ValidationRunID = item.Validation.BacktestRunID
		candidate.ValidationInputFingerprint = item.Validation.BacktestInputFingerprint
		candidate.ValidationResultFingerprint = item.Validation.ResultFingerprint
		candidate.ValidationSampleValidationFingerprint = item.Validation.SampleValidation.Fingerprint
		candidate.ExecutionFingerprint = item.Validation.ExecutionFingerprint
		aggregateSampleCount += int64(len(item.Train.SampleValidation.Accepted) + len(item.Train.SampleValidation.Rejected) +
			len(item.Validation.SampleValidation.Accepted) + len(item.Validation.SampleValidation.Rejected))
		if aggregateSampleCount > plan.Limits.MaxTotalCandles {
			return SelectionResult{}, fmt.Errorf("%w: selection sample evidence exceeds the experiment aggregate candle budget", ErrExperimentTooLarge)
		}
		trainCount := acceptedSampleCount(item.Train.SampleValidation, PartitionTrain)
		validationCount := acceptedSampleCount(item.Validation.SampleValidation, PartitionValidation)
		trainRejected := rejectedSampleCount(item.Train.SampleValidation, PartitionTrain)
		validationRejected := rejectedSampleCount(item.Validation.SampleValidation, PartitionValidation)
		switch {
		case item.Train.Metrics.TradeCount != trainCount+trainRejected ||
			item.Validation.Metrics.TradeCount != validationCount+validationRejected:
			return SelectionResult{}, fmt.Errorf("%w: trial %q metric trade counts do not reconcile with sample provenance", ErrInvalidExperiment, trial.ID)
		case trainRejected > 0 || validationRejected > 0:
			candidate.IneligibleReason = "sample provenance rejected outcomes; aggregate metrics cannot isolate accepted samples"
		case trainCount < policy.MinimumTrainSamples:
			candidate.IneligibleReason = "minimum accepted training sample count not met"
		case validationCount < policy.MinimumValidationSamples:
			candidate.IneligibleReason = "minimum accepted validation sample count not met"
		default:
			drawdownExceeded, err := exceedsOptionalLimit(item.Validation.Metrics.MaxDrawdownPercent, policy.MaximumValidationDrawdownPercent)
			if err != nil {
				return SelectionResult{}, fmt.Errorf("%w: trial %q validation drawdown: %v", ErrInvalidExperiment, trial.ID, err)
			}
			exposureExceeded, err := exceedsOptionalLimit(item.Validation.Metrics.ExposurePercent, policy.MaximumValidationExposurePercent)
			if err != nil {
				return SelectionResult{}, fmt.Errorf("%w: trial %q validation exposure: %v", ErrInvalidExperiment, trial.ID, err)
			}
			switch {
			case drawdownExceeded:
				candidate.IneligibleReason = "maximum validation drawdown constraint exceeded"
			case exposureExceeded:
				candidate.IneligibleReason = "maximum validation exposure constraint exceeded"
			default:
				value, decimal, available, err := selectionMetricValue(item.Validation.Metrics, policy.PrimaryMetric)
				if err != nil {
					return SelectionResult{}, fmt.Errorf("%w: trial %q validation metric: %v", ErrInvalidExperiment, trial.ID, err)
				}
				if !available {
					candidate.IneligibleReason = "primary validation metric is unavailable or undefined"
				} else {
					candidate.Eligible = true
					candidate.ValidationMetric = decimal
					ranked = append(ranked, rankedCandidate{result: candidate, value: value})
				}
			}
		}
		result.Candidates = append(result.Candidates, candidate)
	}
	if len(byID) != len(plan.Trials) {
		return SelectionResult{}, fmt.Errorf("%w: candidate evidence contains unknown trial IDs", ErrInvalidExperiment)
	}

	if len(ranked) == 0 {
		result.NoSelectionReason = "no candidate satisfies the declared eligibility policy"
	} else {
		sort.Slice(ranked, func(i, j int) bool {
			comparison := ranked[i].value.Cmp(ranked[j].value)
			if comparison == 0 {
				return ranked[i].result.TrialID < ranked[j].result.TrialID
			}
			if policy.Direction == SelectionMaximize {
				return comparison > 0
			}
			return comparison < 0
		})
		result.SelectedTrialID = ranked[0].result.TrialID
	}
	sort.Slice(result.Candidates, func(i, j int) bool {
		if result.Candidates[i].Ordinal == result.Candidates[j].Ordinal {
			return result.Candidates[i].TrialID < result.Candidates[j].TrialID
		}
		return result.Candidates[i].Ordinal < result.Candidates[j].Ordinal
	})
	fingerprint, err := fingerprintSelectionResult(result)
	if err != nil {
		return SelectionResult{}, fmt.Errorf("%w: fingerprint selection result: %v", ErrInvalidExperiment, err)
	}
	result.Fingerprint = fingerprint
	return result, nil
}

func validateSelectionPlan(plan Plan) error {
	if plan.SchemaVersion != ExperimentSchemaVersion || plan.TrialCount <= 0 ||
		plan.TrialCount != len(plan.Trials) || plan.TrialCount > HardMaxTrials ||
		plan.Fingerprint == "" || plan.DatasetFingerprint == "" || plan.DatasetCandleCount <= 0 ||
		plan.Strategy.ID == "" || plan.Strategy.Version <= 0 || plan.ImplementationID == "" {
		return errors.New("plan identity or trial count is incomplete")
	}
	if err := plan.Limits.Validate(); err != nil {
		return err
	}
	if plan.DatasetCandleCount > plan.Limits.MaxCandlesPerTrial {
		return errors.New("dataset candle count exceeds per-trial plan limit")
	}
	if err := plan.BaseInput.Validate(); err != nil {
		return fmt.Errorf("base backtest input: %w", err)
	}
	if plan.BaseInput.Dataset.Fingerprint != plan.DatasetFingerprint ||
		plan.BaseInput.Strategy.Identity != plan.Strategy ||
		plan.BaseInput.Strategy.ImplementationID != plan.ImplementationID {
		return errors.New("base backtest input identity differs from experiment plan")
	}
	if err := validateSHA256(plan.Fingerprint); err != nil {
		return fmt.Errorf("plan fingerprint: %w", err)
	}
	if err := validateSHA256(plan.DatasetFingerprint); err != nil {
		return fmt.Errorf("dataset fingerprint: %w", err)
	}
	seenIDs := make(map[string]struct{}, len(plan.Trials))
	seenParameters := make(map[string]struct{}, len(plan.Trials))
	for i, trial := range plan.Trials {
		if trial.Ordinal != i || trial.ID != trialID(plan.Fingerprint, i) {
			return fmt.Errorf("trial %d has invalid ordinal or deterministic ID", i)
		}
		if _, exists := seenIDs[trial.ID]; exists {
			return fmt.Errorf("duplicate trial ID %q", trial.ID)
		}
		seenIDs[trial.ID] = struct{}{}
		if err := validateSHA256(trial.ParameterFingerprint); err != nil {
			return fmt.Errorf("trial %q parameter fingerprint: %w", trial.ID, err)
		}
		parameterSum := sha256.Sum256(trial.Parameters)
		if hex.EncodeToString(parameterSum[:]) != trial.ParameterFingerprint {
			return fmt.Errorf("trial %q parameter fingerprint does not match normalized parameters", trial.ID)
		}
		if err := validateSHA256(trial.BacktestInputFingerprint); err != nil {
			return fmt.Errorf("trial %q input fingerprint: %w", trial.ID, err)
		}
		if _, exists := seenParameters[trial.ParameterFingerprint]; exists {
			return fmt.Errorf("duplicate normalized parameter fingerprint")
		}
		seenParameters[trial.ParameterFingerprint] = struct{}{}
		if !json.Valid(trial.Parameters) {
			return fmt.Errorf("trial %q parameters are invalid JSON", trial.ID)
		}
		if _, err := plan.InputForTrial(trial.Ordinal); err != nil {
			return fmt.Errorf("trial %q input reconstruction: %w", trial.ID, err)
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
	}{
		SchemaVersion: plan.SchemaVersion, Strategy: plan.Strategy,
		ImplementationID: plan.ImplementationID, DatasetFingerprint: plan.DatasetFingerprint,
		DatasetCandleCount: plan.DatasetCandleCount, Limits: plan.Limits,
		TrialInputs: make([]string, len(plan.Trials)),
	}
	for i := range plan.Trials {
		payload.TrialInputs[i] = plan.Trials[i].BacktestInputFingerprint
	}
	encoded, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	sum := sha256.Sum256(encoded)
	if hex.EncodeToString(sum[:]) != plan.Fingerprint {
		return errors.New("plan fingerprint mismatch")
	}
	return nil
}

func validateSelectionPartitionEvidence(item SelectionPartitionEvidence, expected PartitionName, plan Plan, trial Trial, split LeakageSafeSplit) error {
	if item.Partition != expected || strings.TrimSpace(item.BacktestRunID) == "" {
		return errors.New("partition identity and backtest run ID are required")
	}
	for name, value := range map[string]string{
		"result": item.ResultFingerprint, "plan": item.PlanFingerprint,
		"input": item.BacktestInputFingerprint, "parameter": item.ParameterFingerprint, "dataset": item.DatasetFingerprint,
		"split": item.SplitFingerprint, "execution": item.ExecutionFingerprint,
	} {
		if err := validateSHA256(value); err != nil {
			return fmt.Errorf("%s fingerprint: %w", name, err)
		}
	}
	if item.PlanFingerprint != plan.Fingerprint || item.TrialID != trial.ID ||
		item.ParameterFingerprint != trial.ParameterFingerprint ||
		item.DatasetFingerprint != plan.DatasetFingerprint || item.SplitFingerprint != split.Fingerprint {
		return errors.New("partition evidence does not match immutable plan, trial, dataset, or split identity")
	}
	partition := split.Partitions[0]
	if expected == PartitionValidation {
		partition = split.Partitions[1]
	}
	if err := item.Range.Validate(); err != nil {
		return fmt.Errorf("partition evaluation range: %w", err)
	}
	if !item.Range.Start.Equal(partition.UsableRange.Start) || !item.Range.End.Equal(partition.UsableRange.End) {
		return errors.New("partition result range does not exactly match usable split range")
	}
	partitionInput, err := plan.InputForTrial(trial.Ordinal)
	if err != nil {
		return fmt.Errorf("reconstruct trial input: %w", err)
	}
	partitionInput.Range = partition.UsableRange
	expectedInputFingerprint, err := backtest.FingerprintBacktestInput(partitionInput)
	if err != nil {
		return fmt.Errorf("fingerprint partition input: %w", err)
	}
	if item.BacktestInputFingerprint != expectedInputFingerprint {
		return errors.New("partition backtest input fingerprint does not match exact plan trial and usable range")
	}
	validation := item.SampleValidation
	if validation.SchemaVersion != SampleWindowValidationSchemaVersion ||
		validation.DatasetFingerprint != split.DatasetFingerprint ||
		validation.LeakageSplit != split.Fingerprint || validation.Fingerprint == "" {
		return errors.New("sample validation identity is incomplete or mismatched")
	}
	fingerprint, err := fingerprintSampleWindowValidation(validation)
	if err != nil || fingerprint != validation.Fingerprint {
		return errors.New("sample validation fingerprint mismatch")
	}
	if err := validatePartitionSampleValidation(validation, expected, split); err != nil {
		return err
	}
	if err := item.Metrics.Policy.Validate(); err != nil {
		return fmt.Errorf("performance metric policy: %w", err)
	}
	if err := validateSelectionMetrics(item.Metrics); err != nil {
		return err
	}
	return nil
}

func validatePartitionSampleValidation(validation SampleWindowValidation, expected PartitionName, split LeakageSafeSplit) error {
	if len(validation.Accepted)+len(validation.Rejected) == 0 ||
		len(validation.Accepted)+len(validation.Rejected) > MaxSampleWindows {
		return errors.New("sample validation evidence count is outside supported bounds")
	}
	counts := make(map[PartitionName]PartitionSampleCount, len(validation.Counts))
	for _, count := range validation.Counts {
		if _, exists := counts[count.Partition]; exists {
			return errors.New("duplicate sample validation partition count")
		}
		if count.Accepted < 0 || count.Rejected < 0 {
			return errors.New("sample validation counts cannot be negative")
		}
		counts[count.Partition] = count
	}
	if len(counts) != 3 {
		return errors.New("sample validation must include all three partition counts")
	}
	for _, name := range []PartitionName{PartitionTrain, PartitionValidation, PartitionTest} {
		count, exists := counts[name]
		if !exists {
			return errors.New("sample validation partition counts are incomplete")
		}
		if name != expected && (count.Accepted != 0 || count.Rejected != 0) {
			return errors.New("partition-specific sample validation contains samples from another partition")
		}
	}
	partitionIndex := 0
	if expected == PartitionValidation {
		partitionIndex = 1
	} else if expected == PartitionTest {
		partitionIndex = 2
	}
	usable := backtestRange{start: split.Partitions[partitionIndex].UsableRange.Start, end: split.Partitions[partitionIndex].UsableRange.End}
	accepted := 0
	seen := make(map[string]struct{}, len(validation.Accepted)+len(validation.Rejected))
	for _, sample := range validation.Accepted {
		if sample.Partition != expected || strings.TrimSpace(sample.SampleID) == "" {
			return errors.New("accepted sample has wrong partition or blank ID")
		}
		if _, exists := seen[sample.SampleID]; exists {
			return errors.New("duplicate sample ID in validation artifact")
		}
		if reason := validateSampleWindow(sample, usable); reason != "" {
			return fmt.Errorf("accepted sample %q fails temporal validation: %s", sample.SampleID, reason)
		}
		seen[sample.SampleID] = struct{}{}
		accepted++
	}
	rejected := 0
	for _, sample := range validation.Rejected {
		if sample.Partition != expected || strings.TrimSpace(sample.SampleID) == "" || strings.TrimSpace(sample.Reason) == "" {
			return errors.New("rejected sample has wrong partition, blank ID, or missing reason")
		}
		if _, exists := seen[sample.SampleID]; exists {
			return errors.New("duplicate sample ID in validation artifact")
		}
		seen[sample.SampleID] = struct{}{}
		rejected++
	}
	count := counts[expected]
	if count.Accepted != accepted || count.Rejected != rejected || accepted+rejected == 0 {
		return errors.New("sample validation counts do not reconcile to the accepted/rejected records")
	}
	return nil
}

func validateSelectionMetrics(metrics backtest.PerformanceMetrics) error {
	if metrics.TradeCount < 0 {
		return errors.New("metric trade count cannot be negative")
	}
	if (metrics.TradeCount > 0 && metrics.TradeMetricsStatus != backtest.MetricAvailable) ||
		(metrics.TradeCount == 0 && metrics.TradeMetricsStatus != backtest.MetricUnavailable) {
		return errors.New("trade metric availability does not reconcile with trade count")
	}
	if (metrics.TradeCount > 0 && metrics.ProfitFactorStatus == backtest.MetricUnavailable) ||
		(metrics.TradeCount == 0 && metrics.ProfitFactorStatus != backtest.MetricUnavailable) {
		return errors.New("profit factor availability does not reconcile with trade count")
	}
	for name, status := range map[string]backtest.MetricAvailability{
		"trade metrics": metrics.TradeMetricsStatus,
		"profit factor": metrics.ProfitFactorStatus,
		"benchmark":     metrics.BenchmarkStatus,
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

func acceptedSampleCount(validation SampleWindowValidation, partition PartitionName) int {
	for _, count := range validation.Counts {
		if count.Partition == partition {
			return count.Accepted
		}
	}
	return 0
}

func rejectedSampleCount(validation SampleWindowValidation, partition PartitionName) int {
	for _, count := range validation.Counts {
		if count.Partition == partition {
			return count.Rejected
		}
	}
	return 0
}

func selectionMetricValue(metrics backtest.PerformanceMetrics, metric SelectionMetric) (*big.Rat, string, bool, error) {
	value := ""
	available := true
	switch metric {
	case SelectionMetricTotalReturnPercent:
		value = metrics.TotalReturnPercent
	case SelectionMetricNetExpectancyPerTrade:
		available = metrics.TradeMetricsStatus == backtest.MetricAvailable
		value = metrics.NetExpectancyPerTrade
	case SelectionMetricAverageRealizedR:
		available = metrics.TradeMetricsStatus == backtest.MetricAvailable
		value = metrics.AverageRealizedR
	case SelectionMetricProfitFactor:
		available = metrics.ProfitFactorStatus == backtest.MetricAvailable
		value = metrics.ProfitFactor
	case SelectionMetricMaxDrawdownPercent:
		value = metrics.MaxDrawdownPercent
	case SelectionMetricExposurePercent:
		value = metrics.ExposurePercent
	default:
		return nil, "", false, fmt.Errorf("unsupported metric %q", metric)
	}
	if !available || value == "" {
		return nil, "", false, nil
	}
	number, err := parseSelectionDecimal(value)
	if err != nil {
		return nil, "", false, fmt.Errorf("invalid metric decimal %q", value)
	}
	return number, value, true, nil
}

func exceedsOptionalLimit(value, limit string) (bool, error) {
	if limit == "" {
		return false, nil
	}
	if value == "" {
		return false, errors.New("constrained validation metric is unavailable")
	}
	actual, err := parseSelectionDecimal(value)
	if err != nil {
		return false, fmt.Errorf("invalid validation metric decimal %q", value)
	}
	maximum, err := parseSelectionDecimal(limit)
	if err != nil {
		return false, fmt.Errorf("invalid policy limit decimal %q", limit)
	}
	return actual.Cmp(maximum) > 0, nil
}

var selectionDecimalPattern = regexp.MustCompile(`^-?(0|[1-9][0-9]*)(\.[0-9]+)?$`)

func parseSelectionDecimal(value string) (*big.Rat, error) {
	if !selectionDecimalPattern.MatchString(value) {
		return nil, errors.New("value must be a finite canonical decimal")
	}
	number, ok := new(big.Rat).SetString(value)
	if !ok {
		return nil, errors.New("invalid decimal")
	}
	return number, nil
}

func validateSHA256(value string) error {
	if len(value) != sha256.Size*2 {
		return errors.New("must be a 64-character SHA-256 digest")
	}
	if _, err := hex.DecodeString(value); err != nil {
		return errors.New("must be hexadecimal")
	}
	return nil
}

func fingerprintSelectionResult(result SelectionResult) (string, error) {
	payload := selectionFingerprintPayload{
		SchemaVersion: result.SchemaVersion, Policy: result.Policy,
		PlanFingerprint: result.PlanFingerprint, DatasetFingerprint: result.DatasetFingerprint,
		SplitFingerprint: result.SplitFingerprint, Candidates: result.Candidates,
		SelectedTrialID: result.SelectedTrialID, NoSelectionReason: result.NoSelectionReason,
	}
	encoded, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(encoded)
	return hex.EncodeToString(sum[:]), nil
}
