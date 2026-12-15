package experiment

import (
	"strings"
	"testing"
	"time"

	"github.com/Fatih918/crypto-tools/internal/backtest"
)

func partitionSampleEvidenceFixture(t *testing.T, partition PartitionName) (PartitionExecution, PartitionExecutionEvent, LeakageSafeSplit, backtest.PortfolioSimulationResult) {
	t.Helper()
	split := leakageSafeFixture(t)
	var selected *LeakageSafePartition
	for i := range split.Partitions {
		if split.Partitions[i].Name == partition {
			selected = &split.Partitions[i]
			break
		}
	}
	if selected == nil {
		t.Fatalf("missing fixture partition %q", partition)
	}
	availableAt := selected.UsableRange.Start.Add(2 * time.Hour)
	trade := tradeSampleFixture("candidate-"+string(partition), availableAt,
		availableAt.Add(time.Hour), availableAt.Add(2*time.Hour))
	simulation := tradeSimulationFixture(split.DatasetFingerprint, trade)
	execution := PartitionExecution{
		SchemaVersion: PartitionExecutionSchemaVersion,
		ID:            "partition-execution-" + string(partition), TrialID: "trial-001",
		Partition: partition, PlanFingerprint: strings.Repeat("a", 64),
		DatasetFingerprint: split.DatasetFingerprint, SplitFingerprint: split.Fingerprint,
		InputFingerprint: strings.Repeat("b", 64),
		Range:            backtest.EvaluationRange{Start: selected.UsableRange.Start, End: selected.UsableRange.End},
		CandleCount:      selected.CandleCount,
	}
	event := PartitionExecutionEvent{
		AttemptNumber: 1, Type: "succeeded", OccurredAt: availableAt.Add(4 * time.Hour),
		BacktestRunID: simulation.RunID, ResultFingerprint: strings.Repeat("c", 64),
	}
	return execution, event, split, simulation
}

func TestBuildPartitionSampleEvidenceBindsM13ResultToExactPartition(t *testing.T) {
	for _, partition := range []PartitionName{PartitionTrain, PartitionValidation} {
		t.Run(string(partition), func(t *testing.T) {
			execution, event, split, simulation := partitionSampleEvidenceFixture(t, partition)
			artifact, err := BuildPartitionSampleEvidence("experiment-001", execution, event, split, simulation)
			if err != nil {
				t.Fatalf("build partition sample evidence: %v", err)
			}
			if artifact.SchemaVersion != PartitionSampleEvidenceSchemaVersion ||
				artifact.ExperimentID != "experiment-001" || artifact.ExecutionID != execution.ID ||
				artifact.TrialID != execution.TrialID || artifact.Partition != partition ||
				artifact.RunID != simulation.RunID || artifact.ResultFingerprint != event.ResultFingerprint ||
				artifact.InputFingerprint != execution.InputFingerprint {
				t.Fatalf("artifact identity is not bound to source execution: %+v", artifact)
			}
			if len(artifact.Windows) != 1 || artifact.Windows[0].Partition != partition ||
				len(artifact.Validation.Accepted) != 1 || len(artifact.Validation.Rejected) != 0 {
				t.Fatalf("unexpected sample evidence: %+v", artifact)
			}
			for _, count := range artifact.Validation.Counts {
				if count.Partition == partition && count.Accepted != 1 {
					t.Fatalf("selected partition count = %+v", count)
				}
				if count.Partition != partition && (count.Accepted != 0 || count.Rejected != 0) {
					t.Fatalf("foreign partition has sample counts: %+v", count)
				}
			}
			if !validSHA256Fingerprint(artifact.Fingerprint) {
				t.Fatalf("invalid evidence fingerprint %q", artifact.Fingerprint)
			}
			if err := ValidatePartitionSampleEvidence(artifact, execution, event, split, simulation); err != nil {
				t.Fatalf("validate reconstructed artifact: %v", err)
			}
		})
	}
}

func TestBuildPartitionSampleEvidenceFailsClosedOnMismatchedBindings(t *testing.T) {
	execution, event, split, simulation := partitionSampleEvidenceFixture(t, PartitionTrain)
	tests := []struct {
		name       string
		execution  PartitionExecution
		event      PartitionExecutionEvent
		split      LeakageSafeSplit
		simulation backtest.PortfolioSimulationResult
	}{
		{name: "non-success event", execution: execution, event: func() PartitionExecutionEvent { v := event; v.Type = "failed"; return v }(), split: split, simulation: simulation},
		{name: "run binding mismatch", execution: execution, event: func() PartitionExecutionEvent { v := event; v.BacktestRunID = "other-run"; return v }(), split: split, simulation: simulation},
		{name: "missing result fingerprint", execution: execution, event: func() PartitionExecutionEvent { v := event; v.ResultFingerprint = ""; return v }(), split: split, simulation: simulation},
		{name: "non-UTC event time", execution: execution, event: func() PartitionExecutionEvent {
			v := event
			v.OccurredAt = v.OccurredAt.In(time.FixedZone("UTC+7", 7*60*60))
			return v
		}(), split: split, simulation: simulation},
		{name: "test partition", execution: func() PartitionExecution { v := execution; v.Partition = PartitionTest; return v }(), event: event, split: split, simulation: simulation},
		{name: "input fingerprint missing", execution: func() PartitionExecution { v := execution; v.InputFingerprint = ""; return v }(), event: event, split: split, simulation: simulation},
		{name: "dataset mismatch", execution: execution, event: event, split: func() LeakageSafeSplit { v := split; v.DatasetFingerprint = strings.Repeat("d", 64); return v }(), simulation: simulation},
		{name: "M13 dataset mismatch", execution: execution, event: event, split: split, simulation: func() backtest.PortfolioSimulationResult {
			v := simulation
			v.DatasetFingerprint = strings.Repeat("d", 64)
			return v
		}()},
		{name: "trade from foreign partition", execution: execution, event: event, split: split, simulation: func() backtest.PortfolioSimulationResult {
			other := split.Partitions[1].UsableRange
			available := other.Start.Add(2 * time.Hour)
			return tradeSimulationFixture(split.DatasetFingerprint, tradeSampleFixture("foreign-candidate", available, available.Add(time.Hour), available.Add(2*time.Hour)))
		}()},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if _, err := BuildPartitionSampleEvidence("experiment-001", test.execution, test.event, test.split, test.simulation); err == nil {
				t.Fatal("expected fail-closed error")
			}
		})
	}
}

func TestValidatePartitionSampleEvidenceRejectsTampering(t *testing.T) {
	execution, event, split, simulation := partitionSampleEvidenceFixture(t, PartitionValidation)
	artifact, err := BuildPartitionSampleEvidence("experiment-001", execution, event, split, simulation)
	if err != nil {
		t.Fatal(err)
	}
	artifact.Windows[0].OutcomeRange.End = artifact.Windows[0].OutcomeRange.End.Add(time.Hour)
	if err := ValidatePartitionSampleEvidence(artifact, execution, event, split, simulation); err == nil {
		t.Fatal("tampered sample window must be rejected")
	}
}
