package backtest

import (
	"context"
	"errors"
	"testing"
	"time"

	domain "github.com/Fatih918/crypto-tools/internal/backtest"
	"github.com/Fatih918/crypto-tools/internal/jobs"
	"github.com/Fatih918/crypto-tools/internal/workersupervisor"
)

type managedStartFinalizerStub struct {
	request StartFinalizationRequest
	err     error
	calls   int
}

func (s *managedStartFinalizerStub) Finalize(_ context.Context, request StartFinalizationRequest) error {
	s.calls++
	s.request = request
	return s.err
}

type managedSuccessFinalizerStub struct {
	request SuccessFinalizationRequest
	err     error
	calls   int
}

func (s *managedSuccessFinalizerStub) Finalize(_ context.Context, request SuccessFinalizationRequest) error {
	s.calls++
	s.request = request
	return s.err
}

type managedFailureFinalizerStub struct {
	request FailureFinalizationRequest
	status  string
	err     error
	calls   int
}

func (s *managedFailureFinalizerStub) Finalize(_ context.Context, request FailureFinalizationRequest) (string, error) {
	s.calls++
	s.request = request
	return s.status, s.err
}

func newManagedHandlerFixture(t *testing.T) (*ManagedHandler, domain.BacktestRunManifest, ExecutionOutput) {
	t.Helper()
	manifest := submissionManifest(t, "managed-handler-run")
	manifest.Status = domain.BacktestRunRunning
	startedAt := manifest.CreatedAt.Add(time.Second)
	manifest.StartedAt = &startedAt
	snapshot := executionPipelineSnapshot(manifest)
	registry := NewStrategyExecutorRegistry()
	if err := registry.Register(executionStrategyStub{identity: manifest.Input.Strategy.Identity}); err != nil {
		t.Fatalf("register strategy: %v", err)
	}
	pipeline, err := NewExecutionPipeline(
		executionRunReaderStub{manifest: manifest},
		executionDatasetStub{snapshot: snapshot},
		registry,
	)
	if err != nil {
		t.Fatalf("create pipeline: %v", err)
	}
	output, err := pipeline.Execute(context.Background(), manifest.RunID)
	if err != nil {
		t.Fatalf("execute fixture pipeline: %v", err)
	}
	start := &managedStartFinalizerStub{}
	success := &managedSuccessFinalizerStub{}
	failure := &managedFailureFinalizerStub{status: "queued"}
	handler, err := NewManagedHandler(pipeline, start, success, failure)
	if err != nil {
		t.Fatalf("create managed handler: %v", err)
	}
	handler.now = func() time.Time { return time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC) }
	return handler, manifest, output
}

func validBacktestJob(runID string) jobs.Job {
	return jobs.Job{
		ID: "job-123", JobType: BacktestExecuteJobType, SchemaVersion: BacktestExecuteJobSchema,
		Payload: map[string]any{
			"run_id": runID, "manifest_schema_version": float64(domain.BacktestRunManifestSchemaVersion),
		},
	}
}

func TestManagedHandlerStartUsesLeaseAwareStartFinalizer(t *testing.T) {
	handler, manifest, _ := newManagedHandlerFixture(t)
	start := handler.start.(*managedStartFinalizerStub)
	job := validBacktestJob(manifest.RunID)
	if err := handler.Start(context.Background(), job, "worker-1"); err != nil {
		t.Fatalf("start: %v", err)
	}
	if start.calls != 1 || start.request.RunID != manifest.RunID || start.request.JobID != job.ID || start.request.WorkerID != "worker-1" {
		t.Fatalf("unexpected start finalization: %+v", start)
	}
	if !start.request.StartedAt.Equal(time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)) {
		t.Fatalf("start timestamp = %s", start.request.StartedAt)
	}
}

func TestManagedHandlerExecuteReturnsTypedPipelineOutput(t *testing.T) {
	handler, manifest, expected := newManagedHandlerFixture(t)
	value, err := handler.Execute(context.Background(), validBacktestJob(manifest.RunID))
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	output, ok := value.(ExecutionOutput)
	if !ok {
		t.Fatalf("output type = %T, want ExecutionOutput", value)
	}
	if output.Simulation.RunID != expected.Simulation.RunID || output.Metrics.TotalReturnPercent != expected.Metrics.TotalReturnPercent {
		t.Fatalf("unexpected execution output: %+v", output)
	}
}

func TestManagedHandlerUnknownStrategyIsPermanent(t *testing.T) {
	manifest := submissionManifest(t, "managed-handler-unknown")
	manifest.Status = domain.BacktestRunRunning
	startedAt := manifest.CreatedAt.Add(time.Second)
	manifest.StartedAt = &startedAt
	pipeline, err := NewExecutionPipeline(
		executionRunReaderStub{manifest: manifest},
		executionDatasetStub{snapshot: executionPipelineSnapshot(manifest)},
		NewStrategyExecutorRegistry(),
	)
	if err != nil {
		t.Fatalf("create pipeline: %v", err)
	}
	handler, err := NewManagedHandler(pipeline, &managedStartFinalizerStub{}, &managedSuccessFinalizerStub{}, &managedFailureFinalizerStub{})
	if err != nil {
		t.Fatalf("create handler: %v", err)
	}
	_, err = handler.Execute(context.Background(), validBacktestJob(manifest.RunID))
	var classified workersupervisor.workersupervisor.ClassifiedManagedJobError
	if !errors.As(err, &classified) {
		t.Fatalf("execute error = %v, want classified error", err)
	}
	failure := classified.JobFailure()
	if failure.Code != "UNSUPPORTED_STRATEGY_VERSION" || failure.Retryable {
		t.Fatalf("unexpected failure classification: %+v", failure)
	}
}

func TestManagedHandlerRejectsMalformedQueuePayload(t *testing.T) {
	handler, manifest, _ := newManagedHandlerFixture(t)
	job := validBacktestJob(manifest.RunID)
	job.Payload["unexpected"] = true
	_, err := handler.Execute(context.Background(), job)
	var classified workersupervisor.ClassifiedManagedJobError
	if !errors.As(err, &classified) || classified.JobFailure().Retryable {
		t.Fatalf("malformed payload error = %v, want permanent classified error", err)
	}
}

func TestManagedHandlerFinalizeSuccessDelegatesTypedOutput(t *testing.T) {
	handler, manifest, output := newManagedHandlerFixture(t)
	success := handler.success.(*managedSuccessFinalizerStub)
	job := validBacktestJob(manifest.RunID)
	if err := handler.FinalizeSuccess(context.Background(), job, "worker-1", output); err != nil {
		t.Fatalf("finalize success: %v", err)
	}
	if success.calls != 1 || success.request.RunID != manifest.RunID || success.request.Simulation.RunID != manifest.RunID {
		t.Fatalf("unexpected success request: %+v", success.request)
	}
	if success.request.FinishedAt.IsZero() || success.request.WorkerID != "worker-1" {
		t.Fatalf("missing finalization metadata: %+v", success.request)
	}
}

func TestManagedHandlerRejectsOutputForDifferentRun(t *testing.T) {
	handler, manifest, output := newManagedHandlerFixture(t)
	output.Simulation.RunID = "different-run"
	success := handler.success.(*managedSuccessFinalizerStub)
	err := handler.FinalizeSuccess(context.Background(), validBacktestJob(manifest.RunID), "worker-1", output)
	var classified workersupervisor.ClassifiedManagedJobError
	if !errors.As(err, &classified) || classified.JobFailure().Retryable || success.calls != 0 {
		t.Fatalf("mismatched output error = %v, finalizer calls = %d", err, success.calls)
	}
}

func TestManagedHandlerFinalizeFailureDelegatesRetryDecision(t *testing.T) {
	handler, manifest, _ := newManagedHandlerFixture(t)
	failure := handler.failure.(*managedFailureFinalizerStub)
	input := jobs.JobError{Code: "TEMPORARY_DATA_READ", Message: "database temporarily unavailable", Retryable: true}
	status, err := handler.FinalizeFailure(context.Background(), validBacktestJob(manifest.RunID), "worker-1", input, 3*time.Second)
	if err != nil {
		t.Fatalf("finalize failure: %v", err)
	}
	if status != "queued" || failure.calls != 1 || failure.request.Failure != input || failure.request.RetryDelay != 3*time.Second {
		t.Fatalf("unexpected failure delegation: status=%q request=%+v", status, failure.request)
	}
}

func TestManagedHandlerCancellationRequiresCancelledQueueState(t *testing.T) {
	handler, manifest, _ := newManagedHandlerFixture(t)
	failure := handler.failure.(*managedFailureFinalizerStub)
	failure.status = "cancelled"
	if err := handler.FinalizeCancellation(context.Background(), validBacktestJob(manifest.RunID), "worker-1"); err != nil {
		t.Fatalf("finalize cancellation: %v", err)
	}
	if failure.request.Failure.Code != "BACKTEST_CANCELLED" || failure.request.Failure.Retryable {
		t.Fatalf("unexpected cancellation failure: %+v", failure.request.Failure)
	}
	failure.status = "failed"
	if err := handler.FinalizeCancellation(context.Background(), validBacktestJob(manifest.RunID), "worker-1"); err == nil {
		t.Fatal("expected non-cancelled finalizer state to fail")
	}
}

func TestParseBacktestJobRequiresExactContract(t *testing.T) {
	job := validBacktestJob("run-1")
	if _, err := parseBacktestJob(job); err != nil {
		t.Fatalf("valid job rejected: %v", err)
	}
	job.SchemaVersion = "cip.backtest.execute.v2"
	if _, err := parseBacktestJob(job); err == nil {
		t.Fatal("unsupported queue schema accepted")
	}
	job = validBacktestJob("run-1")
	job.Payload["manifest_schema_version"] = float64(2)
	if _, err := parseBacktestJob(job); err == nil {
		t.Fatal("unsupported manifest schema accepted")
	}
}
