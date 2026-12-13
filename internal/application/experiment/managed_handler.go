package experiment

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"sync"
	"time"

	appBacktest "github.com/Fatih918/crypto-tools/internal/application/backtest"
	"github.com/Fatih918/crypto-tools/internal/jobs"
	"github.com/Fatih918/crypto-tools/internal/workersupervisor"
)

var (
	ErrInvalidTrialJob    = errors.New("invalid experiment trial job")
	ErrInvalidTrialOutput = errors.New("invalid experiment trial execution output")
)

type trialExecutionPipeline interface {
	Execute(context.Context, string) (appBacktest.ExecutionOutput, error)
}

type trialStarter interface {
	Start(context.Context, TrialStartRequest) (TrialStart, error)
}

type trialSuccessFinalizer interface {
	FinalizeSuccess(context.Context, TrialSuccessFinalizationRequest) error
}

type trialFailureFinalizer interface {
	FinalizeFailure(context.Context, TrialFailureFinalizationRequest) (string, error)
}

type managedTrialReference struct {
	experimentID string
	trialID      string
	ordinal      int
}

type ManagedHandler struct {
	pipeline trialExecutionPipeline
	start    trialStarter
	success  trialSuccessFinalizer
	failure  trialFailureFinalizer
	now      func() time.Time

	mu      sync.Mutex
	started map[string]TrialStart
}

func NewManagedHandler(
	pipeline trialExecutionPipeline,
	start trialStarter,
	success trialSuccessFinalizer,
	failure trialFailureFinalizer,
) (*ManagedHandler, error) {
	if pipeline == nil || start == nil || success == nil || failure == nil {
		return nil, errors.New("experiment pipeline and all trial lifecycle services are required")
	}
	return &ManagedHandler{
		pipeline: pipeline,
		start:    start,
		success:  success,
		failure:  failure,
		now:      func() time.Time { return time.Now().UTC() },
		started:  make(map[string]TrialStart),
	}, nil
}

func (h *ManagedHandler) Start(ctx context.Context, job jobs.Job, workerID string) error {
	if h == nil || h.start == nil {
		return errors.New("experiment managed handler is not initialized")
	}
	ref, err := parseTrialJob(job)
	if err != nil {
		return permanentTrialJobError("INVALID_EXPERIMENT_TRIAL_JOB", err)
	}
	if strings.TrimSpace(workerID) == "" {
		return permanentTrialJobError("INVALID_WORKER_ID", errors.New("worker ID is required"))
	}
	started, err := h.start.Start(ctx, TrialStartRequest{
		ExperimentID: ref.experimentID,
		TrialID:      ref.trialID,
		Ordinal:      ref.ordinal,
		JobID:        job.ID,
		WorkerID:     workerID,
		StartedAt:    h.timestamp(),
	})
	if err != nil {
		return fmt.Errorf("start experiment trial under active queue lease: %w", err)
	}
	if started.ExperimentID != ref.experimentID || started.TrialID != ref.trialID ||
		started.Ordinal != ref.ordinal || started.BacktestRunID == "" || started.Attempt <= 0 {
		return permanentTrialJobError("INVALID_TRIAL_START_RESULT", errors.New("trial start service returned mismatched or incomplete identity"))
	}
	h.mu.Lock()
	h.started[job.ID] = started
	h.mu.Unlock()
	return nil
}

func (h *ManagedHandler) Execute(ctx context.Context, job jobs.Job) (any, error) {
	if h == nil || h.pipeline == nil {
		return nil, errors.New("experiment managed handler is not initialized")
	}
	ref, err := parseTrialJob(job)
	if err != nil {
		return nil, permanentTrialJobError("INVALID_EXPERIMENT_TRIAL_JOB", err)
	}
	started, ok := h.getStarted(job.ID)
	if !ok {
		return nil, permanentTrialJobError("TRIAL_NOT_STARTED", errors.New("trial must be started under the current queue lease before execution"))
	}
	if started.ExperimentID != ref.experimentID || started.TrialID != ref.trialID || started.Ordinal != ref.ordinal {
		return nil, permanentTrialJobError("TRIAL_START_BINDING_MISMATCH", errors.New("started trial does not match queue payload"))
	}
	output, err := h.pipeline.Execute(ctx, started.BacktestRunID)
	if err != nil {
		return nil, classifyTrialExecutionError(err)
	}
	return output, nil
}

func (h *ManagedHandler) FinalizeSuccess(ctx context.Context, job jobs.Job, workerID string, value any) error {
	if h == nil || h.success == nil {
		return errors.New("experiment managed handler is not initialized")
	}
	ref, err := parseTrialJob(job)
	if err != nil {
		return permanentTrialJobError("INVALID_EXPERIMENT_TRIAL_JOB", err)
	}
	started, ok := h.getStarted(job.ID)
	if !ok {
		return permanentTrialJobError("TRIAL_NOT_STARTED", errors.New("trial start binding is missing"))
	}
	if !startedMatchesReference(started, ref) {
		return permanentTrialJobError("TRIAL_START_BINDING_MISMATCH", errors.New("started trial does not match queue payload"))
	}
	output, ok := value.(appBacktest.ExecutionOutput)
	if !ok {
		return permanentTrialJobError("INVALID_TRIAL_OUTPUT", fmt.Errorf("%w: expected ExecutionOutput, received %T", ErrInvalidTrialOutput, value))
	}
	if output.Simulation.RunID != started.BacktestRunID {
		return permanentTrialJobError("TRIAL_OUTPUT_RUN_MISMATCH", fmt.Errorf("%w: simulation run %q does not match trial run %q", ErrInvalidTrialOutput, output.Simulation.RunID, started.BacktestRunID))
	}
	if strings.TrimSpace(workerID) == "" {
		return permanentTrialJobError("INVALID_WORKER_ID", errors.New("worker ID is required"))
	}
	if err := h.success.FinalizeSuccess(ctx, TrialSuccessFinalizationRequest{
		ExperimentID:  ref.experimentID,
		TrialID:       ref.trialID,
		Ordinal:       ref.ordinal,
		Attempt:       started.Attempt,
		BacktestRunID: started.BacktestRunID,
		JobID:         job.ID,
		WorkerID:      workerID,
		FinishedAt:    h.timestamp(),
		Simulation:    output.Simulation,
		Metrics:       output.Metrics,
	}); err != nil {
		return fmt.Errorf("atomically finalize successful experiment trial: %w", err)
	}
	h.deleteStarted(job.ID)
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
		return "", errors.New("experiment managed handler is not initialized")
	}
	ref, err := parseTrialJob(job)
	if err != nil {
		return "", permanentTrialJobError("INVALID_EXPERIMENT_TRIAL_JOB", err)
	}
	started, ok := h.getStarted(job.ID)
	if !ok {
		return "", errors.New("experiment trial start binding is missing")
	}
	if !startedMatchesReference(started, ref) {
		return "", permanentTrialJobError("TRIAL_START_BINDING_MISMATCH", errors.New("started trial does not match queue payload"))
	}
	if strings.TrimSpace(workerID) == "" || strings.TrimSpace(failure.Code) == "" ||
		strings.TrimSpace(failure.Message) == "" {
		return "", errors.New("worker ID and structured trial failure are required")
	}
	status, err := h.failure.FinalizeFailure(ctx, TrialFailureFinalizationRequest{
		ExperimentID:  ref.experimentID,
		TrialID:       ref.trialID,
		Ordinal:       ref.ordinal,
		Attempt:       started.Attempt,
		BacktestRunID: started.BacktestRunID,
		JobID:         job.ID,
		WorkerID:      workerID,
		OccurredAt:    h.timestamp(),
		Failure:       failure,
		RetryDelay:    retryDelay,
	})
	if err != nil {
		return "", fmt.Errorf("atomically finalize failed experiment trial: %w", err)
	}
	h.deleteStarted(job.ID)
	return status, nil
}

func (h *ManagedHandler) FinalizeCancellation(ctx context.Context, job jobs.Job, workerID string) error {
	status, err := h.FinalizeFailure(ctx, job, workerID, jobs.JobError{
		Code:      "EXPERIMENT_TRIAL_CANCELLED",
		Message:   "experiment trial cancellation was requested",
		Retryable: false,
	}, 0)
	if err != nil {
		return err
	}
	if status != "cancelled" {
		return fmt.Errorf("experiment trial cancellation finalizer returned queue status %q, want cancelled", status)
	}
	return nil
}

func startedMatchesReference(started TrialStart, ref managedTrialReference) bool {
	return started.ExperimentID == ref.experimentID &&
		started.TrialID == ref.trialID &&
		started.Ordinal == ref.ordinal &&
		started.Attempt > 0 &&
		strings.TrimSpace(started.BacktestRunID) != ""
}

func (h *ManagedHandler) getStarted(jobID string) (TrialStart, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	started, ok := h.started[jobID]
	return started, ok
}

func (h *ManagedHandler) deleteStarted(jobID string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(h.started, jobID)
}

func (h *ManagedHandler) timestamp() time.Time {
	if h != nil && h.now != nil {
		return h.now().UTC()
	}
	return time.Now().UTC()
}

func parseTrialJob(job jobs.Job) (managedTrialReference, error) {
	if job.JobType != TrialExecuteJobType {
		return managedTrialReference{}, fmt.Errorf("job type %q is not %q", job.JobType, TrialExecuteJobType)
	}
	if job.SchemaVersion != TrialExecuteJobSchema {
		return managedTrialReference{}, fmt.Errorf("unsupported trial queue schema %q", job.SchemaVersion)
	}
	if strings.TrimSpace(job.ID) == "" || len(job.Payload) != 3 {
		return managedTrialReference{}, errors.New("trial job requires an ID and exactly experiment_id, trial_id, and ordinal")
	}
	experimentID, ok := job.Payload["experiment_id"].(string)
	if !ok || strings.TrimSpace(experimentID) == "" || strings.TrimSpace(experimentID) != experimentID {
		return managedTrialReference{}, errors.New("payload experiment_id must be a canonical non-empty string")
	}
	trialID, ok := job.Payload["trial_id"].(string)
	if !ok || strings.TrimSpace(trialID) == "" || strings.TrimSpace(trialID) != trialID {
		return managedTrialReference{}, errors.New("payload trial_id must be a canonical non-empty string")
	}
	ordinal, ok := trialOrdinal(job.Payload["ordinal"])
	if !ok || ordinal < 0 {
		return managedTrialReference{}, errors.New("payload ordinal must be a non-negative integer")
	}
	return managedTrialReference{experimentID: experimentID, trialID: trialID, ordinal: ordinal}, nil
}

func trialOrdinal(value any) (int, bool) {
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
		if math.IsNaN(typed) || math.IsInf(typed, 0) || math.Trunc(typed) != typed ||
			typed > float64(math.MaxInt) || typed < float64(math.MinInt) {
			return 0, false
		}
		return int(typed), true
	default:
		return 0, false
	}
}

type classifiedTrialJobError struct {
	failure jobs.JobError
	cause   error
}

func (e classifiedTrialJobError) Error() string {
	return e.failure.Code + ": " + e.failure.Message + ": " + e.cause.Error()
}
func (e classifiedTrialJobError) Unwrap() error             { return e.cause }
func (e classifiedTrialJobError) JobFailure() jobs.JobError { return e.failure }

func permanentTrialJobError(code string, cause error) error {
	return classifiedTrialJobError{
		failure: jobs.JobError{Code: code, Message: cause.Error(), Retryable: false},
		cause:   cause,
	}
}

func classifyTrialExecutionError(err error) error {
	if err == nil {
		return nil
	}
	var classified interface {
		JobFailure() jobs.JobError
	}
	if errors.As(err, &classified) {
		failure := classified.JobFailure()
		if strings.TrimSpace(failure.Code) != "" && strings.TrimSpace(failure.Message) != "" {
			return classifiedTrialJobError{failure: failure, cause: err}
		}
	}
	switch {
	case errors.Is(err, appBacktest.ErrStrategyExecutorNotFound):
		return permanentTrialJobError("UNSUPPORTED_STRATEGY_VERSION", err)
	case errors.Is(err, appBacktest.ErrExecutionDatasetMismatch),
		errors.Is(err, appBacktest.ErrDatasetFingerprintMismatch),
		errors.Is(err, appBacktest.ErrDatasetScopeMismatch),
		errors.Is(err, appBacktest.ErrDatasetTooLarge),
		errors.Is(err, appBacktest.ErrBacktestRunNotRunning):
		return permanentTrialJobError("EXPERIMENT_TRIAL_INPUT_INVALID", err)
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return classifiedTrialJobError{
			failure: jobs.JobError{Code: "EXPERIMENT_TRIAL_EXECUTION_INTERRUPTED", Message: "experiment trial execution was interrupted", Retryable: true},
			cause:   err,
		}
	default:
		return classifiedTrialJobError{
			failure: jobs.JobError{Code: "EXPERIMENT_TRIAL_EXECUTION_FAILED", Message: err.Error(), Retryable: true},
			cause:   err,
		}
	}
}

var _ workersupervisor.ManagedJobHandler = (*ManagedHandler)(nil)
