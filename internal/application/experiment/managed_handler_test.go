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

type managedTrialPipelineStub struct {
	runID  string
	output appBacktest.ExecutionOutput
	err    error
}

func (s *managedTrialPipelineStub) Execute(_ context.Context, runID string) (appBacktest.ExecutionOutput, error) {
	s.runID = runID
	return s.output, s.err
}

type managedTrialStarterStub struct {
	result  TrialStart
	request TrialStartRequest
	err     error
}

func (s *managedTrialStarterStub) Start(_ context.Context, request TrialStartRequest) (TrialStart, error) {
	s.request = request
	return s.result, s.err
}

type managedTrialSuccessStub struct {
	request TrialSuccessFinalizationRequest
	err     error
}

func (s *managedTrialSuccessStub) FinalizeSuccess(_ context.Context, request TrialSuccessFinalizationRequest) error {
	s.request = request
	return s.err
}

type managedTrialFailureStub struct {
	request TrialFailureFinalizationRequest
	status  string
	err     error
}

func (s *managedTrialFailureStub) FinalizeFailure(_ context.Context, request TrialFailureFinalizationRequest) (string, error) {
	s.request = request
	return s.status, s.err
}

func validManagedTrialJob() jobs.Job {
	return jobs.Job{
		ID:            "job-1",
		JobType:       TrialExecuteJobType,
		SchemaVersion: TrialExecuteJobSchema,
		Payload: map[string]any{
			"experiment_id": "experiment-1",
			"trial_id":      "trial-1",
			"ordinal":       float64(2),
		},
	}
}

func TestManagedHandlerRunsAndFinalizesExactTrialBinding(t *testing.T) {
	job := validManagedTrialJob()
	pipeline := &managedTrialPipelineStub{output: appBacktest.ExecutionOutput{
		Simulation: domainBacktest.PortfolioSimulationResult{RunID: "run-1"},
	}}
	start := &managedTrialStarterStub{result: TrialStart{
		ExperimentID: "experiment-1", TrialID: "trial-1", Ordinal: 2,
		Attempt: 3, BacktestRunID: "run-1",
	}}
	success := &managedTrialSuccessStub{}
	failure := &managedTrialFailureStub{}
	handler, err := NewManagedHandler(pipeline, start, success, failure)
	if err != nil {
		t.Fatalf("create handler: %v", err)
	}
	fixedTime := time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC)
	handler.now = func() time.Time { return fixedTime }

	if err := handler.Start(context.Background(), job, "worker-1"); err != nil {
		t.Fatalf("start: %v", err)
	}
	if start.request.ExperimentID != "experiment-1" || start.request.TrialID != "trial-1" ||
		start.request.Ordinal != 2 || start.request.JobID != job.ID || start.request.WorkerID != "worker-1" {
		t.Fatalf("unexpected start request: %+v", start.request)
	}
	value, err := handler.Execute(context.Background(), job)
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	if pipeline.runID != "run-1" {
		t.Fatalf("pipeline run ID = %q, want run-1", pipeline.runID)
	}
	if err := handler.FinalizeSuccess(context.Background(), job, "worker-1", value); err != nil {
		t.Fatalf("finalize success: %v", err)
	}
	if success.request.ExperimentID != "experiment-1" || success.request.TrialID != "trial-1" ||
		success.request.Ordinal != 2 || success.request.Attempt != 3 ||
		success.request.BacktestRunID != "run-1" || success.request.JobID != job.ID ||
		success.request.WorkerID != "worker-1" || !success.request.FinishedAt.Equal(fixedTime) {
		t.Fatalf("unexpected success finalization request: %+v", success.request)
	}
	if _, ok := handler.getStarted(job.ID); ok {
		t.Fatal("successful finalization must clear in-memory lease binding")
	}
}

func TestManagedHandlerRetryAndCancellationUseSameAttemptBinding(t *testing.T) {
	job := validManagedTrialJob()
	start := &managedTrialStarterStub{result: TrialStart{
		ExperimentID: "experiment-1", TrialID: "trial-1", Ordinal: 2,
		Attempt: 1, BacktestRunID: "run-retry",
	}}
	failure := &managedTrialFailureStub{status: "queued"}
	handler, err := NewManagedHandler(&managedTrialPipelineStub{}, start, &managedTrialSuccessStub{}, failure)
	if err != nil {
		t.Fatalf("create handler: %v", err)
	}
	if err := handler.Start(context.Background(), job, "worker-1"); err != nil {
		t.Fatalf("start: %v", err)
	}

	status, err := handler.FinalizeFailure(context.Background(), job, "worker-1",
		jobs.JobError{Code: "TEMPORARY", Message: "temporary", Retryable: true}, time.Second)
	if err != nil {
		t.Fatalf("finalize retry: %v", err)
	}
	if status != "queued" {
		t.Fatalf("retry status = %q, want queued", status)
	}
	if failure.request.Attempt != 1 || failure.request.BacktestRunID != "run-retry" {
		t.Fatalf("retry did not retain exact trial binding: %+v", failure.request)
	}
	if _, ok := handler.getStarted(job.ID); ok {
		t.Fatal("retry finalization must clear lease-local binding")
	}

	start.result.Attempt = 2
	start.result.BacktestRunID = "run-cancel"
	if err := handler.Start(context.Background(), job, "worker-1"); err != nil {
		t.Fatalf("restart: %v", err)
	}
	failure.status = "cancelled"
	if err := handler.FinalizeCancellation(context.Background(), job, "worker-1"); err != nil {
		t.Fatalf("finalize cancellation: %v", err)
	}
	if failure.request.Attempt != 2 || failure.request.BacktestRunID != "run-cancel" ||
		failure.request.Failure.Code != "EXPERIMENT_TRIAL_CANCELLED" || failure.request.Failure.Retryable {
		t.Fatalf("unexpected cancellation finalization request: %+v", failure.request)
	}
}

func TestManagedHandlerRejectsMalformedPayloadAndOutputBinding(t *testing.T) {
	job := validManagedTrialJob()
	start := &managedTrialStarterStub{result: TrialStart{
		ExperimentID: "experiment-1", TrialID: "trial-1", Ordinal: 2,
		Attempt: 1, BacktestRunID: "run-1",
	}}
	handler, err := NewManagedHandler(&managedTrialPipelineStub{}, start,
		&managedTrialSuccessStub{}, &managedTrialFailureStub{status: "failed"})
	if err != nil {
		t.Fatalf("create handler: %v", err)
	}

	bad := validManagedTrialJob()
	bad.Payload["extra"] = true
	if err := handler.Start(context.Background(), bad, "worker-1"); err == nil {
		t.Fatal("expected unexpected payload field to be rejected")
	}
	if err := handler.Start(context.Background(), job, "worker-1"); err != nil {
		t.Fatalf("start: %v", err)
	}
	err = handler.FinalizeSuccess(context.Background(), job, "worker-1",
		appBacktest.ExecutionOutput{Simulation: domainBacktest.PortfolioSimulationResult{RunID: "different-run"}})
	if err == nil {
		t.Fatal("expected mismatched output run ID to be rejected")
	}
	if !errors.Is(err, ErrInvalidTrialOutput) {
		t.Fatalf("mismatched output error = %v, want ErrInvalidTrialOutput", err)
	}
}

func TestParseTrialJobRequiresExactReferencePayload(t *testing.T) {
	job := validManagedTrialJob()
	if _, err := parseTrialJob(job); err != nil {
		t.Fatalf("valid job rejected: %v", err)
	}
	job.Payload["ordinal"] = 2.5
	if _, err := parseTrialJob(job); err == nil {
		t.Fatal("fractional ordinal accepted")
	}
}


func TestClassifyTrialExecutionErrorPreservesPermanentClassification(t *testing.T) {
	injected := permanentTrialJobError("ACCEPTANCE_PERMANENT_FAILURE", errors.New("deterministic invalid execution input"))
	classified := classifyTrialExecutionError(injected)
	var failure interface {
		JobFailure() jobs.JobError
	}
	if !errors.As(classified, &failure) {
		t.Fatalf("classified error %T does not expose structured job failure", classified)
	}
	got := failure.JobFailure()
	if got.Code != "ACCEPTANCE_PERMANENT_FAILURE" || got.Retryable {
		t.Fatalf("structured failure = %+v; want preserved non-retryable classification", got)
	}
}
