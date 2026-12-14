package experiment

import (
	"fmt"

	"github.com/Fatih918/crypto-tools/internal/backtest"
	"sort"
	"strings"
)

const SelectionArtifactSchemaVersion = 1

// SelectionPartitionReference points to immutable M13 output and the exact
// sample-provenance validation used for one partition decision.
type SelectionPartitionReference struct {
	Partition                   PartitionName `json:"partition"`
	RunID                       string        `json:"run_id"`
	ResultFingerprint           string        `json:"result_fingerprint"`
	InputFingerprint            string        `json:"input_fingerprint"`
	SampleValidationFingerprint string        `json:"sample_validation_fingerprint"`
	AcceptedSamples             int           `json:"accepted_samples"`
	RejectedSamples             int           `json:"rejected_samples"`
}

// SelectionCandidateReference is the compact, durable index for one plan
// candidate. Full M13 results and sample windows remain in their source stores.
type SelectionCandidateReference struct {
	TrialID              string                       `json:"trial_id"`
	Ordinal              int                          `json:"ordinal"`
	ParameterFingerprint string                       `json:"parameter_fingerprint"`
	Status               TrialTerminalStatus          `json:"status"`
	FailureReason        string                       `json:"failure_reason,omitempty"`
	Train                *SelectionPartitionReference `json:"train,omitempty"`
	Validation           *SelectionPartitionReference `json:"validation,omitempty"`
}

// SelectionArtifact freezes the deterministic selection and durable references
// to every train/validation evidence record. It deliberately contains no test
// partition result or raw sample-window payload.
type SelectionArtifact struct {
	SchemaVersion           int                           `json:"schema_version"`
	PlanFingerprint         string                        `json:"plan_fingerprint"`
	DatasetFingerprint      string                        `json:"dataset_fingerprint"`
	SourceSplitFingerprint  string                        `json:"source_split_fingerprint"`
	LeakageSafeSplit        LeakageSafeSplit              `json:"leakage_safe_split"`
	Policy                  SelectionPolicy               `json:"policy"`
	PolicyFingerprint       string                        `json:"policy_fingerprint"`
	CandidateSetFingerprint string                        `json:"candidate_set_fingerprint"`
	Candidates              []SelectionCandidateReference `json:"candidates"`
	Selection               SelectionResult               `json:"selection"`
	Fingerprint             string                        `json:"fingerprint"`
}

// BuildSelectionArtifact validates all complete evidence through BuildSelection
// before reducing it to bounded durable references.
func BuildSelectionArtifact(
	plan Plan,
	split LeakageSafeSplit,
	policy SelectionPolicy,
	candidates []TrialSelectionEvidence,
) (SelectionArtifact, error) {
	selection, err := BuildSelection(plan, split, policy, candidates)
	if err != nil {
		return SelectionArtifact{}, err
	}
	ordered := append([]TrialSelectionEvidence(nil), candidates...)
	sort.Slice(ordered, func(i, j int) bool {
		if ordered[i].Ordinal != ordered[j].Ordinal {
			return ordered[i].Ordinal < ordered[j].Ordinal
		}
		return ordered[i].TrialID < ordered[j].TrialID
	})
	refs := make([]SelectionCandidateReference, 0, len(ordered))
	for _, candidate := range ordered {
		ref := SelectionCandidateReference{
			TrialID: candidate.TrialID, Ordinal: candidate.Ordinal,
			ParameterFingerprint: candidate.ParameterFingerprint,
			Status:               candidate.Status, FailureReason: candidate.FailureReason,
		}
		if candidate.Train != nil {
			ref.Train = selectionPartitionReference(*candidate.Train, PartitionTrain)
		}
		if candidate.Validation != nil {
			ref.Validation = selectionPartitionReference(*candidate.Validation, PartitionValidation)
		}
		refs = append(refs, ref)
	}
	artifact := SelectionArtifact{
		SchemaVersion:           SelectionArtifactSchemaVersion,
		PlanFingerprint:         plan.Fingerprint,
		DatasetFingerprint:      plan.DatasetFingerprint,
		SourceSplitFingerprint:  split.SourceSplit,
		LeakageSafeSplit:        split,
		Policy:                  policy,
		PolicyFingerprint:       selection.PolicyFingerprint,
		CandidateSetFingerprint: selection.CandidateSetFingerprint,
		Candidates:              refs,
		Selection:               selection,
	}
	fingerprint, err := fingerprintSelectionArtifact(artifact)
	if err != nil {
		return SelectionArtifact{}, fmt.Errorf("%w: fingerprint selection artifact: %v", ErrInvalidExperiment, err)
	}
	artifact.Fingerprint = fingerprint
	if err := ValidateSelectionArtifact(artifact, plan); err != nil {
		return SelectionArtifact{}, err
	}
	return artifact, nil
}

func selectionPartitionReference(evidence PartitionSelectionEvidence, partition PartitionName) *SelectionPartitionReference {
	accepted, rejected := sampleValidationCounts(evidence.SampleValidation, partition)
	return &SelectionPartitionReference{
		Partition:                   partition,
		RunID:                       evidence.RunID,
		ResultFingerprint:           evidence.ResultFingerprint,
		InputFingerprint:            evidence.InputFingerprint,
		SampleValidationFingerprint: evidence.SampleValidation.Fingerprint,
		AcceptedSamples:             accepted,
		RejectedSamples:             rejected,
	}
}

// ValidateSelectionArtifact verifies the compact artifact envelope against the
// immutable plan. Original full evidence is validated before artifact creation.
func ValidateSelectionArtifact(artifact SelectionArtifact, plan Plan) error {
	if err := validatePlanForSelection(plan); err != nil {
		return fmt.Errorf("%w: selection artifact plan: %v", ErrInvalidExperiment, err)
	}
	if artifact.SchemaVersion != SelectionArtifactSchemaVersion ||
		artifact.PlanFingerprint != plan.Fingerprint ||
		artifact.DatasetFingerprint != plan.DatasetFingerprint ||
		artifact.SourceSplitFingerprint != artifact.LeakageSafeSplit.SourceSplit ||
		artifact.Selection.PlanFingerprint != plan.Fingerprint ||
		artifact.Selection.DatasetFingerprint != plan.DatasetFingerprint ||
		artifact.Selection.SourceSplit != artifact.SourceSplitFingerprint ||
		artifact.Selection.LeakageSafeSplit != artifact.LeakageSafeSplit.Fingerprint ||
		artifact.Selection.Policy != artifact.Policy ||
		artifact.Selection.PolicyFingerprint != artifact.PolicyFingerprint ||
		artifact.Selection.CandidateSetFingerprint != artifact.CandidateSetFingerprint ||
		len(artifact.Candidates) != plan.TrialCount ||
		len(artifact.Selection.Decisions) != plan.TrialCount {
		return fmt.Errorf("%w: selection artifact identity or candidate coverage mismatch", ErrInvalidExperiment)
	}
	if err := validateLeakageSafeSplit(artifact.LeakageSafeSplit); err != nil {
		return fmt.Errorf("%w: selection artifact split: %v", ErrInvalidExperiment, err)
	}
	if err := artifact.Policy.Validate(); err != nil {
		return err
	}
	expectedPolicyFingerprint, err := fingerprintSelectionPolicy(artifact.Policy)
	if err != nil || expectedPolicyFingerprint != artifact.PolicyFingerprint {
		return fmt.Errorf("%w: selection policy fingerprint mismatch", ErrInvalidExperiment)
	}
	if !artifact.LeakageSafeSplit.Partitions[0].SourceRange.Start.Equal(plan.BaseInput.Range.Start) ||
		!artifact.LeakageSafeSplit.Partitions[len(artifact.LeakageSafeSplit.Partitions)-1].SourceRange.End.Equal(plan.BaseInput.Range.End) {
		return fmt.Errorf("%w: selection artifact split does not cover immutable plan range", ErrInvalidExperiment)
	}
	if err := validateSelectionFingerprint(artifact.PolicyFingerprint); err != nil {
		return fmt.Errorf("%w: policy fingerprint: %v", ErrInvalidExperiment, err)
	}
	if err := validateSelectionFingerprint(artifact.CandidateSetFingerprint); err != nil {
		return fmt.Errorf("%w: candidate-set fingerprint: %v", ErrInvalidExperiment, err)
	}
	if err := validateSelectionFingerprint(artifact.Selection.Fingerprint); err != nil {
		return fmt.Errorf("%w: selection fingerprint: %v", ErrInvalidExperiment, err)
	}
	expectedSelectionFingerprint, err := fingerprintSelectionResult(artifact.Selection)
	if err != nil || expectedSelectionFingerprint != artifact.Selection.Fingerprint {
		return fmt.Errorf("%w: selection result fingerprint mismatch", ErrInvalidExperiment)
	}
	seen := make(map[string]struct{}, len(artifact.Candidates))
	for index, candidate := range artifact.Candidates {
		trial := plan.Trials[index]
		decision := artifact.Selection.Decisions[index]
		if candidate.TrialID != trial.ID || candidate.Ordinal != trial.Ordinal ||
			candidate.ParameterFingerprint != trial.ParameterFingerprint ||
			candidate.TrialID != decision.TrialID || candidate.Ordinal != decision.Ordinal ||
			candidate.ParameterFingerprint != decision.ParameterFingerprint ||
			candidate.Status != decision.Status {
			return fmt.Errorf("%w: candidate reference %d does not match immutable plan/decision", ErrInvalidExperiment, index)
		}
		if _, exists := seen[candidate.TrialID]; exists {
			return fmt.Errorf("%w: duplicate candidate reference %q", ErrInvalidExperiment, candidate.TrialID)
		}
		seen[candidate.TrialID] = struct{}{}
		switch candidate.Status {
		case TrialSucceeded:
			if candidate.FailureReason != "" || candidate.Train == nil || candidate.Validation == nil {
				return fmt.Errorf("%w: successful candidate %q requires both partition references", ErrInvalidExperiment, candidate.TrialID)
			}
		case TrialFailed, TrialCancelled:
			if strings.TrimSpace(candidate.FailureReason) == "" || candidate.Train != nil || candidate.Validation != nil {
				return fmt.Errorf("%w: unsuccessful candidate %q has invalid evidence references", ErrInvalidExperiment, candidate.TrialID)
			}
		default:
			return fmt.Errorf("%w: candidate %q is not terminal", ErrInvalidExperiment, candidate.TrialID)
		}
		for _, item := range []struct {
			ref       *SelectionPartitionReference
			partition PartitionName
		}{{candidate.Train, PartitionTrain}, {candidate.Validation, PartitionValidation}} {
			if item.ref == nil {
				continue
			}
			if item.ref.Partition != item.partition || strings.TrimSpace(item.ref.RunID) == "" ||
				item.ref.AcceptedSamples < 0 || item.ref.RejectedSamples < 0 ||
				item.ref.AcceptedSamples+item.ref.RejectedSamples <= 0 {
				return fmt.Errorf("%w: candidate %q has malformed %s evidence reference", ErrInvalidExperiment, candidate.TrialID, item.partition)
			}
			for name, digest := range map[string]string{
				"result":            item.ref.ResultFingerprint,
				"input":             item.ref.InputFingerprint,
				"sample validation": item.ref.SampleValidationFingerprint,
			} {
				if err := validateSelectionFingerprint(digest); err != nil {
					return fmt.Errorf("%w: candidate %q %s %s fingerprint: %v", ErrInvalidExperiment, candidate.TrialID, item.partition, name, err)
				}
			}
			expectedInput, err := plan.InputForTrial(candidate.Ordinal)
			if err != nil {
				return fmt.Errorf("%w: reconstruct candidate %q input: %v", ErrInvalidExperiment, candidate.TrialID, err)
			}
			for _, partition := range artifact.LeakageSafeSplit.Partitions {
				if partition.Name == item.partition {
					expectedInput.Range = partition.UsableRange
					break
				}
			}
			expectedInputFingerprint, err := backtest.FingerprintBacktestInput(expectedInput)
			if err != nil || expectedInputFingerprint != item.ref.InputFingerprint {
				return fmt.Errorf("%w: candidate %q %s input fingerprint does not match immutable plan", ErrInvalidExperiment, candidate.TrialID, item.partition)
			}
		}
		if candidate.Status == TrialFailed || candidate.Status == TrialCancelled {
			if decision.Reason != string(candidate.Status)+": "+strings.TrimSpace(candidate.FailureReason) {
				return fmt.Errorf("%w: unsuccessful candidate %q failure reason differs from selection decision", ErrInvalidExperiment, candidate.TrialID)
			}
		}
		if (candidate.Train == nil) != (decision.TrainEvidence == "") ||
			(candidate.Validation == nil) != (decision.ValidationEvidence == "") {
			return fmt.Errorf("%w: candidate %q evidence references differ from selection decision", ErrInvalidExperiment, candidate.TrialID)
		}
		if candidate.Train != nil &&
			(candidate.Train.AcceptedSamples != decision.TrainAcceptedSamples ||
				candidate.Train.RejectedSamples != decision.TrainRejectedSamples) {
			return fmt.Errorf("%w: candidate %q train sample counts differ from selection decision", ErrInvalidExperiment, candidate.TrialID)
		}
		if candidate.Validation != nil &&
			(candidate.Validation.AcceptedSamples != decision.ValidationAcceptedSamples ||
				candidate.Validation.RejectedSamples != decision.ValidationRejectedSamples) {
			return fmt.Errorf("%w: candidate %q validation sample counts differ from selection decision", ErrInvalidExperiment, candidate.TrialID)
		}
	}
	fingerprint, err := fingerprintSelectionArtifact(artifact)
	if err != nil || fingerprint != artifact.Fingerprint {
		return fmt.Errorf("%w: selection artifact fingerprint mismatch", ErrInvalidExperiment)
	}
	return nil
}

func fingerprintSelectionArtifact(artifact SelectionArtifact) (string, error) {
	payload := struct {
		SchemaVersion           int                           `json:"schema_version"`
		PlanFingerprint         string                        `json:"plan_fingerprint"`
		DatasetFingerprint      string                        `json:"dataset_fingerprint"`
		SourceSplitFingerprint  string                        `json:"source_split_fingerprint"`
		LeakageSafeSplit        LeakageSafeSplit              `json:"leakage_safe_split"`
		Policy                  SelectionPolicy               `json:"policy"`
		PolicyFingerprint       string                        `json:"policy_fingerprint"`
		CandidateSetFingerprint string                        `json:"candidate_set_fingerprint"`
		Candidates              []SelectionCandidateReference `json:"candidates"`
		SelectionFingerprint    string                        `json:"selection_fingerprint"`
	}{
		artifact.SchemaVersion, artifact.PlanFingerprint, artifact.DatasetFingerprint,
		artifact.SourceSplitFingerprint, artifact.LeakageSafeSplit, artifact.Policy,
		artifact.PolicyFingerprint, artifact.CandidateSetFingerprint, artifact.Candidates,
		artifact.Selection.Fingerprint,
	}
	return hashSelectionValue(payload)
}
