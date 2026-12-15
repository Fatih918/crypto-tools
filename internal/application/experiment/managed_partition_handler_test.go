package experiment

import (
	"context"
	"errors"
	"testing"
	"time"

	appBacktest "github.com/Fatih918/crypto-tools/internal/application/backtest"
	domainBacktest "github.com/Fatih918/crypto-tools/internal/backtest"
	"github.com/Fatih918/crypto-tools/internal/jobs"
)

type managedPartitionPipelineStub struct {
	runID  string
	output appBacktest.ExecutionOutput
	err    error
}

func (s *managedPartitionPipelineStub) Execute(_ context.Context, runID string) (appBacktest.ExecutionOutput, error) {
	s.runID = runID
	return s.output, s.err
}

type managedPartitionStarterStub struct {
	result  PartitionStart
	request PartitionStartRequest
	err     error
}

func (s *managedPartitionStarterStub) Start(_ context.Context, request PartitionStartRequest) (PartitionStart, error) {
	s.request = request
	return s.result, s.err
}

type managedPartitionSuccessStub struct {
	request PartitionSuccessFinalizationRequest
	err     error
}

func (s *managedPartitionSuccessStub) FinalizeSuccess(_ context.Context, request PartitionSuccessFinalizationRequest) error {
	s.request = request
	return s.err
}

type managedPartitionFailureStub struct {
	request PartitionFailureFinalizationRequest
	status  string
	err     error
}

func (s *managedPartitionFailureStub) FinalizeFailure(_ context.Context, request PartitionFailureFinalizationRequest) (string, error) {
	s.request = request
	return s.status, s.err
}

func validManagedPartitionJob() jobs.Job {
	return jobs.Job{
		ID: "partition-job-1", JobType: PartitionExecuteJobType, SchemaVersion: PartitionExecuteJobSchema,
		Payload: map[string]any{
			"experiment_id":          "experiment-1",
			"partition_execution_id": "partition-execution-1",
		},
	}
}

func validPartitionStart() PartitionStart {
	return PartitionStart{
		ExperimentID: "experiment-1", ExecutionID: "partition-execution-1",
		TrialID: "trial-1", Partition: "train", Attempt: 2,
		BacktestRunID: "m13-run-1", InputFingerprint: "fingerprint",
	}
}

func TestManagedPartitionHandlerExecutesAndFinalizesExactBinding(t *testing.T) {
	job := validManagedPartitionJob()
	pipeline := &managedPartitionPipelineStub{output: appBacktest.ExecutionOutput{
		Simulation: domainBacktest.PortfolioSimulationResult{RunID: "m13-run-1"},
	}}
	start := &managedPartitionStarterStub{result: validPartitionStart()}
	success := &managedPartitionSuccessStub{}
	failure := &managedPartitionFailureStub{}
	handler, err := NewManagedPartitionHandler(pipeline, start, success, failure)
	if err != nil {
		t.Fatal(err)
	}
	fixed := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	handler.now = func() time.Time { return fixed }

	if err := handler.Start(context.Background(), job, "worker-1"); err != nil {
		t.Fatalf("start: %v", err)
	}
	if start.request.ExperimentID != "experiment-1" || start.request.ExecutionID != "partition-execution-1" ||
		start.request.JobID != job.ID || start.request.WorkerID != "worker-1" || !start.request.StartedAt.Equal(fixed) {
		t.Fatalf("unexpected start request: %+v", start.request)
	}
	value, err := handler.Execute(context.Background(), job)
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	if pipeline.runID != "m13-run-1" {
		t.Fatalf("pipeline run = %q", pipeline.runID)
	}
	if err := handler.FinalizeSuccess(context.Background(), job, "worker-1", value); err != nil {
		t.Fatalf("success: %v", err)
	}
	if success.request.ExperimentID != "experiment-1" || success.request.ExecutionID != "partition-execution-1" ||
		success.request.Attempt != 2 || success.request.BacktestRunID != "m13-run-1" ||
		success.request.JobID != job.ID || success.request.WorkerID != "worker-1" ||
		!success.request.FinishedAt.Equal(fixed) {
		t.Fatalf("unexpected success request: %+v", success.request)
	}
	if _, ok := handler.getStarted(job.ID); ok {
		t.Fatal("success must clear lease-local binding")
	}
}

func TestManagedPartitionHandlerRetryAndCancellationRetainExactAttempt(t *testing.T) {
	job := validManagedPartitionJob()
	start := &managedPartitionStarterStub{result: validPartitionStart()}
	failure := &managedPartitionFailureStub{status: "queued"}
	handler, err := NewManagedPartitionHandler(&managedPartitionPipelineStub{}, start, &managedPartitionSuccessStub{}, failure)
	if err != nil {
		t.Fatal(err)
	}
	if err := handler.Start(context.Background(), job, "worker-1"); err != nil {
		t.Fatal(err)
	}
	status, err := handler.FinalizeFailure(context.Background(), job, "worker-1",
		jobs.JobError{Code: "TEMPORARY", Message: "temporary", Retryable: true}, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if status != "queued" || failure.request.Attempt != 2 || failure.request.BacktestRunID != "m13-run-1" {
		t.Fatalf("retry status/request mismatch: status=%q request=%+v", status, failure.request)
	}
	if _, ok := handler.getStarted(job.ID); ok {
		t.Fatal("retry must clear lease-local binding")
	}

	start.result = validPartitionStart()
	start.result.Attempt = 3
	start.result.BacktestRunID = "m13-run-2"
	if err := handler.Start(context.Background(), job, "worker-1"); err != nil {
		t.Fatal(err)
	}
	failure.status = "cancelled"
	if err := handler.FinalizeCancellation(context.Background(), job, "worker-1"); err != nil {
		t.Fatal(err)
	}
	if failure.request.Attempt != 3 || failure.request.BacktestRunID != "m13-run-2" ||
		failure.request.Failure.Code != "EXPERIMENT_PARTITION_CANCELLED" || failure.request.Failure.Retryable {
		t.Fatalf("unexpected cancellation request: %+v", failure.request)
	}
}

func TestManagedPartitionHandlerRejectsInvalidReferencesAndOutput(t *testing.T) {
	job := validManagedPartitionJob()
	start := &managedPartitionStarterStub{result: validPartitionStart()}
	handler, err := NewManagedPartitionHandler(&managedPartitionPipelineStub{}, start,
		&managedPartitionSuccessStub{}, &managedPartitionFailureStub{status: "failed"})
	if err != nil {
		t.Fatal(err)
	}
	bad := validManagedPartitionJob()
	bad.Payload["extra"] = true
	if err := handler.Start(context.Background(), bad, "worker-1"); err == nil {
		t.Fatal("extra payload field accepted")
	}
	if err := handler.Start(context.Background(), job, "worker-1"); err != nil {
		t.Fatal(err)
	}
	err = handler.FinalizeSuccess(context.Background(), job, "worker-1",
		appBacktest.ExecutionOutput{Simulation: domainBacktest.PortfolioSimulationResult{RunID: "wrong-run"}})
	if !errors.Is(err, ErrInvalidPartitionOutput) {
		t.Fatalf("error = %v, want invalid output", err)
	}
}

func TestManagedPartitionHandlerRejectsTestPartitionBinding(t *testing.T) {
	job := validManagedPartitionJob()
	start := &managedPartitionStarterStub{result: validPartitionStart()}
	start.result.Partition = "test"
	handler, err := NewManagedPartitionHandler(&managedPartitionPipelineStub{}, start,
		&managedPartitionSuccessStub{}, &managedPartitionFailureStub{})
	if err != nil {
		t.Fatal(err)
	}
	err = handler.Start(context.Background(), job, "worker-1")
	if err == nil {
		t.Fatal("test partition start binding must be rejected")
	}
	var classified interface{ JobFailure() jobs.JobError }
	if !errors.As(err, &classified) || classified.JobFailure().Retryable {
		t.Fatalf("expected permanent classification, got %v", err)
	}
}
