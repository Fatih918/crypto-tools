package experiment

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	appBacktest "github.com/Fatih918/crypto-tools/internal/application/backtest"
	domainExperiment "github.com/Fatih918/crypto-tools/internal/experiment"
	"github.com/Fatih918/crypto-tools/internal/jobs"
	"github.com/Fatih918/crypto-tools/internal/platform/database"
	"github.com/Fatih918/crypto-tools/internal/workersupervisor"
	"github.com/jackc/pgx/v5/pgxpool"
)

var (
	ErrInvalidTestPartitionManagedJob = errors.New("invalid managed final-test job")
	ErrInvalidTestPartitionOutput     = errors.New("invalid managed final-test output")
)

type managedTestPartitionExecutionReader interface {
	Get(context.Context, string, string) (domainExperiment.TestPartitionExecution, error)
}

type testPartitionExecutionPipeline interface {
	Execute(context.Context, string) (appBacktest.ExecutionOutput, error)
}

type testPartitionStarter interface {
	Start(context.Context, TestPartitionStartRequest) (TestPartitionStart, error)
}

type testPartitionSuccessFinalizer interface {
	FinalizeSuccess(context.Context, TestPartitionSuccessFinalizationRequest) error
}

type testPartitionFailureFinalizer interface {
	FinalizeFailure(context.Context, TestPartitionFailureFinalizationRequest) (string, error)
}

// ManagedTestPartitionHandler owns the final-test lifecycle. It is deliberately
// distinct from the train/validation partition handler and receives only a
// reference-only queue envelope.
type ManagedTestPartitionHandler struct {
	executions managedTestPartitionExecutionReader
	pipeline   testPartitionExecutionPipeline
	start      testPartitionStarter
	success    testPartitionSuccessFinalizer
	failure    testPartitionFailureFinalizer
	now        func() time.Time

	mu      sync.Mutex
	started map[string]TestPartitionStart
}

func NewManagedTestPartitionHandler(
	executions managedTestPartitionExecutionReader,
	pipeline testPartitionExecutionPipeline,
	start testPartitionStarter,
	success testPartitionSuccessFinalizer,
	failure testPartitionFailureFinalizer,
) (*ManagedTestPartitionHandler, error) {
	if executions == nil || pipeline == nil || start == nil || success == nil || failure == nil {
		return nil, errors.New("test execution reader, pipeline, and lifecycle services are required")
	}
	return &ManagedTestPartitionHandler{
		executions: executions, pipeline: pipeline, start: start,
		success: success, failure: failure,
		now:     func() time.Time { return time.Now().UTC() },
		started: make(map[string]TestPartitionStart),
	}, nil
}

// NewPostgresManagedTestPartitionHandler constructs the final-test services.
// Registration in the production supervisor is intentionally deferred until
// PostgreSQL worker acceptance proves the complete execution boundary.
func NewPostgresManagedTestPartitionHandler(
	pool *pgxpool.Pool,
	pipeline testPartitionExecutionPipeline,
) (*ManagedTestPartitionHandler, error) {
	if pool == nil {
		return nil, errors.New("PostgreSQL pool is required")
	}
	executions, err := database.NewExperimentTestPartitionExecutionRepository(pool)
	if err != nil {
		return nil, fmt.Errorf("initialize immutable test execution repository: %w", err)
	}
	start, err := NewTestPartitionStartService(pool)
	if err != nil {
		return nil, fmt.Errorf("initialize final-test start service: %w", err)
	}
	finalizer, err := NewTestPartitionFinalizationService(pool)
	if err != nil {
		return nil, fmt.Errorf("initialize final-test finalization service: %w", err)
	}
	return NewManagedTestPartitionHandler(executions, pipeline, start, finalizer, finalizer)
}

func (h *ManagedTestPartitionHandler) Start(ctx context.Context, job jobs.Job, workerID string) error {
	if h == nil || h.executions == nil || h.start == nil {
		return errors.New("managed final-test handler is not initialized")
	}
	ref, err := ParseTestPartitionJob(job)
	if err != nil {
		return permanentTestPartitionJobError("INVALID_TEST_PARTITION_JOB", err)
	}
	if strings.TrimSpace(workerID) == "" {
		return permanentTestPartitionJobError("INVALID_WORKER_ID", errors.New("worker ID is required"))
	}

	// Repository.Get verifies the frozen selection artifact and all referenced
	// train/validation evidence before returning the test identity. This gives
	// the handler the exact artifact fingerprint without putting it in the
	// queue payload or reading any test candles.
	execution, err := h.executions.Get(ctx, ref.ExperimentID, ref.TestPartitionExecutionID)
	if err != nil {
		return fmt.Errorf("integrity-read frozen selection through test execution identity: %w", err)
	}
	started, err := h.start.Start(ctx, TestPartitionStartRequest{
		ExperimentID:             ref.ExperimentID,
		ArtifactFingerprint:      execution.SelectionArtifactFingerprint,
		TestPartitionExecutionID: ref.TestPartitionExecutionID,
		JobID:                    job.ID, WorkerID: workerID, StartedAt: h.timestamp(),
	})
	if err != nil {
		return fmt.Errorf("start frozen final-test execution under active queue lease: %w", err)
	}
	if started.ExperimentID != ref.ExperimentID ||
		started.ExecutionID != ref.TestPartitionExecutionID ||
		started.ArtifactFingerprint != execution.SelectionArtifactFingerprint ||
		started.SelectedTrialID != execution.SelectedTrialID ||
		started.InputFingerprint != execution.InputFingerprint ||
		started.BacktestRunID == "" || started.Attempt <= 0 {
		return permanentTestPartitionJobError("INVALID_TEST_PARTITION_START_RESULT",
			errors.New("final-test start returned a mismatched or incomplete frozen identity"))
	}
	h.mu.Lock()
	h.started[job.ID] = started
	h.mu.Unlock()
	return nil
}

func (h *ManagedTestPartitionHandler) Execute(ctx context.Context, job jobs.Job) (any, error) {
	if h == nil || h.pipeline == nil {
		return nil, errors.New("managed final-test handler is not initialized")
	}
	ref, err := ParseTestPartitionJob(job)
	if err != nil {
		return nil, permanentTestPartitionJobError("INVALID_TEST_PARTITION_JOB", err)
	}
	started, ok := h.getStarted(job.ID)
	if !ok || started.ExperimentID != ref.ExperimentID || started.ExecutionID != ref.TestPartitionExecutionID {
		return nil, permanentTestPartitionJobError("TEST_PARTITION_NOT_STARTED",
			errors.New("final-test must be started from the frozen identity under the current queue lease"))
	}
	output, err := h.pipeline.Execute(ctx, started.BacktestRunID)
	if err != nil {
		return nil, classifyTestPartitionExecutionError(err)
	}
	return output, nil
}

func (h *ManagedTestPartitionHandler) FinalizeSuccess(ctx context.Context, job jobs.Job, workerID string, value any) error {
	if h == nil || h.success == nil {
		return errors.New("managed final-test handler is not initialized")
	}
	ref, err := ParseTestPartitionJob(job)
	if err != nil {
		return permanentTestPartitionJobError("INVALID_TEST_PARTITION_JOB", err)
	}
	started, ok := h.getStarted(job.ID)
	if !ok || started.ExperimentID != ref.ExperimentID || started.ExecutionID != ref.TestPartitionExecutionID {
		return permanentTestPartitionJobError("TEST_PARTITION_NOT_STARTED", errors.New("final-test start binding is missing"))
	}
	output, ok := value.(appBacktest.ExecutionOutput)
	if !ok {
		return permanentTestPartitionJobError("INVALID_TEST_PARTITION_OUTPUT",
			fmt.Errorf("%w: expected ExecutionOutput, received %T", ErrInvalidTestPartitionOutput, value))
	}
	if output.Simulation.RunID != started.BacktestRunID {
		return permanentTestPartitionJobError("TEST_PARTITION_OUTPUT_RUN_MISMATCH",
			fmt.Errorf("%w: simulation run %q does not match frozen final-test run %q",
				ErrInvalidTestPartitionOutput, output.Simulation.RunID, started.BacktestRunID))
	}
	if strings.TrimSpace(workerID) == "" {
		return permanentTestPartitionJobError("INVALID_WORKER_ID", errors.New("worker ID is required"))
	}
	if err := h.success.FinalizeSuccess(ctx, TestPartitionSuccessFinalizationRequest{
		ExperimentID: started.ExperimentID, ExecutionID: started.ExecutionID,
		ArtifactFingerprint: started.ArtifactFingerprint, SelectedTrialID: started.SelectedTrialID,
		InputFingerprint: started.InputFingerprint, Attempt: started.Attempt,
		BacktestRunID: started.BacktestRunID, JobID: job.ID, WorkerID: workerID,
		FinishedAt: h.timestamp(), Simulation: output.Simulation, Metrics: output.Metrics,
	}); err != nil {
		return fmt.Errorf("atomically finalize frozen final-test result: %w", err)
	}
	h.deleteStarted(job.ID)
	return nil
}

func (h *ManagedTestPartitionHandler) FinalizeFailure(
	ctx context.Context, job jobs.Job, workerID string, failure jobs.JobError, retryDelay time.Duration,
) (string, error) {
	if h == nil || h.failure == nil {
		return "", errors.New("managed final-test handler is not initialized")
	}
	ref, err := ParseTestPartitionJob(job)
	if err != nil {
		return "", permanentTestPartitionJobError("INVALID_TEST_PARTITION_JOB", err)
	}
	started, ok := h.getStarted(job.ID)
	if !ok || started.ExperimentID != ref.ExperimentID || started.ExecutionID != ref.TestPartitionExecutionID {
		return "", errors.New("final-test start binding is missing")
	}
	if strings.TrimSpace(workerID) == "" || strings.TrimSpace(failure.Code) == "" || strings.TrimSpace(failure.Message) == "" {
		return "", errors.New("worker ID and structured final-test failure are required")
	}
	status, err := h.failure.FinalizeFailure(ctx, TestPartitionFailureFinalizationRequest{
		ExperimentID: started.ExperimentID, ExecutionID: started.ExecutionID,
		ArtifactFingerprint: started.ArtifactFingerprint, SelectedTrialID: started.SelectedTrialID,
		InputFingerprint: started.InputFingerprint, Attempt: started.Attempt,
		BacktestRunID: started.BacktestRunID, JobID: job.ID, WorkerID: workerID,
		OccurredAt: h.timestamp(), Failure: failure, RetryDelay: retryDelay,
	})
	if err != nil {
		return "", fmt.Errorf("atomically finalize failed final-test execution: %w", err)
	}
	h.deleteStarted(job.ID)
	return status, nil
}

func (h *ManagedTestPartitionHandler) FinalizeCancellation(ctx context.Context, job jobs.Job, workerID string) error {
	status, err := h.FinalizeFailure(ctx, job, workerID, jobs.JobError{
		Code: "TEST_PARTITION_CANCELLED", Message: "final-test cancellation was requested", Retryable: false,
	}, 0)
	if err != nil {
		return err
	}
	if status != "cancelled" {
		return fmt.Errorf("final-test cancellation returned queue status %q, want cancelled", status)
	}
	return nil
}

func (h *ManagedTestPartitionHandler) getStarted(jobID string) (TestPartitionStart, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	started, ok := h.started[jobID]
	return started, ok
}

func (h *ManagedTestPartitionHandler) deleteStarted(jobID string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(h.started, jobID)
}

func (h *ManagedTestPartitionHandler) timestamp() time.Time {
	if h != nil && h.now != nil {
		return h.now().UTC()
	}
	return time.Now().UTC()
}

type classifiedTestPartitionJobError struct {
	failure jobs.JobError
	cause   error
}

func (e classifiedTestPartitionJobError) Error() string {
	return e.failure.Code + ": " + e.failure.Message + ": " + e.cause.Error()
}
func (e classifiedTestPartitionJobError) Unwrap() error             { return e.cause }
func (e classifiedTestPartitionJobError) JobFailure() jobs.JobError { return e.failure }

func permanentTestPartitionJobError(code string, cause error) error {
	return classifiedTestPartitionJobError{
		failure: jobs.JobError{Code: code, Message: cause.Error(), Retryable: false},
		cause:   cause,
	}
}

func classifyTestPartitionExecutionError(err error) error {
	if err == nil {
		return nil
	}
	var classified interface{ JobFailure() jobs.JobError }
	if errors.As(err, &classified) {
		failure := classified.JobFailure()
		if strings.TrimSpace(failure.Code) != "" && strings.TrimSpace(failure.Message) != "" {
			return classifiedTestPartitionJobError{failure: failure, cause: err}
		}
	}
	switch {
	case errors.Is(err, appBacktest.ErrStrategyExecutorNotFound):
		return permanentTestPartitionJobError("UNSUPPORTED_STRATEGY_VERSION", err)
	case errors.Is(err, appBacktest.ErrExecutionDatasetMismatch),
		errors.Is(err, appBacktest.ErrDatasetFingerprintMismatch),
		errors.Is(err, appBacktest.ErrDatasetScopeMismatch),
		errors.Is(err, appBacktest.ErrDatasetTooLarge),
		errors.Is(err, appBacktest.ErrBacktestRunNotRunning):
		return permanentTestPartitionJobError("TEST_PARTITION_INPUT_INVALID", err)
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return classifiedTestPartitionJobError{
			failure: jobs.JobError{Code: "TEST_PARTITION_EXECUTION_INTERRUPTED", Message: "final-test execution was interrupted", Retryable: true},
			cause:   err,
		}
	default:
		return classifiedTestPartitionJobError{
			failure: jobs.JobError{Code: "TEST_PARTITION_EXECUTION_FAILED", Message: err.Error(), Retryable: true},
			cause:   err,
		}
	}
}

var _ workersupervisor.ManagedJobHandler = (*ManagedTestPartitionHandler)(nil)
