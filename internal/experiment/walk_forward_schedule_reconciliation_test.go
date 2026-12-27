package experiment

import (
	"strings"
	"testing"
	"time"

	"github.com/Fatih918/crypto-tools/internal/backtest"
)

func TestReconcileWalkForwardSchedulePendingAndSkippedAreDeterministic(t *testing.T) {
	schedule := reconciliationScheduleFixture()
	got, err := ReconcileWalkForwardSchedule("experiment-1", schedule, nil, nil, nil, nil)
	if err != nil { t.Fatal(err) }
	if got.ExecutableCount != 1 || got.SkippedCount != 1 || len(got.Windows) != 2 {
		t.Fatalf("unexpected counts: %+v", got)
	}
	if got.Windows[0].State != WalkForwardSelectionPending || got.Windows[1].State != WalkForwardSkipped ||
		got.Windows[1].SkipReason != "insufficient_history_for_full_window" {
		t.Fatalf("unexpected deterministic window states: %+v", got.Windows)
	}
}

func TestReconcileWalkForwardScheduleRejectsOrphanAndDuplicateArtifacts(t *testing.T) {
	schedule := reconciliationScheduleFixture()
	selection := WalkForwardWindowSelection{ScheduleFingerprint:schedule.Fingerprint, WindowID:schedule.Windows[0].ID, Fingerprint:strings.Repeat("a",64)}
	if _, err := ReconcileWalkForwardSchedule("experiment-1", schedule, []WalkForwardWindowSelection{selection,selection}, nil,nil,nil); err == nil {
		t.Fatal("duplicate selection accepted")
	}
	selection.WindowID = strings.Repeat("b",64)
	if _, err := ReconcileWalkForwardSchedule("experiment-1", schedule, []WalkForwardWindowSelection{selection}, nil,nil,nil); err == nil {
		t.Fatal("orphan selection accepted")
	}
}

func TestReconcileWalkForwardScheduleRejectsExecutionWithoutLifecycle(t *testing.T) {
	schedule := reconciliationScheduleFixture()
	selection := WalkForwardWindowSelection{ScheduleFingerprint:schedule.Fingerprint, WindowID:schedule.Windows[0].ID, Fingerprint:strings.Repeat("a",64)}
	execution := WalkForwardWindowTestExecution{
		ID:"walk_forward_test_"+strings.Repeat("c",64), ExperimentID:"experiment-1",
		ScheduleFingerprint:schedule.Fingerprint, WindowID:schedule.Windows[0].ID, WindowIndex:schedule.Windows[0].Index,
		WindowRange:schedule.Windows[0].Range, SelectionFingerprint:selection.Fingerprint,
		DatasetFingerprint:schedule.Identity.DatasetFingerprint, StrategyFingerprint:schedule.Identity.StrategyFingerprint,
		EngineVersion:schedule.Identity.EngineVersion, MetricVersion:schedule.Identity.MetricVersion,
		ExecutionCostFingerprint:schedule.Identity.ExecutionCostFingerprint, InputFingerprint:strings.Repeat("d",64),
		Fingerprint:strings.Repeat("c",64),
	}
	if _, err := ReconcileWalkForwardSchedule("experiment-1", schedule, []WalkForwardWindowSelection{selection}, []WalkForwardWindowTestExecution{execution}, nil,nil); err == nil {
		t.Fatal("execution without lifecycle accepted")
	}
}

func reconciliationScheduleFixture() WalkForwardSchedule {
	start := time.Date(2025,1,1,0,0,0,0,time.UTC)
	end := start.Add(24*time.Hour)
	return WalkForwardSchedule{
		SchemaVersion: RollingWindowScheduleSchemaVersion,
		Identity: WalkForwardIdentity{DatasetFingerprint:strings.Repeat("1",64),StrategyFingerprint:strings.Repeat("2",64),
			EngineVersion:"engine-v1",MetricVersion:"metrics-v1",ExecutionCostFingerprint:strings.Repeat("3",64)},
		SourceRange:backtest.EvaluationRange{Start:start,End:end},
		Scopes:[]backtest.InstrumentScope{{InstrumentID:"BTCUSDT",VenueID:"binance",MarketType:"spot",Timeframe:"1h"}},
		Spec:WalkForwardSpec{Mode:WalkForwardRolling,WindowDuration:12*time.Hour,StepDuration:12*time.Hour},
		Windows:[]WalkForwardWindow{{Index:0,ID:strings.Repeat("4",64),Range:backtest.EvaluationRange{Start:start,End:start.Add(12*time.Hour)}}},
		Skipped:[]SkippedWalkForwardWindow{{Index:1,Range:backtest.EvaluationRange{Start:start.Add(12*time.Hour),End:end},Reason:"insufficient_history_for_full_window"}},
		Fingerprint:strings.Repeat("5",64),
	}
}
