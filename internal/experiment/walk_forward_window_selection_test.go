package experiment

import (
	"strings"
	"testing"
	"time"
)

func walkForwardSelectionFixture(t *testing.T) (WalkForwardSchedule, Plan, SelectionPolicy, []TrialSelectionEvidence) {
	t.Helper()
	plan, _, policy, candidates := selectionFixture(t)
	duration := plan.BaseInput.Range.End.Sub(plan.BaseInput.Range.Start)
	identity := WalkForwardIdentity{
		DatasetFingerprint:       plan.DatasetFingerprint,
		StrategyFingerprint:      strings.Repeat("b", 64),
		EngineVersion:            plan.BaseInput.EngineVersion,
		MetricVersion:            "metrics-v1",
		ExecutionCostFingerprint: strings.Repeat("c", 64),
	}
	schedule, err := BuildWalkForwardSchedule(
		identity, plan.BaseInput.Range, plan.BaseInput.Scopes,
		WalkForwardSpec{
			Mode: WalkForwardRolling, WindowDuration: duration, StepDuration: duration,
			Ratios:       DefaultSplitRatios(),
			PurgeEmbargo: PurgeEmbargoPolicy{PurgeDuration: time.Hour, EmbargoDuration: time.Hour},
		},
	)
	if err != nil {
		t.Fatalf("build schedule: %v", err)
	}
	return schedule, plan, policy, candidates
}

func TestBuildWalkForwardWindowSelectionBindsCanonicalWindowAndTrainValidation(t *testing.T) {
	schedule, plan, policy, candidates := walkForwardSelectionFixture(t)
	if len(schedule.Windows) != 1 {
		t.Fatalf("windows = %d, want 1", len(schedule.Windows))
	}
	artifact, err := BuildWalkForwardWindowSelection(schedule, schedule.Windows[0].ID, plan, policy, candidates)
	if err != nil {
		t.Fatalf("build window selection: %v", err)
	}
	if artifact.ScheduleFingerprint != schedule.Fingerprint ||
		artifact.WindowID != schedule.Windows[0].ID ||
		artifact.WindowIndex != 0 ||
		artifact.SourceSplitFingerprint != schedule.Windows[0].Split.Fingerprint ||
		artifact.LeakageSafeSplitFingerprint != schedule.Windows[0].LeakageSafeSplit.Fingerprint {
		t.Fatalf("artifact is not bound to canonical window: %+v", artifact)
	}
	if artifact.Selection.Fingerprint == "" || artifact.Fingerprint == "" {
		t.Fatal("selection or envelope fingerprint is empty")
	}
	if err := ValidateWalkForwardWindowSelection(artifact, schedule, plan, policy, candidates); err != nil {
		t.Fatalf("validate canonical window selection: %v", err)
	}
	if err := ValidatePersistedWalkForwardWindowSelection(artifact, schedule, plan); err != nil {
		t.Fatalf("validate persisted window selection: %v", err)
	}
}

func TestBuildWalkForwardWindowSelectionRejectsForeignWindowAndPlanRange(t *testing.T) {
	schedule, plan, policy, candidates := walkForwardSelectionFixture(t)
	if _, err := BuildWalkForwardWindowSelection(schedule, strings.Repeat("f", 64), plan, policy, candidates); err == nil {
		t.Fatal("unknown window ID accepted")
	}
	plan.BaseInput.Range.End = plan.BaseInput.Range.End.Add(time.Hour)
	if _, err := BuildWalkForwardWindowSelection(schedule, schedule.Windows[0].ID, plan, policy, candidates); err == nil {
		t.Fatal("plan range outside canonical window accepted")
	}
}

func TestValidateWalkForwardWindowSelectionRejectsMutatedEnvelopeAndSelection(t *testing.T) {
	schedule, plan, policy, candidates := walkForwardSelectionFixture(t)
	artifact, err := BuildWalkForwardWindowSelection(schedule, schedule.Windows[0].ID, plan, policy, candidates)
	if err != nil {
		t.Fatal(err)
	}
	mutated := artifact
	mutated.WindowIndex++
	if err := ValidateWalkForwardWindowSelection(mutated, schedule, plan, policy, candidates); err == nil {
		t.Fatal("mutated envelope passed fingerprint validation")
	}
	mutated = artifact
	mutated.Selection.SelectedTrialID = "foreign-trial"
	if err := ValidateWalkForwardWindowSelection(mutated, schedule, plan, policy, candidates); err == nil {
		t.Fatal("mutated selection passed fingerprint validation")
	}
}

func TestBuildWalkForwardWindowSelectionRejectsTestPartitionEvidence(t *testing.T) {
	schedule, plan, policy, candidates := walkForwardSelectionFixture(t)
	// BuildSelection's partition-specific validator must reject test evidence
	// even if it is attached to a nominal train/validation candidate record.
	candidates[0].Validation.Partition = PartitionTest
	if _, err := BuildWalkForwardWindowSelection(schedule, schedule.Windows[0].ID, plan, policy, candidates); err == nil {
		t.Fatal("test-partition evidence accepted for window selection")
	}
}

func TestBuildWalkForwardWindowPlanDerivesDeterministicInputsPerWindow(t *testing.T) {
	_, parent, _, _ := walkForwardSelectionFixture(t)
	duration := parent.BaseInput.Range.End.Sub(parent.BaseInput.Range.Start)
	schedule, err := BuildWalkForwardSchedule(
		WalkForwardIdentity{
			DatasetFingerprint:       parent.DatasetFingerprint,
			StrategyFingerprint:      strings.Repeat("b", 64),
			EngineVersion:            parent.BaseInput.EngineVersion,
			MetricVersion:            "metrics-v1",
			ExecutionCostFingerprint: strings.Repeat("c", 64),
		},
		parent.BaseInput.Range, parent.BaseInput.Scopes,
		WalkForwardSpec{
			Mode: WalkForwardRolling, WindowDuration: duration / 2, StepDuration: duration / 2,
			Ratios:       DefaultSplitRatios(),
			PurgeEmbargo: PurgeEmbargoPolicy{PurgeDuration: time.Hour, EmbargoDuration: time.Hour},
		},
	)
	if err != nil {
		t.Fatalf("build two-window schedule: %v", err)
	}
	if len(schedule.Windows) != 2 {
		t.Fatalf("schedule windows = %d, want 2", len(schedule.Windows))
	}
	first, err := BuildWalkForwardWindowPlan(parent, schedule.Windows[0].Range)
	if err != nil {
		t.Fatalf("derive first window plan: %v", err)
	}
	second, err := BuildWalkForwardWindowPlan(parent, schedule.Windows[1].Range)
	if err != nil {
		t.Fatalf("derive second window plan: %v", err)
	}
	replay, err := BuildWalkForwardWindowPlan(parent, schedule.Windows[1].Range)
	if err != nil {
		t.Fatalf("rebuild second window plan: %v", err)
	}
	if first.Fingerprint == second.Fingerprint || second.Fingerprint != replay.Fingerprint {
		t.Fatalf("window plan fingerprints are not distinct and deterministic: first=%s second=%s replay=%s",
			first.Fingerprint, second.Fingerprint, replay.Fingerprint)
	}
	firstInput, err := first.InputForTrial(0)
	if err != nil {
		t.Fatalf("reconstruct first window trial input: %v", err)
	}
	secondInput, err := second.InputForTrial(0)
	if err != nil {
		t.Fatalf("reconstruct second window trial input: %v", err)
	}
	if !sameWalkForwardRange(firstInput.Range, schedule.Windows[0].Range) || !sameWalkForwardRange(secondInput.Range, schedule.Windows[1].Range) ||
		first.Trials[0].ParameterFingerprint != parent.Trials[0].ParameterFingerprint ||
		second.Trials[0].ParameterFingerprint != parent.Trials[0].ParameterFingerprint {
		t.Fatalf("derived window plans do not preserve parameters and exact ranges")
	}
	if !sameWalkForwardRange(parent.BaseInput.Range, schedule.SourceRange) || parent.Fingerprint == "" {
		t.Fatal("deriving window plans mutated the immutable parent plan")
	}
}
