package experiment

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"

	"github.com/Fatih918/crypto-tools/internal/backtest"
)

const WalkForwardWindowSelectionSchemaVersion = 2

// WalkForwardWindowSelection is an immutable selection result scoped to exactly
// one canonical window in one persisted walk-forward schedule. It contains no
// test-partition evidence and cannot be reused for another window.
type WalkForwardWindowSelection struct {
	SchemaVersion               int                      `json:"schema_version"`
	ScheduleFingerprint         string                   `json:"schedule_fingerprint"`
	WindowID                    string                   `json:"window_id"`
	WindowIndex                 int                      `json:"window_index"`
	WindowRange                 backtest.EvaluationRange `json:"window_range"`
	SourceSplitFingerprint      string                   `json:"source_split_fingerprint"`
	LeakageSafeSplitFingerprint string                   `json:"leakage_safe_split_fingerprint"`
	Identity                    WalkForwardIdentity      `json:"identity"`
	PlanFingerprint             string                   `json:"plan_fingerprint"`
	WindowPlanFingerprint       string                   `json:"window_plan_fingerprint"`
	Selection                   SelectionResult          `json:"selection"`
	SelectionArtifact           SelectionArtifact        `json:"selection_artifact"`
	Fingerprint                 string                   `json:"fingerprint"`
}

// BuildWalkForwardWindowSelection independently selects candidates using only
// train/validation evidence from the supplied canonical schedule window.
func BuildWalkForwardWindowSelection(
	schedule WalkForwardSchedule,
	windowID string,
	plan Plan,
	policy SelectionPolicy,
	candidates []TrialSelectionEvidence,
) (WalkForwardWindowSelection, error) {
	if err := ValidateWalkForwardSchedule(schedule); err != nil {
		return WalkForwardWindowSelection{}, fmt.Errorf("%w: schedule: %v", ErrInvalidExperiment, err)
	}
	window, err := findCanonicalWalkForwardWindow(schedule, windowID)
	if err != nil {
		return WalkForwardWindowSelection{}, err
	}
	if err := validatePlanForSelection(plan); err != nil {
		return WalkForwardWindowSelection{}, fmt.Errorf("%w: parent experiment plan: %v", ErrInvalidExperiment, err)
	}
	if plan.DatasetFingerprint != schedule.Identity.DatasetFingerprint ||
		plan.BaseInput.Dataset.Fingerprint != schedule.Identity.DatasetFingerprint ||
		plan.BaseInput.EngineVersion != schedule.Identity.EngineVersion ||
		!sameWalkForwardRange(plan.BaseInput.Range, schedule.SourceRange) {
		return WalkForwardWindowSelection{}, fmt.Errorf("%w: parent plan dataset, engine, or source range differs from canonical schedule", ErrInvalidExperiment)
	}
	windowPlan, err := BuildWalkForwardWindowPlan(plan, window.Range)
	if err != nil {
		return WalkForwardWindowSelection{}, fmt.Errorf("%w: derive canonical window plan: %v", ErrInvalidExperiment, err)
	}
	if window.Split.DatasetFingerprint != schedule.Identity.DatasetFingerprint ||
		window.LeakageSafeSplit.DatasetFingerprint != schedule.Identity.DatasetFingerprint ||
		window.LeakageSafeSplit.SourceSplit != window.Split.Fingerprint {
		return WalkForwardWindowSelection{}, fmt.Errorf("%w: canonical window split identity is inconsistent", ErrInvalidExperiment)
	}

	selectionArtifact, err := BuildSelectionArtifact(windowPlan, window.LeakageSafeSplit, policy, candidates)
	if err != nil {
		return WalkForwardWindowSelection{}, fmt.Errorf("%w: build window selection artifact: %v", ErrInvalidExperiment, err)
	}
	selection := selectionArtifact.Selection
	artifact := WalkForwardWindowSelection{
		SchemaVersion:               WalkForwardWindowSelectionSchemaVersion,
		ScheduleFingerprint:         schedule.Fingerprint,
		WindowID:                    window.ID,
		WindowIndex:                 window.Index,
		WindowRange:                 window.Range,
		SourceSplitFingerprint:      window.Split.Fingerprint,
		LeakageSafeSplitFingerprint: window.LeakageSafeSplit.Fingerprint,
		Identity:                    schedule.Identity,
		PlanFingerprint:             plan.Fingerprint,
		WindowPlanFingerprint:       windowPlan.Fingerprint,
		Selection:                   selection,
		SelectionArtifact:           selectionArtifact,
	}
	artifact.Fingerprint, err = fingerprintWalkForwardWindowSelection(artifact)
	if err != nil {
		return WalkForwardWindowSelection{}, fmt.Errorf("%w: fingerprint window selection: %v", ErrInvalidExperiment, err)
	}
	return artifact, nil
}

// ValidatePersistedWalkForwardWindowSelection verifies a stored artifact using only
// immutable persisted inputs. Full candidate evidence is verified separately by
// the database repository against the referenced M13 runs.
func ValidatePersistedWalkForwardWindowSelection(
	artifact WalkForwardWindowSelection,
	schedule WalkForwardSchedule,
	plan Plan,
) error {
	if artifact.SchemaVersion != WalkForwardWindowSelectionSchemaVersion {
		return fmt.Errorf("%w: unsupported window-selection schema version %d", ErrInvalidExperiment, artifact.SchemaVersion)
	}
	if err := ValidateWalkForwardSchedule(schedule); err != nil {
		return fmt.Errorf("%w: schedule: %v", ErrInvalidExperiment, err)
	}
	window, err := findCanonicalWalkForwardWindow(schedule, artifact.WindowID)
	if err != nil {
		return err
	}
	if plan.BaseInput.Range != schedule.SourceRange {
		return fmt.Errorf("%w: parent plan range differs from canonical schedule source range", ErrInvalidExperiment)
	}
	windowPlan, err := BuildWalkForwardWindowPlan(plan, window.Range)
	if err != nil {
		return fmt.Errorf("%w: derive canonical window plan: %v", ErrInvalidExperiment, err)
	}
	if err := ValidateSelectionArtifact(artifact.SelectionArtifact, windowPlan); err != nil {
		return fmt.Errorf("%w: embedded selection artifact: %v", ErrInvalidExperiment, err)
	}
	if artifact.ScheduleFingerprint != schedule.Fingerprint ||
		artifact.WindowID != window.ID || artifact.WindowIndex != window.Index ||
		!sameWalkForwardRange(artifact.WindowRange, window.Range) ||
		artifact.SourceSplitFingerprint != window.Split.Fingerprint ||
		artifact.LeakageSafeSplitFingerprint != window.LeakageSafeSplit.Fingerprint ||
		artifact.Identity != schedule.Identity ||
		artifact.PlanFingerprint != plan.Fingerprint ||
		artifact.WindowPlanFingerprint != windowPlan.Fingerprint ||
		artifact.Selection.Fingerprint != artifact.SelectionArtifact.Selection.Fingerprint ||
		artifact.SelectionArtifact.SourceSplitFingerprint != window.Split.Fingerprint ||
		artifact.SelectionArtifact.LeakageSafeSplit.Fingerprint != window.LeakageSafeSplit.Fingerprint ||
		plan.DatasetFingerprint != schedule.Identity.DatasetFingerprint ||
		plan.BaseInput.EngineVersion != schedule.Identity.EngineVersion ||
		plan.BaseInput.Range != schedule.SourceRange {
		return fmt.Errorf("%w: persisted window-selection identity differs from canonical schedule or plan", ErrInvalidExperiment)
	}
	actual, err := fingerprintWalkForwardWindowSelection(artifact)
	if err != nil || artifact.Fingerprint == "" || artifact.Fingerprint != actual {
		return fmt.Errorf("%w: persisted window-selection fingerprint mismatch", ErrInvalidExperiment)
	}
	return nil
}

// ValidateWalkForwardWindowSelection rebuilds the selection from the supplied
// canonical schedule, plan, policy, and train/validation evidence. It checks
// both the supplied payload digest and equality with the rebuilt artifact.
func ValidateWalkForwardWindowSelection(
	artifact WalkForwardWindowSelection,
	schedule WalkForwardSchedule,
	plan Plan,
	policy SelectionPolicy,
	candidates []TrialSelectionEvidence,
) error {
	if artifact.SchemaVersion != WalkForwardWindowSelectionSchemaVersion {
		return fmt.Errorf("%w: unsupported window-selection schema version %d", ErrInvalidExperiment, artifact.SchemaVersion)
	}
	actual, err := fingerprintWalkForwardWindowSelection(artifact)
	if err != nil {
		return fmt.Errorf("%w: fingerprint supplied window selection: %v", ErrInvalidExperiment, err)
	}
	if artifact.Fingerprint == "" || artifact.Fingerprint != actual {
		return fmt.Errorf("%w: supplied window-selection fingerprint mismatch", ErrInvalidExperiment)
	}
	window, err := findCanonicalWalkForwardWindow(schedule, artifact.WindowID)
	if err != nil {
		return err
	}
	windowPlan, err := BuildWalkForwardWindowPlan(plan, window.Range)
	if err != nil {
		return fmt.Errorf("%w: derive canonical window plan: %v", ErrInvalidExperiment, err)
	}
	if err := ValidateSelectionArtifact(artifact.SelectionArtifact, windowPlan); err != nil {
		return fmt.Errorf("%w: embedded durable selection artifact: %v", ErrInvalidExperiment, err)
	}
	expected, err := BuildWalkForwardWindowSelection(schedule, artifact.WindowID, plan, policy, candidates)
	if err != nil {
		return err
	}
	if expected.Fingerprint != actual {
		return fmt.Errorf("%w: window-selection payload differs from canonical selection", ErrInvalidExperiment)
	}
	return nil
}

func findCanonicalWalkForwardWindow(schedule WalkForwardSchedule, windowID string) (WalkForwardWindow, error) {
	if windowID == "" {
		return WalkForwardWindow{}, fmt.Errorf("%w: window ID is required", ErrInvalidExperiment)
	}
	var found *WalkForwardWindow
	for i := range schedule.Windows {
		window := &schedule.Windows[i]
		if window.ID != windowID {
			continue
		}
		if found != nil {
			return WalkForwardWindow{}, fmt.Errorf("%w: duplicate canonical window ID %q", ErrInvalidExperiment, windowID)
		}
		found = window
	}
	if found == nil {
		return WalkForwardWindow{}, fmt.Errorf("%w: window %q is not in canonical schedule", ErrInvalidExperiment, windowID)
	}
	return *found, nil
}

func fingerprintWalkForwardWindowSelection(artifact WalkForwardWindowSelection) (string, error) {
	payload := struct {
		SchemaVersion               int                      `json:"schema_version"`
		ScheduleFingerprint         string                   `json:"schedule_fingerprint"`
		WindowID                    string                   `json:"window_id"`
		WindowIndex                 int                      `json:"window_index"`
		WindowRange                 backtest.EvaluationRange `json:"window_range"`
		SourceSplitFingerprint      string                   `json:"source_split_fingerprint"`
		LeakageSafeSplitFingerprint string                   `json:"leakage_safe_split_fingerprint"`
		Identity                    WalkForwardIdentity      `json:"identity"`
		PlanFingerprint             string                   `json:"plan_fingerprint"`
		WindowPlanFingerprint       string                   `json:"window_plan_fingerprint"`
		Selection                   SelectionResult          `json:"selection"`
		SelectionArtifact           SelectionArtifact        `json:"selection_artifact"`
	}{
		artifact.SchemaVersion, artifact.ScheduleFingerprint, artifact.WindowID,
		artifact.WindowIndex, artifact.WindowRange, artifact.SourceSplitFingerprint,
		artifact.LeakageSafeSplitFingerprint, artifact.Identity, artifact.PlanFingerprint,
		artifact.WindowPlanFingerprint, artifact.Selection, artifact.SelectionArtifact,
	}
	encoded, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(encoded)
	return hex.EncodeToString(sum[:]), nil
}
