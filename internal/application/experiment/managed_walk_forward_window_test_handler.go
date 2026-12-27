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

var ErrInvalidWalkForwardWindowTestJob = errors.New("invalid managed walk-forward window test job")

type walkForwardManagedExecutionReader interface {
	Get(context.Context, string, string, string) (domainExperiment.WalkForwardWindowTestExecution, error)
}
type walkForwardManagedPipeline interface {
	Execute(context.Context, string) (appBacktest.ExecutionOutput, error)
}
type walkForwardManagedStarter interface {
	Start(context.Context, WalkForwardWindowTestStartRequest) (WalkForwardWindowTestStart, error)
}
type walkForwardManagedSuccessFinalizer interface {
	FinalizeSuccess(context.Context, WalkForwardWindowTestSuccessRequest) error
}
type walkForwardManagedFailureFinalizer interface {
	FinalizeFailure(context.Context, WalkForwardWindowTestFailureRequest) (string, error)
}

type ManagedWalkForwardWindowTestHandler struct {
	executions walkForwardManagedExecutionReader
	pipeline   walkForwardManagedPipeline
	start      walkForwardManagedStarter
	success    walkForwardManagedSuccessFinalizer
	failure    walkForwardManagedFailureFinalizer
	now        func() time.Time
	mu         sync.Mutex
	started    map[string]WalkForwardWindowTestStart
}

func NewManagedWalkForwardWindowTestHandler(
	executions walkForwardManagedExecutionReader, pipeline walkForwardManagedPipeline,
	start walkForwardManagedStarter, success walkForwardManagedSuccessFinalizer,
	failure walkForwardManagedFailureFinalizer,
) (*ManagedWalkForwardWindowTestHandler, error) {
	if executions == nil || pipeline == nil || start == nil || success == nil || failure == nil {
		return nil, errors.New("walk-forward execution reader, M13 pipeline and lifecycle services are required")
	}
	return &ManagedWalkForwardWindowTestHandler{executions: executions, pipeline: pipeline, start: start,
		success: success, failure: failure, now: func() time.Time { return time.Now().UTC() },
		started: make(map[string]WalkForwardWindowTestStart)}, nil
}

func NewPostgresManagedWalkForwardWindowTestHandler(pool *pgxpool.Pool, pipeline walkForwardManagedPipeline) (*ManagedWalkForwardWindowTestHandler, error) {
	if pool == nil {
		return nil, errors.New("PostgreSQL pool is required")
	}
	executions, err := database.NewExperimentWalkForwardWindowTestExecutionRepository(pool)
	if err != nil {
		return nil, fmt.Errorf("initialize immutable window execution repository: %w", err)
	}
	start, err := NewWalkForwardWindowTestStartService(pool)
	if err != nil {
		return nil, fmt.Errorf("initialize window execution start service: %w", err)
	}
	finalizer, err := NewWalkForwardWindowTestFinalizationService(pool)
	if err != nil {
		return nil, fmt.Errorf("initialize window execution finalizer: %w", err)
	}
	return NewManagedWalkForwardWindowTestHandler(executions, pipeline, start, finalizer, finalizer)
}

func (h *ManagedWalkForwardWindowTestHandler) Start(ctx context.Context, job jobs.Job, workerID string) error {
	if h == nil || h.executions == nil || h.start == nil {
		return errors.New("walk-forward managed handler is not initialized")
	}
	ref, err := ParseWalkForwardWindowTestJob(job)
	if err != nil {
		return permanentWalkForwardWindowJobError("INVALID_WALK_FORWARD_WINDOW_JOB", err)
	}
	if strings.TrimSpace(workerID) == "" {
		return permanentWalkForwardWindowJobError("INVALID_WORKER_ID", errors.New("worker ID is required"))
	}
	execution, err := h.executions.Get(ctx, ref.ExperimentID, ref.ScheduleFingerprint, ref.ExecutionID)
	if err != nil {
		return fmt.Errorf("integrity-read immutable walk-forward window execution: %w", err)
	}
	started, err := h.start.Start(ctx, WalkForwardWindowTestStartRequest{
		ExperimentID: ref.ExperimentID, ScheduleFingerprint: ref.ScheduleFingerprint,
		ExecutionID: ref.ExecutionID, JobID: job.ID, WorkerID: workerID, StartedAt: h.timestamp(),
	})
	if err != nil {
		return fmt.Errorf("start walk-forward test under active queue lease: %w", err)
	}
	if started.ExperimentID != ref.ExperimentID || started.ScheduleFingerprint != ref.ScheduleFingerprint ||
		started.ExecutionID != ref.ExecutionID || started.SelectionFingerprint != execution.SelectionFingerprint ||
		started.SelectedTrialID != execution.SelectedTrialID || started.InputFingerprint != execution.InputFingerprint ||
		started.BacktestRunID == "" || started.Attempt <= 0 {
		return permanentWalkForwardWindowJobError("INVALID_WALK_FORWARD_START_RESULT", errors.New("start result does not match immutable window execution"))
	}
	h.mu.Lock()
	h.started[job.ID] = started
	h.mu.Unlock()
	return nil
}

func (h *ManagedWalkForwardWindowTestHandler) Execute(ctx context.Context, job jobs.Job) (any, error) {
	if h == nil || h.pipeline == nil {
		return nil, errors.New("walk-forward managed handler is not initialized")
	}
	ref, err := ParseWalkForwardWindowTestJob(job)
	if err != nil {
		return nil, permanentWalkForwardWindowJobError("INVALID_WALK_FORWARD_WINDOW_JOB", err)
	}
	started, ok := h.getStarted(job.ID)
	if !ok || started.ExperimentID != ref.ExperimentID || started.ScheduleFingerprint != ref.ScheduleFingerprint || started.ExecutionID != ref.ExecutionID {
		return nil, permanentWalkForwardWindowJobError("WALK_FORWARD_WINDOW_NOT_STARTED", errors.New("window test must be started under current queue lease"))
	}
	output, err := h.pipeline.Execute(ctx, started.BacktestRunID)
	if err != nil {
		return nil, classifyWalkForwardWindowExecutionError(err)
	}
	return output, nil
}

func (h *ManagedWalkForwardWindowTestHandler) FinalizeSuccess(ctx context.Context, job jobs.Job, workerID string, value any) error {
	if h == nil || h.success == nil {
		return errors.New("walk-forward managed handler is not initialized")
	}
	ref, err := ParseWalkForwardWindowTestJob(job)
	if err != nil {
		return permanentWalkForwardWindowJobError("INVALID_WALK_FORWARD_WINDOW_JOB", err)
	}
	started, ok := h.getStarted(job.ID)
	if !ok || started.ExecutionID != ref.ExecutionID {
		return permanentWalkForwardWindowJobError("WALK_FORWARD_WINDOW_NOT_STARTED", errors.New("start binding missing"))
	}
	output, ok := value.(appBacktest.ExecutionOutput)
	if !ok {
		return permanentWalkForwardWindowJobError("INVALID_WALK_FORWARD_OUTPUT", fmt.Errorf("expected ExecutionOutput, got %T", value))
	}
	if output.Simulation.RunID != started.BacktestRunID {
		return permanentWalkForwardWindowJobError("WALK_FORWARD_RUN_MISMATCH", errors.New("M13 output run does not match start binding"))
	}
	if strings.TrimSpace(workerID) == "" {
		return permanentWalkForwardWindowJobError("INVALID_WORKER_ID", errors.New("worker ID is required"))
	}
	execution, err := h.executions.Get(ctx, started.ExperimentID, started.ScheduleFingerprint, started.ExecutionID)
	if err != nil {
		return fmt.Errorf("integrity-read window execution before finalization: %w", err)
	}
	if err := h.success.FinalizeSuccess(ctx, WalkForwardWindowTestSuccessRequest{
		ExperimentID: started.ExperimentID, ScheduleFingerprint: started.ScheduleFingerprint,
		ExecutionID: started.ExecutionID, WindowID: execution.WindowID,
		SelectionFingerprint: started.SelectionFingerprint, SelectedTrialID: started.SelectedTrialID,
		DatasetFingerprint: execution.DatasetFingerprint, InputFingerprint: started.InputFingerprint,
		Attempt: started.Attempt, BacktestRunID: started.BacktestRunID,
		JobID: job.ID, WorkerID: workerID, FinishedAt: h.timestamp(),
		Simulation: output.Simulation, Metrics: output.Metrics,
	}); err != nil {
		return fmt.Errorf("atomically finalize walk-forward window result: %w", err)
	}
	h.deleteStarted(job.ID)
	return nil
}

func (h *ManagedWalkForwardWindowTestHandler) FinalizeFailure(ctx context.Context, job jobs.Job, workerID string, failure jobs.JobError, retryDelay time.Duration) (string, error) {
	if h == nil || h.failure == nil {
		return "", errors.New("walk-forward managed handler is not initialized")
	}
	ref, err := ParseWalkForwardWindowTestJob(job)
	if err != nil {
		return "", permanentWalkForwardWindowJobError("INVALID_WALK_FORWARD_WINDOW_JOB", err)
	}
	started, ok := h.getStarted(job.ID)
	if !ok || started.ExecutionID != ref.ExecutionID {
		return "", errors.New("walk-forward start binding is missing")
	}
	execution, err := h.executions.Get(ctx, started.ExperimentID, started.ScheduleFingerprint, started.ExecutionID)
	if err != nil {
		return "", fmt.Errorf("integrity-read window execution for failure finalization: %w", err)
	}
	if strings.TrimSpace(workerID) == "" || strings.TrimSpace(failure.Code) == "" || strings.TrimSpace(failure.Message) == "" {
		return "", errors.New("worker ID and structured failure are required")
	}
	status, err := h.failure.FinalizeFailure(ctx, WalkForwardWindowTestFailureRequest{
		ExperimentID: started.ExperimentID, ScheduleFingerprint: started.ScheduleFingerprint,
		ExecutionID: started.ExecutionID, WindowID: execution.WindowID,
		SelectionFingerprint: started.SelectionFingerprint, InputFingerprint: started.InputFingerprint,
		Attempt: started.Attempt, BacktestRunID: started.BacktestRunID, JobID: job.ID, WorkerID: workerID,
		OccurredAt: h.timestamp(), Failure: failure, RetryDelay: retryDelay,
	})
	if err != nil {
		return "", fmt.Errorf("atomically finalize failed walk-forward window: %w", err)
	}
	h.deleteStarted(job.ID)
	return status, nil
}

func (h *ManagedWalkForwardWindowTestHandler) FinalizeCancellation(ctx context.Context, job jobs.Job, workerID string) error {
	status, err := h.FinalizeFailure(ctx, job, workerID, jobs.JobError{Code: "WALK_FORWARD_WINDOW_CANCELLED", Message: "walk-forward window test cancellation requested", Retryable: false}, 0)
	if err != nil {
		return err
	}
	if status != "cancelled" {
		return fmt.Errorf("walk-forward cancellation returned queue status %q", status)
	}
	return nil
}
func (h *ManagedWalkForwardWindowTestHandler) getStarted(jobID string) (WalkForwardWindowTestStart, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	v, ok := h.started[jobID]
	return v, ok
}
func (h *ManagedWalkForwardWindowTestHandler) deleteStarted(jobID string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(h.started, jobID)
}
func (h *ManagedWalkForwardWindowTestHandler) timestamp() time.Time {
	if h != nil && h.now != nil {
		return h.now().UTC()
	}
	return time.Now().UTC()
}

type classifiedWalkForwardWindowJobError struct {
	failure jobs.JobError
	cause   error
}

func (e classifiedWalkForwardWindowJobError) Error() string {
	return e.failure.Code + ": " + e.failure.Message + ": " + e.cause.Error()
}
func (e classifiedWalkForwardWindowJobError) Unwrap() error             { return e.cause }
func (e classifiedWalkForwardWindowJobError) JobFailure() jobs.JobError { return e.failure }
func permanentWalkForwardWindowJobError(code string, cause error) error {
	return classifiedWalkForwardWindowJobError{failure: jobs.JobError{Code: code, Message: cause.Error(), Retryable: false}, cause: cause}
}
func classifyWalkForwardWindowExecutionError(err error) error {
	if err == nil {
		return nil
	}
	var classified interface{ JobFailure() jobs.JobError }
	if errors.As(err, &classified) {
		f := classified.JobFailure()
		if f.Code != "" && f.Message != "" {
			return classifiedWalkForwardWindowJobError{failure: f, cause: err}
		}
	}
	switch {
	case errors.Is(err, appBacktest.ErrStrategyExecutorNotFound):
		return permanentWalkForwardWindowJobError("UNSUPPORTED_STRATEGY_VERSION", err)
	case errors.Is(err, appBacktest.ErrExecutionDatasetMismatch), errors.Is(err, appBacktest.ErrDatasetFingerprintMismatch),
		errors.Is(err, appBacktest.ErrDatasetScopeMismatch), errors.Is(err, appBacktest.ErrDatasetTooLarge),
		errors.Is(err, appBacktest.ErrBacktestRunNotRunning):
		return permanentWalkForwardWindowJobError("WALK_FORWARD_INPUT_INVALID", err)
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return classifiedWalkForwardWindowJobError{failure: jobs.JobError{Code: "WALK_FORWARD_EXECUTION_INTERRUPTED", Message: "window execution interrupted", Retryable: true}, cause: err}
	default:
		return classifiedWalkForwardWindowJobError{failure: jobs.JobError{Code: "WALK_FORWARD_EXECUTION_FAILED", Message: err.Error(), Retryable: true}, cause: err}
	}
}

var _ workersupervisor.ManagedJobHandler = (*ManagedWalkForwardWindowTestHandler)(nil)
