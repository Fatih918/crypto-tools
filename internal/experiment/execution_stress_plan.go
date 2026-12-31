package experiment

import (
	"fmt"
	"sort"
	"strings"
)

const (
	ExecutionStressPlanSchemaVersion = 1
	MaxExecutionStressRuns           = 16
	MinExecutionStressRuns           = 2
)

// ExecutionStressPlan is the immutable, deterministic declaration of which
// succeeded M13 runs are intended to be compared against one baseline.
type ExecutionStressPlan struct {
	SchemaVersion int      `json:"schema_version"`
	BaselineRunID string   `json:"baseline_run_id"`
	StressRunIDs  []string `json:"stress_run_ids"`
	Fingerprint   string   `json:"fingerprint"`
}

func BuildExecutionStressPlan(baselineRunID string, stressRunIDs []string) (ExecutionStressPlan, error) {
	if strings.TrimSpace(baselineRunID) != baselineRunID || baselineRunID == "" ||
		len(stressRunIDs) < MinExecutionStressRuns || len(stressRunIDs) > MaxExecutionStressRuns {
		return ExecutionStressPlan{}, fmt.Errorf("%w: baseline and 2..16 stress run IDs are required", ErrInvalidExperiment)
	}
	ids := append([]string(nil), stressRunIDs...)
	sort.Strings(ids)
	for i, id := range ids {
		if strings.TrimSpace(id) != id || id == "" || id == baselineRunID {
			return ExecutionStressPlan{}, fmt.Errorf("%w: invalid or baseline stress run ID", ErrInvalidExperiment)
		}
		if i > 0 && ids[i-1] == id {
			return ExecutionStressPlan{}, fmt.Errorf("%w: duplicate stress run ID", ErrInvalidExperiment)
		}
	}
	plan := ExecutionStressPlan{
		SchemaVersion: ExecutionStressPlanSchemaVersion,
		BaselineRunID: baselineRunID,
		StressRunIDs:  ids,
	}
	fingerprint, err := fingerprintExecutionStressPlan(plan)
	if err != nil {
		return ExecutionStressPlan{}, fmt.Errorf("%w: fingerprint execution stress plan: %v", ErrInvalidExperiment, err)
	}
	plan.Fingerprint = fingerprint
	return plan, nil
}

func (p ExecutionStressPlan) Validate() error {
	expected, err := BuildExecutionStressPlan(p.BaselineRunID, p.StressRunIDs)
	if err != nil {
		return err
	}
	if p.SchemaVersion != expected.SchemaVersion || p.Fingerprint != expected.Fingerprint ||
		len(p.StressRunIDs) != len(expected.StressRunIDs) {
		return fmt.Errorf("%w: execution stress plan fingerprint or schema mismatch", ErrInvalidExperiment)
	}
	for i := range expected.StressRunIDs {
		if p.StressRunIDs[i] != expected.StressRunIDs[i] {
			return fmt.Errorf("%w: execution stress plan IDs are not in canonical order", ErrInvalidExperiment)
		}
	}
	return nil
}

func fingerprintExecutionStressPlan(plan ExecutionStressPlan) (string, error) {
	plan.Fingerprint = ""
	return fingerprintJSON(plan)
}
