package backtest

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	domain "github.com/Fatih918/crypto-tools/internal/backtest"
	"github.com/Fatih918/crypto-tools/internal/jobs"
	"github.com/Fatih918/crypto-tools/internal/workersupervisor"
)

var (
	ErrInvalidBacktestJob    = errors.New("invalid backtest execution job")
	ErrInvalidBacktestOutput = errors.New("invalid backtest execution output")
)

type backtestRunStarter interface {
	Finalize(context.Context, StartFinalizationRequest) error
}

type backtestSuccessFinalizer interface {
	Finalize(context.Context, SuccessFinalizationRequest) error
}

type backtestFailureFinalizer interface {
	Finalize(context.Context, FailureFinalizationRequest) (string, error)
}

// ManagedHandler adapts the backtest application services to the supervisor's
// lease-managed lifecycle. It never writes queue or run state outside the
// transaction-aware finalization services.
type ManagedHandler struct {
	pipeline *ExecutionPipeline
	start    backtestRunStarter
	success  backtestSuccessFinalizer
	failure  backtestFailureFinalizer
	now      func() time.Time
}

func NewManagedHandler(
	pipeline *ExecutionPipeline,
	start backtestRunStarter,
	success backtestSuccessFinalizer,
	failure backtestFailureFinalizer,
) (*ManagedHandler, error) {
	if pipeline == nil || start == nil || success == nil || failure == nil {
		return nil, errors.New("backtest pipeline and all lifecycle finalizers are required")
	}
	return &ManagedHandler{
		pipeline: pipeline, start: start, success: success, failure: failure,
		now: func() time.Time { return time.Now().UTC() },
	}, nil
}

func (h *ManagedHandler) Start(ctx context.Context, job jobs.Job, workerID string) error {
	if h == nil || h.start == nil {
		return errors.New("backtest managed handler is not initialized")
	}
	ref, err := parseBacktestJob(job)
	if err != nil {
		return permanentBacktestJobError("INVALID_BACKTEST_JOB", err)
	}
	if strings.TrimSpace(workerID) == "" {
		return permanentBacktestJobError("INVALID_WORKER_ID", errors.New("worker ID is required"))
	}
	if err := h.start.Finalize(ctx, StartFinalizationRequest{
		RunID: ref.runID, JobID: job.ID, WorkerID: workerID, StartedAt: h.timestamp(),
	}); err != nil {
		return fmt.Errorf("start backtest run under active lease: %w", err)
	}
	return nil
}

func (h *ManagedHandler) Execute(ctx context.Context, job jobs.Job) (any, error) {
	if h == nil || h.pipeline == nil {
		return nil, errors.New("backtest managed handler is not initialized")
	}
	ref, err := parseBacktestJob(job)
	if err != nil {
		return nil, permanentBacktestJobError("INVALID_BACKTEST_JOB", err)
	}
	output, err := h.pipeline.Execute(ctx, ref.runID)
	if err != nil {
		return nil, classifyBacktestExecutionError(err)
	}
	return output, nil
}

func (h *ManagedHandler) FinalizeSuccess(ctx context.Context, job jobs.Job, workerID string, value any) error {
	if h == nil || h.success == nil {
		return errors.New("backtest managed handler is not initialized")
	}
	ref, err := parseBacktestJob(job)
	if err != nil {
		return permanentBacktestJobError("INVALID_BACKTEST_JOB", err)
	}
	output, ok := value.(ExecutionOutput)
	if !ok {
		return permanentBacktestJobError("INVALID_BACKTEST_OUTPUT", fmt.Errorf("%w: expected ExecutionOutput, received %T", ErrInvalidBacktestOutput, value))
	}
	if output.Simulation.RunID != ref.runID {
		return permanentBacktestJobError("BACKTEST_OUTPUT_RUN_MISMATCH", fmt.Errorf("%w: simulation run ID %q does not match job run ID %q", ErrInvalidBacktestOutput, output.Simulation.RunID, ref.runID))
	}
	if strings.TrimSpace(workerID) == "" {
		return permanentBacktestJobError("INVALID_WORKER_ID", errors.New("worker ID is required"))
	}
	if err := h.success.Finalize(ctx, SuccessFinalizationRequest{
		RunID: ref.runID, JobID: job.ID, WorkerID: workerID, FinishedAt: h.timestamp(),
		Simulation: output.Simulation, Metrics: output.Metrics,
	}); err != nil {
		return fmt.Errorf("atomically finalize successful backtest: %w", err)
	}
	return nil
}

func (h *ManagedHandler) FinalizeFailure(
	ctx context.Context,
	job jobs.Job,
	workerID string,
	failure jobs.JobError,
	retryDelay time.Duration,
) (string, error) {
	if h == nil || h.failure == nil {
		return "", errors.New("backtest managed handler is not initialized")
	}
	ref, err := parseBacktestJob(job)
	if err != nil {
		return "", permanentBacktestJobError("INVALID_BACKTEST_JOB", err)
	}
	if strings.TrimSpace(workerID) == "" || strings.TrimSpace(failure.Code) == "" || strings.TrimSpace(failure.Message) == "" {
		return "", errors.New("worker ID and structured failure details are required")
	}
	return h.failure.Finalize(ctx, FailureFinalizationRequest{
		RunID: ref.runID, JobID: job.ID, WorkerID: workerID,
		OccurredAt: h.timestamp(), Failure: failure, RetryDelay: retryDelay,
	})
}

func (h *ManagedHandler) FinalizeCancellation(ctx context.Context, job jobs.Job, workerID string) error {
	status, err := h.FinalizeFailure(ctx, job, workerID, jobs.JobError{
		Code: "BACKTEST_CANCELLED", Message: "backtest cancellation was requested", Retryable: false,
	}, 0)
	if err != nil {
		return err
	}
	if status != "cancelled" {
		return fmt.Errorf("backtest cancellation finalizer returned queue status %q, want cancelled", status)
	}
	return nil
}

type backtestJobReference struct {
	runID string
}

func parseBacktestJob(job jobs.Job) (backtestJobReference, error) {
	if job.JobType != BacktestExecuteJobType {
		return backtestJobReference{}, fmt.Errorf("job type %q is not %q", job.JobType, BacktestExecuteJobType)
	}
	if job.SchemaVersion != BacktestExecuteJobSchema {
		return backtestJobReference{}, fmt.Errorf("unsupported queue schema %q", job.SchemaVersion)
	}
	if strings.TrimSpace(job.ID) == "" {
		return backtestJobReference{}, errors.New("queue job ID is required")
	}
	if len(job.Payload) != 2 {
		return backtestJobReference{}, errors.New("backtest queue payload must contain exactly run_id and manifest_schema_version")
	}
	runID, ok := job.Payload["run_id"].(string)
	if !ok || strings.TrimSpace(runID) == "" || strings.TrimSpace(runID) != runID {
		return backtestJobReference{}, errors.New("payload run_id must be a non-empty canonical string")
	}
	version, ok := integerPayload(job.Payload["manifest_schema_version"])
	if !ok || version != domain.BacktestRunManifestSchemaVersion {
		return backtestJobReference{}, fmt.Errorf("unsupported manifest schema version %v", job.Payload["manifest_schema_version"])
	}
	return backtestJobReference{runID: runID}, nil
}

func integerPayload(value any) (int, bool) {
	switch typed := value.(type) {
	case int:
		return typed, true
	case int32:
		return int(typed), true
	case int64:
		if int64(int(typed)) != typed {
			return 0, false
		}
		return int(typed), true
	case float64:
		if math.IsNaN(typed) || math.IsInf(typed, 0) || math.Trunc(typed) != typed || typed > float64(math.MaxInt) || typed < float64(math.MinInt) {
			return 0, false
		}
		return int(typed), true
	default:
		return 0, false
	}
}

type classifiedBacktestJobError struct {
	failure jobs.JobError
	cause   error
}

func (e classifiedBacktestJobError) Error() string {
	return e.failure.Code + ": " + e.failure.Message + ": " + e.cause.Error()
}

func (e classifiedBacktestJobError) Unwrap() error             { return e.cause }
func (e classifiedBacktestJobError) JobFailure() jobs.JobError { return e.failure }

func permanentBacktestJobError(code string, cause error) error {
	return classifiedBacktestJobError{
		failure: jobs.JobError{Code: code, Message: cause.Error(), Retryable: false},
		cause:   cause,
	}
}

func classifyBacktestExecutionError(err error) error {
	switch {
	case errors.Is(err, ErrStrategyExecutorNotFound):
		return permanentBacktestJobError("UNSUPPORTED_STRATEGY_VERSION", err)
	case errors.Is(err, ErrExecutionDatasetMismatch),
		errors.Is(err, ErrDatasetFingerprintMismatch),
		errors.Is(err, ErrDatasetScopeMismatch),
		errors.Is(err, ErrDatasetTooLarge):
		return permanentBacktestJobError("BACKTEST_DATASET_INVALID", err)
	case errors.Is(err, ErrBacktestRunNotRunning):
		return permanentBacktestJobError("BACKTEST_RUN_STATE_INVALID", err)
	default:
		return classifiedBacktestJobError{
			failure: jobs.JobError{Code: "BACKTEST_EXECUTION_FAILED", Message: err.Error(), Retryable: true},
			cause:   err,
		}
	}
}

func (h *ManagedHandler) timestamp() time.Time {
	now := time.Now
	if h != nil && h.now != nil {
		return h.now().UTC()
	}
	return now().UTC()
}

var _ workersupervisor.ManagedJobHandler = (*ManagedHandler)(nil)
