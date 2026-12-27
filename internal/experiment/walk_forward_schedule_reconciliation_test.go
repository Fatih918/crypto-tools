package experiment

import (
	"strings"
	"testing"
	"time"

	"github.com/Fatih918/crypto-tools/internal/backtest"
)

func TestReconcileWalkForwardSchedulePendingAndSkippedAreDeterministic(t *testing.T) {
	schedule := reconciliationScheduleFixture(t)
	got, err := ReconcileWalkForwardSchedule("experiment-1", schedule, nil, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got.ExecutableCount != len(schedule.Windows) || got.SkippedCount != len(schedule.Skipped) ||
		len(got.Windows) != got.ExecutableCount+got.SkippedCount {
		t.Fatalf("unexpected counts: %+v", got)
	}
	if got.Windows[0].State != WalkForwardSelectionPending {
		t.Fatalf("first executable window state = %s", got.Windows[0].State)
	}
	last := got.Windows[len(got.Windows)-1]
	if last.State != WalkForwardSkipped || last.SkipReason != schedule.Skipped[0].Reason {
		t.Fatalf("skipped window was not preserved: %+v", last)
	}
}

func TestReconcileWalkForwardScheduleRejectsOrphanAndDuplicateArtifacts(t *testing.T) {
	schedule := reconciliationScheduleFixture(t)
	window := schedule.Windows[0]
	selection := WalkForwardWindowSelection{ScheduleFingerprint: schedule.Fingerprint, WindowID: window.ID,
		WindowIndex: window.Index, Identity: schedule.Identity, Fingerprint: strings.Repeat("a", 64)}
	if _, err := ReconcileWalkForwardSchedule("experiment-1", schedule, []WalkForwardWindowSelection{selection, selection}, nil, nil, nil); err == nil {
		t.Fatal("duplicate selection accepted")
	}
	selection.WindowID = strings.Repeat("b", 64)
	if _, err := ReconcileWalkForwardSchedule("experiment-1", schedule, []WalkForwardWindowSelection{selection}, nil, nil, nil); err == nil {
		t.Fatal("orphan selection accepted")
	}
}

func TestReconcileWalkForwardScheduleMarksExecutionWithoutLifecycleAsIntegrityError(t *testing.T) {
	schedule := reconciliationScheduleFixture(t)
	selection, execution := reconciliationArtifacts(schedule)
	got, err := ReconcileWalkForwardSchedule("experiment-1", schedule, []WalkForwardWindowSelection{selection},
		[]WalkForwardWindowTestExecution{execution}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got.Windows[0].State != WalkForwardIntegrityError || got.Windows[0].IntegrityDetail == "" {
		t.Fatalf("missing lifecycle was not marked as integrity_error: %+v", got.Windows[0])
	}
}

func TestReconcileWalkForwardScheduleRequiresEvidenceForSuccess(t *testing.T) {
	schedule := reconciliationScheduleFixture(t)
	selection, execution := reconciliationArtifacts(schedule)
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	events := []WalkForwardWindowLifecycleRecord{
		{ExecutionID: execution.ID, Event: WalkForwardWindowTestExecutionEvent{AttemptNumber: 0, Type: "queued", OccurredAt: now}},
		{ExecutionID: execution.ID, Event: WalkForwardWindowTestExecutionEvent{AttemptNumber: 1, Type: "running", OccurredAt: now.Add(time.Minute), BacktestRunID: "m13-run-1"}},
		{ExecutionID: execution.ID, Event: WalkForwardWindowTestExecutionEvent{AttemptNumber: 1, Type: "succeeded", OccurredAt: now.Add(2 * time.Minute), BacktestRunID: "m13-run-1", ResultFingerprint: strings.Repeat("e", 64)}},
	}
	incomplete, err := ReconcileWalkForwardSchedule("experiment-1", schedule, []WalkForwardWindowSelection{selection},
		[]WalkForwardWindowTestExecution{execution}, events, nil)
	if err != nil {
		t.Fatal(err)
	}
	if incomplete.Windows[0].State != WalkForwardIntegrityError {
		t.Fatalf("successful lifecycle without evidence state = %s, want integrity_error", incomplete.Windows[0].State)
	}
	manifest := WalkForwardWindowEvidenceManifest{
		ExecutionID: execution.ID, ExperimentID: "experiment-1", ScheduleFingerprint: schedule.Fingerprint,
		WindowID: execution.WindowID, SelectionFingerprint: selection.Fingerprint, BacktestRunID: "m13-run-1",
		InputFingerprint: execution.InputFingerprint, ResultFingerprint: strings.Repeat("e", 64), SchemaVersion: 1, SHA256: strings.Repeat("f", 64),
	}
	got, err := ReconcileWalkForwardSchedule("experiment-1", schedule, []WalkForwardWindowSelection{selection},
		[]WalkForwardWindowTestExecution{execution}, events, []WalkForwardWindowEvidenceManifest{manifest})
	if err != nil {
		t.Fatal(err)
	}
	if got.Windows[0].State != WalkForwardSucceeded || got.Windows[0].ResultHash != manifest.ResultFingerprint {
		t.Fatalf("verified success not reconciled: %+v", got.Windows[0])
	}
}

func TestReconcileWalkForwardScheduleRejectsEvidenceForNonSuccess(t *testing.T) {
	schedule := reconciliationScheduleFixture(t)
	selection, execution := reconciliationArtifacts(schedule)
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	events := []WalkForwardWindowLifecycleRecord{
		{ExecutionID: execution.ID, Event: WalkForwardWindowTestExecutionEvent{AttemptNumber: 0, Type: "queued", OccurredAt: now}},
		{ExecutionID: execution.ID, Event: WalkForwardWindowTestExecutionEvent{AttemptNumber: 1, Type: "running", OccurredAt: now.Add(time.Minute), BacktestRunID: "m13-run-1"}},
	}
	manifest := WalkForwardWindowEvidenceManifest{ExecutionID: execution.ID, ExperimentID: "experiment-1",
		ScheduleFingerprint: schedule.Fingerprint, WindowID: execution.WindowID, SelectionFingerprint: selection.Fingerprint,
		BacktestRunID: "m13-run-1", InputFingerprint: execution.InputFingerprint, ResultFingerprint: strings.Repeat("e", 64),
		SchemaVersion: 1, SHA256: strings.Repeat("f", 64)}
	got, err := ReconcileWalkForwardSchedule("experiment-1", schedule, []WalkForwardWindowSelection{selection},
		[]WalkForwardWindowTestExecution{execution}, events, []WalkForwardWindowEvidenceManifest{manifest})
	if err != nil {
		t.Fatal(err)
	}
	if got.Windows[0].State != WalkForwardIntegrityError {
		t.Fatalf("evidence attached to non-successful execution state = %s, want integrity_error", got.Windows[0].State)
	}
}

func reconciliationArtifacts(schedule WalkForwardSchedule) (WalkForwardWindowSelection, WalkForwardWindowTestExecution) {
	window := schedule.Windows[0]
	selection := WalkForwardWindowSelection{ScheduleFingerprint: schedule.Fingerprint, WindowID: window.ID,
		WindowIndex: window.Index, Identity: schedule.Identity, Fingerprint: strings.Repeat("a", 64)}
	execution := WalkForwardWindowTestExecution{
		SchemaVersion: WalkForwardWindowTestExecutionSchemaVersion, ExperimentID: "experiment-1",
		ScheduleFingerprint: schedule.Fingerprint, WindowID: window.ID, WindowIndex: window.Index, WindowRange: window.Range,
		SelectionFingerprint: selection.Fingerprint, SelectedTrialID: "trial-1", PlanFingerprint: strings.Repeat("b", 64),
		DatasetFingerprint: schedule.Identity.DatasetFingerprint, StrategyFingerprint: schedule.Identity.StrategyFingerprint,
		EngineVersion: schedule.Identity.EngineVersion, MetricVersion: schedule.Identity.MetricVersion,
		ExecutionCostFingerprint: schedule.Identity.ExecutionCostFingerprint, SplitFingerprint: window.Split.Fingerprint,
		LeakageSafeSplitFingerprint: window.LeakageSafeSplit.Fingerprint, InputFingerprint: strings.Repeat("c", 64),
		TestRange: window.LeakageSafeSplit.Partitions[2].UsableRange, CandleCount: window.LeakageSafeSplit.Partitions[2].CandleCount,
	}
	execution.Fingerprint, _ = fingerprintWalkForwardWindowTestExecution(execution)
	execution.ID = "walk_forward_test_" + execution.Fingerprint
	return selection, execution
}

func reconciliationScheduleFixture(t *testing.T) WalkForwardSchedule {
	t.Helper()
	start := time.Date(2026, time.January, 5, 0, 0, 0, 0, time.UTC)
	schedule, err := BuildWalkForwardSchedule(walkForwardIdentity(), walkForwardRange(start, 600),
		[]backtest.InstrumentScope{splitScope("BTCUSDT", "1h")},
		walkForwardSpec(WalkForwardRolling, 400*time.Hour, 80*time.Hour))
	if err != nil {
		t.Fatalf("build reconciliation fixture schedule: %v", err)
	}
	return schedule
}
