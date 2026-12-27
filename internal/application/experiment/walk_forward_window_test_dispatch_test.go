package experiment

import (
	"testing"

	domainExperiment "github.com/Fatih918/crypto-tools/internal/experiment"
	"github.com/Fatih918/crypto-tools/internal/jobs"
)

func TestParseWalkForwardWindowTestJobRequiresExactReferenceEnvelope(t *testing.T) {
	job := jobs.Job{
		JobType:       WalkForwardWindowTestExecuteJobType,
		SchemaVersion: WalkForwardWindowTestExecuteJobSchema,
		CorrelationID: "experiment-1",
		Payload: map[string]any{
			"experiment_id":        "experiment-1",
			"schedule_fingerprint": "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
			"execution_id":         "walk_forward_test_bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
		},
	}
	ref, err := ParseWalkForwardWindowTestJob(job)
	if err != nil {
		t.Fatalf("parse valid reference envelope: %v", err)
	}
	if ref.ExperimentID != "experiment-1" || ref.ScheduleFingerprint != job.Payload["schedule_fingerprint"] || ref.ExecutionID != job.Payload["execution_id"] {
		t.Fatalf("parsed reference mismatch: %+v", ref)
	}
	job.Payload["candles"] = []any{}
	if _, err := ParseWalkForwardWindowTestJob(job); err == nil {
		t.Fatal("payload with market data was accepted")
	}
	delete(job.Payload, "candles")
	job.Payload["window_id"] = "cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc"
	if _, err := ParseWalkForwardWindowTestJob(job); err == nil {
		t.Fatal("payload with unexpected field was accepted")
	}
}

func TestResolveWalkForwardWindowTestStartBindsAttemptsAndM13Runs(t *testing.T) {
	queued := domainExperiment.WalkForwardWindowTestExecutionEvent{AttemptNumber: 0, Type: "queued"}
	first, err := resolveWalkForwardWindowTestStart(queued, "run-1")
	if err != nil || !first.Created || first.AttemptNumber != 1 || first.BacktestRunID != "run-1" {
		t.Fatalf("initial start = %+v, %v", first, err)
	}
	running := domainExperiment.WalkForwardWindowTestExecutionEvent{AttemptNumber: 1, Type: "running", BacktestRunID: "run-1"}
	retry, err := resolveWalkForwardWindowTestStart(running, "run-2")
	if err != nil || retry.Created || retry.AttemptNumber != 1 || retry.BacktestRunID != "run-1" {
		t.Fatalf("lease retry did not reuse running M13 run: %+v, %v", retry, err)
	}
	failed := domainExperiment.WalkForwardWindowTestExecutionEvent{AttemptNumber: 1, Type: "failed", BacktestRunID: "run-1", ErrorCode: "M13_FAILED"}
	next, err := resolveWalkForwardWindowTestStart(failed, "run-2")
	if err != nil || !next.Created || next.AttemptNumber != 2 || next.BacktestRunID != "run-2" {
		t.Fatalf("new attempt after terminal M13 failure = %+v, %v", next, err)
	}
	succeeded := domainExperiment.WalkForwardWindowTestExecutionEvent{AttemptNumber: 1, Type: "succeeded", BacktestRunID: "run-1", ResultFingerprint: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}
	if _, err := resolveWalkForwardWindowTestStart(succeeded, "run-2"); err == nil {
		t.Fatal("terminal success was restarted")
	}
}
