package workersupervisor

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/Fatih918/crypto-tools/internal/jobs"
	"github.com/Fatih918/crypto-tools/internal/workerprotocol"
)

const (
	testJobID         = "f8e5c6e4-9e36-4d8c-9e6d-8f5fbc7d1b10"
	testCorrelationID = "4c0b8b3d-2f8a-4f1a-9c2b-5a6d8e7f9012"
)

type fakeRepository struct {
	mu              sync.Mutex
	heartbeatCancel bool
	heartbeatErr    error
	completed       map[string]any
	failure         jobs.JobError
	failureDelay    time.Duration
	acknowledged    bool
	completeErr     error
	failErr         error
}

func (r *fakeRepository) Claim(context.Context, jobs.ClaimOptions) (jobs.Job, error) {
	return jobs.Job{}, jobs.ErrNotFound
}

func (r *fakeRepository) Heartbeat(context.Context, string, string, time.Duration) (bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.heartbeatCancel, r.heartbeatErr
}

func (r *fakeRepository) Complete(_ context.Context, _, _ string, result map[string]any) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.completed = result
	return r.completeErr
}

func (r *fakeRepository) Fail(_ context.Context, _, _ string, failure jobs.JobError, delay time.Duration) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.failure, r.failureDelay = failure, delay
	return r.failErr
}

func (r *fakeRepository) AcknowledgeCancellation(context.Context, string, string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.acknowledged = true
	return nil
}

type fakeExecutor struct {
	execute func(context.Context, workerprotocol.JobEnvelope) (workerprotocol.JobResult, error)
}

func (e fakeExecutor) Execute(ctx context.Context, job workerprotocol.JobEnvelope) (workerprotocol.JobResult, error) {
	return e.execute(ctx, job)
}

func testJob() jobs.Job {
	return jobs.Job{
		ID: testJobID, JobType: "test.compute", SchemaVersion: workerprotocol.JobSchemaVersion,
		CreatedAt: time.Now().UTC(), CorrelationID: testCorrelationID, Payload: map[string]any{"n": 2},
	}
}

func testSupervisor(t *testing.T, repository *fakeRepository, executor JobExecutor) *Supervisor {
	t.Helper()
	supervisor, err := New(repository, executor, Config{
		WorkerID: "worker-test", LeaseDuration: 5 * time.Second,
		HeartbeatInterval: 100 * time.Millisecond, PollInterval: 10 * time.Millisecond,
		RetryDelay: 2 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	return supervisor
}

func testResult(status string) workerprotocol.JobResult {
	return workerprotocol.JobResult{
		SchemaVersion: workerprotocol.ResultSchemaVersion, JobID: testJobID, Status: status,
		StartedAt: time.Now().UTC(), CompletedAt: time.Now().UTC().Add(time.Millisecond), WorkerVersion: "test",
	}
}

func TestExecuteJobPersistsSuccessfulOutput(t *testing.T) {
	repository := &fakeRepository{}
	executor := fakeExecutor{execute: func(_ context.Context, envelope workerprotocol.JobEnvelope) (workerprotocol.JobResult, error) {
		if envelope.JobID != testJobID || envelope.JobType != "test.compute" || envelope.Payload["n"] != 2 {
			t.Fatalf("unexpected dispatched envelope: %+v", envelope)
		}
		result := testResult("succeeded")
		result.Output = map[string]any{"value": float64(4)}
		return result, nil
	}}
	supervisor := testSupervisor(t, repository, executor)
	if err := supervisor.executeJob(context.Background(), testJob()); err != nil {
		t.Fatal(err)
	}
	if repository.completed["value"] != float64(4) {
		t.Fatalf("unexpected persisted result: %#v", repository.completed)
	}
	if repository.failure.Code != "" {
		t.Fatalf("unexpected failure persisted: %+v", repository.failure)
	}
}

func TestExecuteJobPersistsTypedRetryableFailure(t *testing.T) {
	repository := &fakeRepository{}
	executor := fakeExecutor{execute: func(context.Context, workerprotocol.JobEnvelope) (workerprotocol.JobResult, error) {
		result := testResult("failed")
		result.Error = &workerprotocol.ResultError{Code: "TEMPORARY", Message: "temporary failure", Retryable: true}
		return result, nil
	}}
	supervisor := testSupervisor(t, repository, executor)
	if err := supervisor.executeJob(context.Background(), testJob()); err != nil {
		t.Fatal(err)
	}
	if repository.failure.Code != "TEMPORARY" || !repository.failure.Retryable || repository.failureDelay != 2*time.Second {
		t.Fatalf("unexpected persisted failure: %+v delay=%s", repository.failure, repository.failureDelay)
	}
}

func TestExecuteJobClassifiesProcessFailureAsRetryable(t *testing.T) {
	repository := &fakeRepository{}
	executor := fakeExecutor{execute: func(context.Context, workerprotocol.JobEnvelope) (workerprotocol.JobResult, error) {
		return workerprotocol.JobResult{}, errors.New("process exited")
	}}
	supervisor := testSupervisor(t, repository, executor)
	if err := supervisor.executeJob(context.Background(), testJob()); err != nil {
		t.Fatal(err)
	}
	if repository.failure.Code != "WORKER_PROCESS_FAILED" || !repository.failure.Retryable {
		t.Fatalf("unexpected process failure classification: %+v", repository.failure)
	}
}

func TestHeartbeatCancellationStopsExecutorAndAcknowledgesQueue(t *testing.T) {
	repository := &fakeRepository{heartbeatCancel: true}
	executor := fakeExecutor{execute: func(ctx context.Context, _ workerprotocol.JobEnvelope) (workerprotocol.JobResult, error) {
		<-ctx.Done()
		return workerprotocol.JobResult{}, ctx.Err()
	}}
	supervisor, err := New(repository, executor, Config{
		WorkerID: "worker-test", LeaseDuration: 3 * time.Second,
		HeartbeatInterval: 10 * time.Millisecond, PollInterval: 10 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := supervisor.executeJob(context.Background(), testJob()); err != nil {
		t.Fatal(err)
	}
	if !repository.acknowledged {
		t.Fatal("expected queue cancellation acknowledgement")
	}
	if repository.failure.Code != "" {
		t.Fatalf("cancellation must not be persisted as failure: %+v", repository.failure)
	}
}

func TestNewRejectsHeartbeatIntervalThatCouldOutliveLease(t *testing.T) {
	_, err := New(&fakeRepository{}, fakeExecutor{execute: func(context.Context, workerprotocol.JobEnvelope) (workerprotocol.JobResult, error) {
		return workerprotocol.JobResult{}, nil
	}}, Config{
		WorkerID: "worker-test", LeaseDuration: time.Second,
		HeartbeatInterval: time.Second, PollInterval: time.Second,
	})
	if err == nil {
		t.Fatal("expected invalid heartbeat/lease configuration")
	}
}

func TestExecuteJobShutdownCancelsExecutorWithoutPersistingFailure(t *testing.T) {
	repository := &fakeRepository{}
	started := make(chan struct{})
	executor := fakeExecutor{execute: func(ctx context.Context, _ workerprotocol.JobEnvelope) (workerprotocol.JobResult, error) {
		close(started)
		<-ctx.Done()
		return workerprotocol.JobResult{}, ctx.Err()
	}}
	supervisor := testSupervisor(t, repository, executor)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- supervisor.executeJob(ctx, testJob())
	}()

	select {
	case <-started:
	case <-time.After(time.Second):
		cancel()
		t.Fatal("executor did not start")
	}
	cancel()

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("shutdown should leave the lease for expiry, got error: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("supervisor did not stop after shutdown")
	}
	if repository.completed != nil {
		t.Fatalf("shutdown must not persist a result: %#v", repository.completed)
	}
	if repository.failure.Code != "" {
		t.Fatalf("shutdown must not persist a failure: %+v", repository.failure)
	}
}

type recordingObserver struct {
	active     int64
	outcomes   []string
	heartbeats []string
	polls      []string
	claimed    int
}

func (o *recordingObserver) ObservePoll(result string) { o.polls = append(o.polls, result) }
func (o *recordingObserver) ObserveClaimed()           { o.claimed++ }
func (o *recordingObserver) ObserveHeartbeat(result string) {
	o.heartbeats = append(o.heartbeats, result)
}
func (o *recordingObserver) ObserveJobFinished(outcome string, _ time.Duration) {
	o.outcomes = append(o.outcomes, outcome)
}
func (o *recordingObserver) AddActiveJobs(delta int64) { o.active += delta }

func TestExecuteJobReportsLifecycleToObserver(t *testing.T) {
	repository := &fakeRepository{}
	observer := &recordingObserver{}
	executor := fakeExecutor{execute: func(context.Context, workerprotocol.JobEnvelope) (workerprotocol.JobResult, error) {
		return testResult("succeeded"), nil
	}}
	supervisor, err := New(repository, executor, Config{
		WorkerID: "worker-test", LeaseDuration: 5 * time.Second,
		HeartbeatInterval: 100 * time.Millisecond, PollInterval: 10 * time.Millisecond,
		Observer: observer,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := supervisor.executeJob(context.Background(), testJob()); err != nil {
		t.Fatal(err)
	}
	if observer.active != 0 {
		t.Fatalf("active job gauge should return to zero, got %d", observer.active)
	}
	if len(observer.outcomes) != 1 || observer.outcomes[0] != "succeeded" {
		t.Fatalf("unexpected observed outcomes: %#v", observer.outcomes)
	}
}

func TestOversizedSuccessfulResultBecomesTerminalJobFailure(t *testing.T) {
	repository := &fakeRepository{completeErr: jobs.ErrResultTooLarge}
	supervisor := testSupervisor(t, repository, fakeExecutor{execute: func(context.Context, workerprotocol.JobEnvelope) (workerprotocol.JobResult, error) {
		return testResult("succeeded"), nil
	}})

	outcome, err := supervisor.persistResult(context.Background(), testJobID, testResult("succeeded"))
	if err != nil {
		t.Fatalf("persist oversized result classification: %v", err)
	}
	if outcome != "failed" {
		t.Fatalf("oversized result outcome = %q, want failed", outcome)
	}
	if repository.failure.Code != "RESULT_TOO_LARGE" || repository.failure.Retryable || repository.failureDelay != 0 {
		t.Fatalf("unexpected oversized-result failure: %+v delay=%s", repository.failure, repository.failureDelay)
	}
}

type fakeManagedHandler struct {
	startErr       error
	executeValue   any
	executeErr     error
	waitForCancel  bool
	finalizeErr    error
	cancelErr      error
	finalizeStatus string
	started        bool
	executed       bool
	successValue   any
	failure        jobs.JobError
	failureDelay   time.Duration
	cancelled      bool
}

func (h *fakeManagedHandler) Start(context.Context, jobs.Job, string) error {
	h.started = true
	return h.startErr
}

func (h *fakeManagedHandler) Execute(ctx context.Context, _ jobs.Job) (any, error) {
	h.executed = true
	if h.waitForCancel {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	return h.executeValue, h.executeErr
}

func (h *fakeManagedHandler) FinalizeSuccess(_ context.Context, _ jobs.Job, _ string, value any) error {
	h.successValue = value
	return h.finalizeErr
}

func (h *fakeManagedHandler) FinalizeFailure(_ context.Context, _ jobs.Job, _ string, failure jobs.JobError, delay time.Duration) (string, error) {
	h.failure, h.failureDelay = failure, delay
	if h.finalizeErr != nil {
		return "", h.finalizeErr
	}
	return h.finalizeStatus, nil
}

func (h *fakeManagedHandler) FinalizeCancellation(context.Context, jobs.Job, string) error {
	h.cancelled = true
	return h.cancelErr
}

func managedSupervisor(t *testing.T, repository *fakeRepository, handler *fakeManagedHandler) *Supervisor {
	t.Helper()
	supervisor, err := New(repository, fakeExecutor{execute: func(context.Context, workerprotocol.JobEnvelope) (workerprotocol.JobResult, error) {
		t.Fatal("generic executor must not run for managed job")
		return workerprotocol.JobResult{}, nil
	}}, Config{
		WorkerID:          "worker-test",
		LeaseDuration:     5 * time.Second,
		HeartbeatInterval: 100 * time.Millisecond,
		PollInterval:      10 * time.Millisecond,
		RetryDelay:        2 * time.Second,
		ManagedHandlers:   map[string]ManagedJobHandler{"backtest.execute": handler},
	})
	if err != nil {
		t.Fatal(err)
	}
	return supervisor
}

func managedTestJob() jobs.Job {
	job := testJob()
	job.JobType = "backtest.execute"
	job.SchemaVersion = "cip.backtest.execute.v1"
	return job
}

func TestManagedJobUsesDomainFinalizerInsteadOfGenericQueueWrites(t *testing.T) {
	repository := &fakeRepository{}
	handler := &fakeManagedHandler{executeValue: "typed-backtest-result"}
	supervisor := managedSupervisor(t, repository, handler)
	if err := supervisor.executeJob(context.Background(), managedTestJob()); err != nil {
		t.Fatal(err)
	}
	if !handler.started || !handler.executed || handler.successValue != "typed-backtest-result" {
		t.Fatalf("managed lifecycle incomplete: %+v", handler)
	}
	if repository.completed != nil || repository.failure.Code != "" || repository.acknowledged {
		t.Fatalf("generic queue finalization ran: %+v", repository)
	}
}

func TestManagedJobFailureDelegatesAtomicFailureFinalization(t *testing.T) {
	repository := &fakeRepository{}
	handler := &fakeManagedHandler{
		executeErr:     errors.New("temporary dataset error"),
		finalizeStatus: "queued",
	}
	supervisor := managedSupervisor(t, repository, handler)
	if err := supervisor.executeJob(context.Background(), managedTestJob()); err != nil {
		t.Fatal(err)
	}
	if handler.failure.Code != "WORKER_EXECUTION_FAILED" || !handler.failure.Retryable || handler.failureDelay != 2*time.Second {
		t.Fatalf("unexpected managed failure: %+v delay=%s", handler.failure, handler.failureDelay)
	}
	if repository.failure.Code != "" || repository.completed != nil {
		t.Fatalf("generic finalizer ran: %+v", repository)
	}
}

func TestManagedJobCancellationDelegatesDomainFinalization(t *testing.T) {
	repository := &fakeRepository{heartbeatCancel: true}
	handler := &fakeManagedHandler{waitForCancel: true}
	supervisor, err := New(repository, fakeExecutor{execute: func(context.Context, workerprotocol.JobEnvelope) (workerprotocol.JobResult, error) {
		t.Fatal("generic executor must not run")
		return workerprotocol.JobResult{}, nil
	}}, Config{
		WorkerID:          "worker-test",
		LeaseDuration:     3 * time.Second,
		HeartbeatInterval: 10 * time.Millisecond,
		PollInterval:      10 * time.Millisecond,
		ManagedHandlers:   map[string]ManagedJobHandler{"backtest.execute": handler},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := supervisor.executeJob(context.Background(), managedTestJob()); err != nil {
		t.Fatal(err)
	}
	if !handler.cancelled {
		t.Fatal("managed cancellation finalizer was not called")
	}
	if repository.acknowledged || repository.failure.Code != "" {
		t.Fatalf("generic cancellation finalization ran: %+v", repository)
	}
}

func TestManagedJobStartFailureDoesNotExecuteOrFinalize(t *testing.T) {
	repository := &fakeRepository{}
	handler := &fakeManagedHandler{startErr: jobs.ErrLeaseLost}
	supervisor := managedSupervisor(t, repository, handler)
	if err := supervisor.executeJob(context.Background(), managedTestJob()); !errors.Is(err, jobs.ErrLeaseLost) {
		t.Fatalf("start error = %v, want lease lost", err)
	}
	if handler.executed || handler.successValue != nil || handler.failure.Code != "" || handler.cancelled {
		t.Fatalf("handler continued after failed start: %+v", handler)
	}
	if repository.completed != nil || repository.failure.Code != "" || repository.acknowledged {
		t.Fatalf("generic finalization ran: %+v", repository)
	}
}

type classifiedManagedError struct {
	failure jobs.JobError
}

func (e classifiedManagedError) Error() string {
	return e.failure.Message
}

func (e classifiedManagedError) JobFailure() jobs.JobError {
	return e.failure
}

func TestManagedJobUsesPermanentFailureClassification(t *testing.T) {
	repository := &fakeRepository{}
	handler := &fakeManagedHandler{
		executeErr: classifiedManagedError{failure: jobs.JobError{
			Code: "UNKNOWN_STRATEGY_VERSION", Message: "strategy version is not registered", Retryable: false,
		}},
		finalizeStatus: "failed",
	}
	supervisor := managedSupervisor(t, repository, handler)
	if err := supervisor.executeJob(context.Background(), managedTestJob()); err != nil {
		t.Fatal(err)
	}
	if handler.failure.Code != "UNKNOWN_STRATEGY_VERSION" || handler.failure.Retryable {
		t.Fatalf("permanent failure classification lost: %+v", handler.failure)
	}
}

func TestManagedSuccessCancellationRaceUsesCancellationFinalizer(t *testing.T) {
	repository := &fakeRepository{}
	handler := &fakeManagedHandler{finalizeErr: jobs.ErrCancellationRequested}
	supervisor := managedSupervisor(t, repository, handler)
	if err := supervisor.executeJob(context.Background(), managedTestJob()); err != nil {
		t.Fatal(err)
	}
	if !handler.cancelled {
		t.Fatal("cancellation finalizer must resolve success/cancel race")
	}
	if repository.completed != nil || repository.acknowledged {
		t.Fatalf("generic finalizer ran: %+v", repository)
	}
}

func TestUnregisteredBacktestJobNeverFallsThroughToGenericExecutor(t *testing.T) {
	repository := &fakeRepository{}
	executor := fakeExecutor{execute: func(context.Context, workerprotocol.JobEnvelope) (workerprotocol.JobResult, error) {
		t.Fatal("unregistered backtest job must not reach generic Python executor")
		return workerprotocol.JobResult{}, nil
	}}
	supervisor := testSupervisor(t, repository, executor)
	job := testJob()
	job.JobType = "backtest.future"
	if err := supervisor.executeJob(context.Background(), job); err != nil {
		t.Fatalf("execute unsupported backtest job: %v", err)
	}
	if repository.failure.Code != "UNSUPPORTED_BACKTEST_JOB_TYPE" || repository.failure.Retryable || repository.failureDelay != 0 {
		t.Fatalf("unexpected unsupported backtest failure: %+v delay=%s", repository.failure, repository.failureDelay)
	}
}


func TestUnregisteredExperimentJobNeverFallsThroughToGenericExecutor(t *testing.T) {
	repository := &fakeRepository{}
	executor := fakeExecutor{execute: func(context.Context, workerprotocol.JobEnvelope) (workerprotocol.JobResult, error) {
		t.Fatal("unregistered experiment job must not reach generic Python executor")
		return workerprotocol.JobResult{}, nil
	}}
	supervisor := testSupervisor(t, repository, executor)
	job := testJob()
	job.JobType = "experiment.trial.execute"
	if err := supervisor.executeJob(context.Background(), job); err != nil {
		t.Fatalf("execute unregistered experiment job: %v", err)
	}
	if repository.failure.Code != "UNSUPPORTED_EXPERIMENT_JOB_TYPE" || repository.failure.Retryable || repository.failureDelay != 0 {
		t.Fatalf("unexpected unsupported experiment failure: %+v delay=%s", repository.failure, repository.failureDelay)
	}
}
