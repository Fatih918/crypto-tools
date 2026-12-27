package experiment

import (
	"strings"
	"testing"
)

func TestBuildWalkForwardWindowTestExecutionBindsExactScheduleSelectionAndTestRange(t *testing.T) {
	schedule, plan, policy, candidates := walkForwardSelectionFixture(t)
	selection, err := BuildWalkForwardWindowSelection(schedule, schedule.Windows[0].ID, plan, policy, candidates)
	if err != nil {
		t.Fatalf("build canonical window selection: %v", err)
	}
	execution, input, err := BuildWalkForwardWindowTestExecution(
		"experiment-acceptance", schedule, schedule.Windows[0].ID, plan, selection,
	)
	if err != nil {
		t.Fatalf("build walk-forward test execution: %v", err)
	}
	testRange := schedule.Windows[0].LeakageSafeSplit.Partitions[2]
	if execution.SchemaVersion != WalkForwardWindowTestExecutionSchemaVersion ||
		execution.ID != "walk_forward_test_"+execution.Fingerprint ||
		execution.ExperimentID != "experiment-acceptance" ||
		execution.ScheduleFingerprint != schedule.Fingerprint ||
		execution.WindowID != schedule.Windows[0].ID ||
		execution.WindowIndex != schedule.Windows[0].Index ||
		execution.SelectionFingerprint != selection.Fingerprint ||
		execution.SelectedTrialID != selection.Selection.SelectedTrialID ||
		execution.PlanFingerprint != plan.Fingerprint ||
		execution.DatasetFingerprint != schedule.Identity.DatasetFingerprint ||
		execution.StrategyFingerprint != schedule.Identity.StrategyFingerprint ||
		execution.EngineVersion != schedule.Identity.EngineVersion ||
		execution.MetricVersion != schedule.Identity.MetricVersion ||
		execution.ExecutionCostFingerprint != schedule.Identity.ExecutionCostFingerprint ||
		execution.SplitFingerprint != schedule.Windows[0].Split.Fingerprint ||
		execution.LeakageSafeSplitFingerprint != schedule.Windows[0].LeakageSafeSplit.Fingerprint ||
		execution.TestRange != testRange.UsableRange ||
		execution.CandleCount != testRange.CandleCount {
		t.Fatalf("execution identity is not bound to the canonical window: %+v", execution)
	}
	if input.Range != testRange.UsableRange || execution.InputFingerprint == "" {
		t.Fatalf("M13 input is not scoped to exact test usable range: input=%+v execution=%+v", input.Range, execution)
	}
	if err := ValidateWalkForwardWindowTestExecution(execution, schedule, plan, selection); err != nil {
		t.Fatalf("validate canonical execution identity: %v", err)
	}
}

func TestBuildWalkForwardWindowTestExecutionRejectsForeignScheduleWindowAndSelection(t *testing.T) {
	schedule, plan, policy, candidates := walkForwardSelectionFixture(t)
	selection, err := BuildWalkForwardWindowSelection(schedule, schedule.Windows[0].ID, plan, policy, candidates)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := BuildWalkForwardWindowTestExecution(
		"", schedule, schedule.Windows[0].ID, plan, selection,
	); err == nil {
		t.Fatal("empty experiment ID accepted")
	}
	if _, _, err := BuildWalkForwardWindowTestExecution(
		"experiment-acceptance", schedule, strings.Repeat("f", 64), plan, selection,
	); err == nil {
		t.Fatal("unknown window accepted")
	}
	foreign := selection
	foreign.ScheduleFingerprint = strings.Repeat("a", 64)
	if _, _, err := BuildWalkForwardWindowTestExecution(
		"experiment-acceptance", schedule, schedule.Windows[0].ID, plan, foreign,
	); err == nil {
		t.Fatal("selection from another schedule accepted")
	}
}

func TestValidateWalkForwardWindowTestExecutionRejectsTamperedIdentity(t *testing.T) {
	schedule, plan, policy, candidates := walkForwardSelectionFixture(t)
	selection, err := BuildWalkForwardWindowSelection(schedule, schedule.Windows[0].ID, plan, policy, candidates)
	if err != nil {
		t.Fatal(err)
	}
	execution, _, err := BuildWalkForwardWindowTestExecution(
		"experiment-acceptance", schedule, schedule.Windows[0].ID, plan, selection,
	)
	if err != nil {
		t.Fatal(err)
	}
	execution.TestRange.End = execution.TestRange.End.Add(1)
	if err := ValidateWalkForwardWindowTestExecution(execution, schedule, plan, selection); err == nil {
		t.Fatal("tampered test range passed canonical reconstruction")
	}
}
