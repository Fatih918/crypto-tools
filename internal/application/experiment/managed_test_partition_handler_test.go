package experiment

import (
	"context"
	"errors"
	"testing"
	"time"

	appBacktest "github.com/Fatih918/crypto-tools/internal/application/backtest"
	domainExperiment "github.com/Fatih918/crypto-tools/internal/experiment"
	"github.com/Fatih918/crypto-tools/internal/jobs"
)

type testManagedExecutionReader struct {
	execution domainExperiment.TestPartitionExecution
	err       error
	calls     int
}

func (r *testManagedExecutionReader) Get(context.Context, string, string) (domainExperiment.TestPartitionExecution, error) {
	r.calls++
	return r.execution, r.err
}

type testManagedPipeline struct {
	output appBacktest.ExecutionOutput
	err    error
	runID  string
}

func (p *testManagedPipeline) Execute(_ context.Context, runID string) (appBacktest.ExecutionOutput, error) {
	p.runID = runID
	return p.output, p.err
}

type testManagedStarter struct {
	result  TestPartitionStart
	request TestPartitionStartRequest
	err     error
}

func (s *testManagedStarter) Start(_ context.Context, request TestPartitionStartRequest) (TestPartitionStart, error) {
	s.request = request
	return s.result, s.err
}

type testManagedSuccessFinalizer struct {
	request TestPartitionSuccessFinalizationRequest
	calls   int
	err     error
}

func (f *testManagedSuccessFinalizer) FinalizeSuccess(_ context.Context, request TestPartitionSuccessFinalizationRequest) error {
	f.calls++
	f.request = request
	return f.err
}

type testManagedFailureFinalizer struct {
	request TestPartitionFailureFinalizationRequest
	status  string
	calls   int
	err     error
}

func (f *testManagedFailureFinalizer) FinalizeFailure(_ context.Context, request TestPartitionFailureFinalizationRequest) (string, error) {
	f.calls++
	f.request = request
	return f.status, f.err
}

func TestManagedTestPartitionHandlerStartsFromIntegrityReadIdentity(t *testing.T) {
	execution := domainExperiment.TestPartitionExecution{
		ID: "execution-1", SelectionArtifactFingerprint: "artifact-fingerprint",
		SelectedTrialID: "trial-1", InputFingerprint: "input-fingerprint",
	}
	reader := &testManagedExecutionReader{execution: execution}
	started := TestPartitionStart{
		ExperimentID: "experiment-1", ExecutionID: execution.ID,
		ArtifactFingerprint: execution.SelectionArtifactFingerprint,
		SelectedTrialID:     execution.SelectedTrialID, InputFingerprint: execution.InputFingerprint,
		Attempt: 1, BacktestRunID: "run-1",
	}
	starter := &testManagedStarter{result: started}
	success := &testManagedSuccessFinalizer{}
	failure := &testManagedFailureFinalizer{}
	handler, err := NewManagedTestPartitionHandler(reader, &testManagedPipeline{}, starter, success, failure)
	if err != nil {
		t.Fatal(err)
	}
	handler.now = func() time.Time { return time.Date(2026, 12, 16, 0, 0, 0, 0, time.UTC) }
	job := testManagedJob()
	if err := handler.Start(context.Background(), job, "worker-1"); err != nil {
		t.Fatal(err)
	}
	if reader.calls != 1 {
		t.Fatalf("execution identity reads = %d, want 1", reader.calls)
	}
	if starter.request.ArtifactFingerprint != execution.SelectionArtifactFingerprint ||
		starter.request.TestPartitionExecutionID != execution.ID ||
		starter.request.JobID != job.ID || starter.request.WorkerID != "worker-1" {
		t.Fatalf("start request did not preserve immutable references: %+v", starter.request)
	}
}

func TestManagedTestPartitionHandlerExecutesAndFinalizesExactRun(t *testing.T) {
	execution := domainExperiment.TestPartitionExecution{
		ID: "execution-1", SelectionArtifactFingerprint: "artifact-fingerprint",
		SelectedTrialID: "trial-1", InputFingerprint: "input-fingerprint",
	}
	started := TestPartitionStart{
		ExperimentID: "experiment-1", ExecutionID: execution.ID,
		ArtifactFingerprint: execution.SelectionArtifactFingerprint,
		SelectedTrialID:     execution.SelectedTrialID, InputFingerprint: execution.InputFingerprint,
		Attempt: 2, BacktestRunID: "run-2",
	}
	simulation := appBacktest.ExecutionOutput{}
	simulation.Simulation.RunID = "run-2"
	pipeline := &testManagedPipeline{output: simulation}
	success := &testManagedSuccessFinalizer{}
	handler, err := NewManagedTestPartitionHandler(
		&testManagedExecutionReader{execution: execution}, pipeline,
		&testManagedStarter{result: started}, success, &testManagedFailureFinalizer{},
	)
	if err != nil {
		t.Fatal(err)
	}
	job := testManagedJob()
	if err := handler.Start(context.Background(), job, "worker-1"); err != nil {
		t.Fatal(err)
	}
	value, err := handler.Execute(context.Background(), job)
	if err != nil {
		t.Fatal(err)
	}
	if pipeline.runID != started.BacktestRunID {
		t.Fatalf("pipeline run = %q, want %q", pipeline.runID, started.BacktestRunID)
	}
	if err := handler.FinalizeSuccess(context.Background(), job, "worker-1", value); err != nil {
		t.Fatal(err)
	}
	if success.calls != 1 {
		t.Fatalf("success finalizer calls = %d, want 1", success.calls)
	}
	got := success.request
	if got.ArtifactFingerprint != started.ArtifactFingerprint ||
		got.SelectedTrialID != started.SelectedTrialID ||
		got.InputFingerprint != started.InputFingerprint ||
		got.Attempt != started.Attempt || got.BacktestRunID != started.BacktestRunID {
		t.Fatalf("finalizer lost frozen identity: %+v", got)
	}
	if _, ok := handler.getStarted(job.ID); ok {
		t.Fatal("successful finalization retained in-memory start binding")
	}
}

func TestManagedTestPartitionHandlerFailsClosedWithoutStart(t *testing.T) {
	handler, err := NewManagedTestPartitionHandler(
		&testManagedExecutionReader{}, &testManagedPipeline{},
		&testManagedStarter{}, &testManagedSuccessFinalizer{}, &testManagedFailureFinalizer{},
	)
	if err != nil {
		t.Fatal(err)
	}
	_, err = handler.Execute(context.Background(), testManagedJob())
	var classified interface{ JobFailure() jobs.JobError }
	if !errors.As(err, &classified) || classified.JobFailure().Retryable {
		t.Fatalf("execution without start must be permanently classified, got %v", err)
	}
}

func TestManagedTestPartitionHandlerRejectsMismatchedStart(t *testing.T) {
	execution := domainExperiment.TestPartitionExecution{
		ID: "execution-1", SelectionArtifactFingerprint: "artifact-fingerprint",
		SelectedTrialID: "trial-1", InputFingerprint: "input-fingerprint",
	}
	started := TestPartitionStart{
		ExperimentID: "experiment-1", ExecutionID: execution.ID,
		ArtifactFingerprint: "other-artifact", SelectedTrialID: execution.SelectedTrialID,
		InputFingerprint: execution.InputFingerprint, Attempt: 1, BacktestRunID: "run-1",
	}
	handler, err := NewManagedTestPartitionHandler(
		&testManagedExecutionReader{execution: execution}, &testManagedPipeline{},
		&testManagedStarter{result: started}, &testManagedSuccessFinalizer{}, &testManagedFailureFinalizer{},
	)
	if err != nil {
		t.Fatal(err)
	}
	err = handler.Start(context.Background(), testManagedJob(), "worker-1")
	var classified interface{ JobFailure() jobs.JobError }
	if !errors.As(err, &classified) || classified.JobFailure().Code != "INVALID_TEST_PARTITION_START_RESULT" {
		t.Fatalf("mismatched frozen identity was not rejected permanently: %v", err)
	}
}

func TestManagedTestPartitionHandlerClassifiesResolverFailureAsRetryable(t *testing.T) {
	execution := domainExperiment.TestPartitionExecution{
		ID: "execution-1", SelectionArtifactFingerprint: "artifact-fingerprint",
		SelectedTrialID: "trial-1", InputFingerprint: "input-fingerprint",
	}
	started := TestPartitionStart{
		ExperimentID: "experiment-1", ExecutionID: execution.ID,
		ArtifactFingerprint: execution.SelectionArtifactFingerprint,
		SelectedTrialID:     execution.SelectedTrialID, InputFingerprint: execution.InputFingerprint,
		Attempt: 1, BacktestRunID: "run-1",
	}
	pipeline := &testManagedPipeline{err: errors.New("temporary dataset resolver outage")}
	handler, err := NewManagedTestPartitionHandler(
		&testManagedExecutionReader{execution: execution}, pipeline,
		&testManagedStarter{result: started}, &testManagedSuccessFinalizer{}, &testManagedFailureFinalizer{},
	)
	if err != nil {
		t.Fatal(err)
	}
	job := testManagedJob()
	if err := handler.Start(context.Background(), job, "worker-1"); err != nil {
		t.Fatal(err)
	}
	_, err = handler.Execute(context.Background(), job)
	var classified interface{ JobFailure() jobs.JobError }
	if !errors.As(err, &classified) {
		t.Fatalf("resolver failure was not classified: %v", err)
	}
	failure := classified.JobFailure()
	if failure.Code != "TEST_PARTITION_EXECUTION_FAILED" || !failure.Retryable {
		t.Fatalf("resolver failure classification = %+v, want retryable execution failure", failure)
	}
}

func TestManagedTestPartitionHandlerFinalizesRetryWithFrozenIdentity(t *testing.T) {
	execution := domainExperiment.TestPartitionExecution{
		ID: "execution-1", SelectionArtifactFingerprint: "artifact-fingerprint",
		SelectedTrialID: "trial-1", InputFingerprint: "input-fingerprint",
	}
	started := TestPartitionStart{
		ExperimentID: "experiment-1", ExecutionID: execution.ID,
		ArtifactFingerprint: execution.SelectionArtifactFingerprint,
		SelectedTrialID:     execution.SelectedTrialID, InputFingerprint: execution.InputFingerprint,
		Attempt: 2, BacktestRunID: "run-2",
	}
	finalizer := &testManagedFailureFinalizer{status: "retry_scheduled"}
	handler, err := NewManagedTestPartitionHandler(
		&testManagedExecutionReader{execution: execution}, &testManagedPipeline{},
		&testManagedStarter{result: started}, &testManagedSuccessFinalizer{}, finalizer,
	)
	if err != nil {
		t.Fatal(err)
	}
	job := testManagedJob()
	if err := handler.Start(context.Background(), job, "worker-1"); err != nil {
		t.Fatal(err)
	}
	delay := 17 * time.Second
	status, err := handler.FinalizeFailure(context.Background(), job, "worker-1", jobs.JobError{
		Code: "RESOLVER_TEMPORARY", Message: "temporary resolver outage", Retryable: true,
	}, delay)
	if err != nil {
		t.Fatal(err)
	}
	if status != "retry_scheduled" || finalizer.calls != 1 {
		t.Fatalf("failure finalization = status:%q calls:%d", status, finalizer.calls)
	}
	got := finalizer.request
	if got.ExperimentID != started.ExperimentID || got.ExecutionID != started.ExecutionID ||
		got.ArtifactFingerprint != started.ArtifactFingerprint || got.SelectedTrialID != started.SelectedTrialID ||
		got.InputFingerprint != started.InputFingerprint || got.Attempt != started.Attempt ||
		got.BacktestRunID != started.BacktestRunID || got.JobID != job.ID || got.WorkerID != "worker-1" {
		t.Fatalf("retry finalizer lost frozen execution identity: %+v", got)
	}
	if got.RetryDelay != delay || got.Failure.Code != "RESOLVER_TEMPORARY" || !got.Failure.Retryable {
		t.Fatalf("retry finalizer lost failure policy: %+v", got)
	}
	if _, ok := handler.getStarted(job.ID); ok {
		t.Fatal("retry finalization retained stale in-memory start binding")
	}
}

func TestManagedTestPartitionHandlerFinalizesCancellationAsTerminal(t *testing.T) {
	execution := domainExperiment.TestPartitionExecution{
		ID: "execution-1", SelectionArtifactFingerprint: "artifact-fingerprint",
		SelectedTrialID: "trial-1", InputFingerprint: "input-fingerprint",
	}
	started := TestPartitionStart{
		ExperimentID: "experiment-1", ExecutionID: execution.ID,
		ArtifactFingerprint: execution.SelectionArtifactFingerprint,
		SelectedTrialID:     execution.SelectedTrialID, InputFingerprint: execution.InputFingerprint,
		Attempt: 1, BacktestRunID: "run-1",
	}
	finalizer := &testManagedFailureFinalizer{status: "cancelled"}
	handler, err := NewManagedTestPartitionHandler(
		&testManagedExecutionReader{execution: execution}, &testManagedPipeline{},
		&testManagedStarter{result: started}, &testManagedSuccessFinalizer{}, finalizer,
	)
	if err != nil {
		t.Fatal(err)
	}
	job := testManagedJob()
	if err := handler.Start(context.Background(), job, "worker-1"); err != nil {
		t.Fatal(err)
	}
	if err := handler.FinalizeCancellation(context.Background(), job, "worker-1"); err != nil {
		t.Fatal(err)
	}
	if finalizer.calls != 1 || finalizer.request.Failure.Code != "TEST_PARTITION_CANCELLED" ||
		finalizer.request.Failure.Retryable || finalizer.request.RetryDelay != 0 {
		t.Fatalf("cancellation finalization request = %+v calls=%d", finalizer.request, finalizer.calls)
	}
	if _, ok := handler.getStarted(job.ID); ok {
		t.Fatal("cancellation retained in-memory start binding")
	}
}

func testManagedJob() jobs.Job {
	return jobs.Job{
		ID: "job-1", JobType: TestPartitionExecuteJobType,
		SchemaVersion: TestPartitionExecuteJobSchema,
		Payload: map[string]any{
			"experiment_id":               "experiment-1",
			"test_partition_execution_id": "execution-1",
		},
	}
}
