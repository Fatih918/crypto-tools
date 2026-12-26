package experiment

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	appBacktest "github.com/Fatih918/crypto-tools/internal/application/backtest"
	"github.com/Fatih918/crypto-tools/internal/jobs"
	"github.com/Fatih918/crypto-tools/internal/workersupervisor"
	"github.com/jackc/pgx/v5/pgxpool"
)

var (
	ErrInvalidPartitionManagedJob = errors.New("invalid managed partition job")
	ErrInvalidPartitionOutput     = errors.New("invalid managed partition execution output")
)

type partitionExecutionPipeline interface {
	Execute(context.Context, string) (appBacktest.ExecutionOutput, error)
}

type partitionStarter interface {
	Start(context.Context, PartitionStartRequest) (PartitionStart, error)
}

type partitionSuccessFinalizer interface {
	FinalizeSuccess(context.Context, PartitionSuccessFinalizationRequest) error
}

type partitionFailureFinalizer interface {
	FinalizeFailure(context.Context, PartitionFailureFinalizationRequest) (string, error)
}

type ManagedPartitionHandler struct {
	pipeline partitionExecutionPipeline
	start    partitionStarter
	success  partitionSuccessFinalizer
	failure  partitionFailureFinalizer
	now      func() time.Time

	mu      sync.Mutex
	started map[string]PartitionStart
}

func NewManagedPartitionHandler(
	pipeline partitionExecutionPipeline,
	start partitionStarter,
	success partitionSuccessFinalizer,
	failure partitionFailureFinalizer,
) (*ManagedPartitionHandler, error) {
	if pipeline == nil || start == nil || success == nil || failure == nil {
		return nil, errors.New("partition pipeline and all lifecycle services are required")
	}
	return &ManagedPartitionHandler{
		pipeline: pipeline, start: start, success: success, failure: failure,
		now:     func() time.Time { return time.Now().UTC() },
		started: make(map[string]PartitionStart),
	}, nil
}

// NewPostgresManagedPartitionHandler constructs the partition lifecycle
// services from the worker's production PostgreSQL pool. It intentionally does
// not register the handler; registration follows end-to-end worker acceptance.
func NewPostgresManagedPartitionHandler(pool *pgxpool.Pool, pipeline partitionExecutionPipeline) (*ManagedPartitionHandler, error) {
	if pool == nil {
		return nil, errors.New("PostgreSQL pool is required")
	}
	start, err := NewPartitionStartService(pool)
	if err != nil {
		return nil, fmt.Errorf("initialize partition start service: %w", err)
	}
	finalizer, err := NewPartitionFinalizationService(pool)
	if err != nil {
		return nil, fmt.Errorf("initialize partition finalization service: %w", err)
	}
	return NewManagedPartitionHandler(pipeline, start, finalizer, finalizer)
}

func (h *ManagedPartitionHandler) Start(ctx context.Context, job jobs.Job, workerID string) error {
	if h == nil || h.start == nil {
		return errors.New("managed partition handler is not initialized")
	}
	ref, err := ParsePartitionJob(job)
	if err != nil {
		return permanentPartitionJobError("INVALID_EXPERIMENT_PARTITION_JOB", err)
	}
	if strings.TrimSpace(workerID) == "" {
		return permanentPartitionJobError("INVALID_WORKER_ID", errors.New("worker ID is required"))
	}
	started, err := h.start.Start(ctx, PartitionStartRequest{
		ExperimentID: ref.ExperimentID, ExecutionID: ref.PartitionExecutionID,
		JobID: job.ID, WorkerID: workerID, StartedAt: h.timestamp(),
	})
	if err != nil {
		return fmt.Errorf("start experiment partition under active queue lease: %w", err)
	}
	if started.ExperimentID != ref.ExperimentID ||
		started.ExecutionID != ref.PartitionExecutionID ||
		started.BacktestRunID == "" || started.Attempt <= 0 ||
		(started.Partition != "train" && started.Partition != "validation") {
		return permanentPartitionJobError("INVALID_PARTITION_START_RESULT",
			errors.New("partition start service returned mismatched or incomplete identity"))
	}
	h.mu.Lock()
	h.started[job.ID] = started
	h.mu.Unlock()
	return nil
}

func (h *ManagedPartitionHandler) Execute(ctx context.Context, job jobs.Job) (any, error) {
	if h == nil || h.pipeline == nil {
		return nil, errors.New("managed partition handler is not initialized")
	}
	ref, err := ParsePartitionJob(job)
	if err != nil {
		return nil, permanentPartitionJobError("INVALID_EXPERIMENT_PARTITION_JOB", err)
	}
	started, ok := h.getStarted(job.ID)
	if !ok {
		return nil, permanentPartitionJobError("PARTITION_NOT_STARTED",
			errors.New("partition must be started under the current queue lease before execution"))
	}
	if !partitionStartMatchesReference(started, ref) {
		return nil, permanentPartitionJobError("PARTITION_START_BINDING_MISMATCH",
			errors.New("started partition does not match queue payload"))
	}
	output, err := h.pipeline.Execute(ctx, started.BacktestRunID)
	if err != nil {
		return nil, classifyPartitionExecutionError(err)
	}
	return output, nil
}

func (h *ManagedPartitionHandler) FinalizeSuccess(ctx context.Context, job jobs.Job, workerID string, value any) error {
	if h == nil || h.success == nil {
		return errors.New("managed partition handler is not initialized")
	}
	ref, err := ParsePartitionJob(job)
	if err != nil {
		return permanentPartitionJobError("INVALID_EXPERIMENT_PARTITION_JOB", err)
	}
	started, ok := h.getStarted(job.ID)
	if !ok {
		return permanentPartitionJobError("PARTITION_NOT_STARTED", errors.New("partition start binding is missing"))
	}
	if !partitionStartMatchesReference(started, ref) {
		return permanentPartitionJobError("PARTITION_START_BINDING_MISMATCH", errors.New("started partition does not match queue payload"))
	}
	output, ok := value.(appBacktest.ExecutionOutput)
	if !ok {
		return permanentPartitionJobError("INVALID_PARTITION_OUTPUT",
			fmt.Errorf("%w: expected ExecutionOutput, received %T", ErrInvalidPartitionOutput, value))
	}
	if output.Simulation.RunID != started.BacktestRunID {
		return permanentPartitionJobError("PARTITION_OUTPUT_RUN_MISMATCH",
			fmt.Errorf("%w: simulation run %q does not match partition run %q",
				ErrInvalidPartitionOutput, output.Simulation.RunID, started.BacktestRunID))
	}
	if strings.TrimSpace(workerID) == "" {
		return permanentPartitionJobError("INVALID_WORKER_ID", errors.New("worker ID is required"))
	}
	if err := h.success.FinalizeSuccess(ctx, PartitionSuccessFinalizationRequest{
		ExperimentID: ref.ExperimentID, ExecutionID: ref.PartitionExecutionID,
		Attempt: started.Attempt, BacktestRunID: started.BacktestRunID,
		JobID: job.ID, WorkerID: workerID, FinishedAt: h.timestamp(),
		Simulation: output.Simulation, Metrics: output.Metrics,
	}); err != nil {
		return fmt.Errorf("atomically finalize successful experiment partition: %w", err)
	}
	h.deleteStarted(job.ID)
	return nil
}

func (h *ManagedPartitionHandler) FinalizeFailure(
	ctx context.Context, job jobs.Job, workerID string, failure jobs.JobError, retryDelay time.Duration,
) (string, error) {
	if h == nil || h.failure == nil {
		return "", errors.New("managed partition handler is not initialized")
	}
	ref, err := ParsePartitionJob(job)
	if err != nil {
		return "", permanentPartitionJobError("INVALID_EXPERIMENT_PARTITION_JOB", err)
	}
	started, ok := h.getStarted(job.ID)
	if !ok {
		return "", errors.New("experiment partition start binding is missing")
	}
	if !partitionStartMatchesReference(started, ref) {
		return "", permanentPartitionJobError("PARTITION_START_BINDING_MISMATCH", errors.New("started partition does not match queue payload"))
	}
	if strings.TrimSpace(workerID) == "" || strings.TrimSpace(failure.Code) == "" ||
		strings.TrimSpace(failure.Message) == "" {
		return "", errors.New("worker ID and structured partition failure are required")
	}
	status, err := h.failure.FinalizeFailure(ctx, PartitionFailureFinalizationRequest{
		ExperimentID: ref.ExperimentID, ExecutionID: ref.PartitionExecutionID,
		Attempt: started.Attempt, BacktestRunID: started.BacktestRunID,
		JobID: job.ID, WorkerID: workerID, OccurredAt: h.timestamp(),
		Failure: failure, RetryDelay: retryDelay,
	})
	if err != nil {
		return "", fmt.Errorf("atomically finalize failed experiment partition: %w", err)
	}
	h.deleteStarted(job.ID)
	return status, nil
}

func (h *ManagedPartitionHandler) FinalizeCancellation(ctx context.Context, job jobs.Job, workerID string) error {
	status, err := h.FinalizeFailure(ctx, job, workerID, jobs.JobError{
		Code:      "EXPERIMENT_PARTITION_CANCELLED",
		Message:   "experiment partition cancellation was requested",
		Retryable: false,
	}, 0)
	if err != nil {
		return err
	}
	if status != "cancelled" {
		return fmt.Errorf("experiment partition cancellation finalizer returned queue status %q, want cancelled", status)
	}
	return nil
}

func partitionStartMatchesReference(started PartitionStart, ref PartitionJobReference) bool {
	return started.ExperimentID == ref.ExperimentID &&
		started.ExecutionID == ref.PartitionExecutionID &&
		started.Attempt > 0 && strings.TrimSpace(started.BacktestRunID) != "" &&
		(started.Partition == "train" || started.Partition == "validation")
}

func (h *ManagedPartitionHandler) getStarted(jobID string) (PartitionStart, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	started, ok := h.started[jobID]
	return started, ok
}

func (h *ManagedPartitionHandler) deleteStarted(jobID string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(h.started, jobID)
}

func (h *ManagedPartitionHandler) timestamp() time.Time {
	if h != nil && h.now != nil {
		return h.now().UTC()
	}
	return time.Now().UTC()
}

type classifiedPartitionJobError struct {
	failure jobs.JobError
	cause   error
}

func (e classifiedPartitionJobError) Error() string {
	return e.failure.Code + ": " + e.failure.Message + ": " + e.cause.Error()
}
func (e classifiedPartitionJobError) Unwrap() error             { return e.cause }
func (e classifiedPartitionJobError) JobFailure() jobs.JobError { return e.failure }

func permanentPartitionJobError(code string, cause error) error {
	return classifiedPartitionJobError{
		failure: jobs.JobError{Code: code, Message: cause.Error(), Retryable: false},
		cause:   cause,
	}
}

func classifyPartitionExecutionError(err error) error {
	if err == nil {
		return nil
	}
	var classified interface{ JobFailure() jobs.JobError }
	if errors.As(err, &classified) {
		failure := classified.JobFailure()
		if strings.TrimSpace(failure.Code) != "" && strings.TrimSpace(failure.Message) != "" {
			return classifiedPartitionJobError{failure: failure, cause: err}
		}
	}
	switch {
	case errors.Is(err, appBacktest.ErrStrategyExecutorNotFound):
		return permanentPartitionJobError("UNSUPPORTED_STRATEGY_VERSION", err)
	case errors.Is(err, appBacktest.ErrExecutionDatasetMismatch),
		errors.Is(err, appBacktest.ErrDatasetFingerprintMismatch),
		errors.Is(err, appBacktest.ErrDatasetScopeMismatch),
		errors.Is(err, appBacktest.ErrDatasetTooLarge),
		errors.Is(err, appBacktest.ErrBacktestRunNotRunning):
		return permanentPartitionJobError("EXPERIMENT_PARTITION_INPUT_INVALID", err)
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return classifiedPartitionJobError{
			failure: jobs.JobError{Code: "EXPERIMENT_PARTITION_EXECUTION_INTERRUPTED", Message: "experiment partition execution was interrupted", Retryable: true},
			cause:   err,
		}
	default:
		return classifiedPartitionJobError{
			failure: jobs.JobError{Code: "EXPERIMENT_PARTITION_EXECUTION_FAILED", Message: err.Error(), Retryable: true},
			cause:   err,
		}
	}
}

var _ workersupervisor.ManagedJobHandler = (*ManagedPartitionHandler)(nil)
