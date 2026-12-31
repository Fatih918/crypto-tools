package experiment

import (
	"fmt"
	"math/big"
	"strings"
)

const ExecutionStressEvidenceSchemaVersion = 1

// ExecutionStressEvidenceArtifact binds the canonical selection plan to
// baseline and stress evidence derived from immutable M13 records.
type ExecutionStressEvidenceArtifact struct {
	SchemaVersion             int                       `json:"schema_version"`
	ExperimentID              string                    `json:"experiment_id"`
	Plan                      ExecutionStressPlan       `json:"plan"`
	BaselineInputFingerprint  string                    `json:"baseline_input_fingerprint"`
	BaselineResultFingerprint string                    `json:"baseline_result_fingerprint"`
	BaselineNetPnL            string                    `json:"baseline_net_pnl"`
	Scenarios                 []ExecutionStressScenario `json:"scenarios"`
	Fingerprint               string                    `json:"fingerprint"`
}

func BuildExecutionStressEvidenceArtifact(
	experimentID string,
	plan ExecutionStressPlan,
	baselineInputFingerprint, baselineResultFingerprint, baselineNetPnL string,
	scenarios []ExecutionStressScenario,
) (ExecutionStressEvidenceArtifact, error) {
	artifact := ExecutionStressEvidenceArtifact{
		SchemaVersion:             ExecutionStressEvidenceSchemaVersion,
		ExperimentID:              strings.TrimSpace(experimentID),
		Plan:                      plan,
		BaselineInputFingerprint:  baselineInputFingerprint,
		BaselineResultFingerprint: baselineResultFingerprint,
		BaselineNetPnL:            baselineNetPnL,
		Scenarios:                 append([]ExecutionStressScenario(nil), scenarios...),
	}
	if err := artifact.validateContent(); err != nil {
		return ExecutionStressEvidenceArtifact{}, err
	}
	fingerprint, err := fingerprintExecutionStressEvidence(artifact)
	if err != nil {
		return ExecutionStressEvidenceArtifact{}, fmt.Errorf("%w: fingerprint stress evidence: %v", ErrInvalidExperiment, err)
	}
	artifact.Fingerprint = fingerprint
	return artifact, nil
}

func (a ExecutionStressEvidenceArtifact) Validate() error {
	if err := a.validateContent(); err != nil {
		return err
	}
	expected, err := fingerprintExecutionStressEvidence(a)
	if err != nil {
		return err
	}
	if a.Fingerprint != expected {
		return fmt.Errorf("%w: execution stress evidence fingerprint mismatch", ErrInvalidExperiment)
	}
	return nil
}

func (a ExecutionStressEvidenceArtifact) validateContent() error {
	if a.SchemaVersion != ExecutionStressEvidenceSchemaVersion ||
		strings.TrimSpace(a.ExperimentID) != a.ExperimentID || a.ExperimentID == "" ||
		a.Plan.Validate() != nil ||
		!validSensitivityDigest(a.BaselineInputFingerprint) ||
		!validSensitivityDigest(a.BaselineResultFingerprint) ||
		len(a.Scenarios) != len(a.Plan.StressRunIDs) {
		return fmt.Errorf("%w: invalid execution stress evidence identity or source count", ErrInvalidExperiment)
	}
	if _, ok := new(big.Rat).SetString(a.BaselineNetPnL); !ok {
		return fmt.Errorf("%w: invalid baseline net PnL", ErrInvalidExperiment)
	}
	for i, scenario := range a.Scenarios {
		if scenario.ID != a.Plan.StressRunIDs[i] || scenario.RunID != scenario.ID ||
			!validSensitivityDigest(scenario.InputFingerprint) ||
			!validSensitivityDigest(scenario.ResultFingerprint) ||
			!validSensitivityDigest(scenario.NonCostInputFingerprint) ||
			!validSensitivityDigest(scenario.CostPolicyFingerprint) ||
			!scenario.Adverse || scenario.AmbiguousOHLCRule != "stop_first" {
			return fmt.Errorf("%w: invalid or unbound stress scenario at index %d", ErrInvalidExperiment, i)
		}
		if _, ok := new(big.Rat).SetString(scenario.NetPnL); !ok {
			return fmt.Errorf("%w: invalid stress scenario net PnL", ErrInvalidExperiment)
		}
	}
	return nil
}

func fingerprintExecutionStressEvidence(artifact ExecutionStressEvidenceArtifact) (string, error) {
	artifact.Fingerprint = ""
	return fingerprintJSON(artifact)
}
