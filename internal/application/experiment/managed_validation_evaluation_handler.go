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
	"github.com/jackc/pgx/v5/pgxpool"
)

type validationExecutionPipeline interface {
	Execute(context.Context, string) (appBacktest.ExecutionOutput, error)
}
type validationExecutionStarter interface {
	Start(context.Context, ValidationEvaluationStartRequest) (ValidationEvaluationStart, error)
}
type validationExecutionSuccessFinalizer interface {
	FinalizeSuccess(context.Context, ValidationEvaluationSuccessRequest) error
}
type validationExecutionFailureFinalizer interface {
	FinalizeFailure(context.Context, ValidationEvaluationFailureRequest) (string, error)
}

type validationEvaluationJobReference struct{ experimentID, evaluationID string }
type ManagedValidationEvaluationHandler struct {
	pipeline validationExecutionPipeline
	start    validationExecutionStarter
	success  validationExecutionSuccessFinalizer
	failure  validationExecutionFailureFinalizer
	now      func() time.Time
	mu       sync.Mutex
	started  map[string]ValidationEvaluationStart
}

func NewManagedValidationEvaluationHandler(pipeline validationExecutionPipeline, start validationExecutionStarter, success validationExecutionSuccessFinalizer, failure validationExecutionFailureFinalizer) (*ManagedValidationEvaluationHandler, error) {
	if pipeline == nil || start == nil || success == nil || failure == nil {
		return nil, errors.New("validation pipeline and all lifecycle services are required")
	}
	return &ManagedValidationEvaluationHandler{pipeline: pipeline, start: start, success: success, failure: failure, now: func() time.Time { return time.Now().UTC() }, started: make(map[string]ValidationEvaluationStart)}, nil
}
func NewPostgresManagedValidationEvaluationHandler(pool *pgxpool.Pool, pipeline validationExecutionPipeline) (*ManagedValidationEvaluationHandler, error) {
	if pool == nil {
		return nil, errors.New("PostgreSQL pool is required")
	}
	if pipeline == nil {
		return nil, errors.New("M13 execution pipeline is required")
	}
	start, err := NewValidationEvaluationStartService(pool)
	if err != nil {
		return nil, fmt.Errorf("initialize validation evaluation starter: %w", err)
	}
	finalizer, err := NewValidationEvaluationFinalizationService(pool)
	if err != nil {
		return nil, fmt.Errorf("initialize validation evaluation finalizer: %w", err)
	}
	return NewManagedValidationEvaluationHandler(pipeline, start, finalizer, finalizer)
}
func (h *ManagedValidationEvaluationHandler) Start(ctx context.Context, job jobs.Job, workerID string) error {
	if h == nil || h.start == nil {
		return errors.New("validation evaluation handler is not initialized")
	}
	ref, err := parseValidationEvaluationJob(job)
	if err != nil {
		return permanentTrialJobError("INVALID_VALIDATION_EVALUATION_JOB", err)
	}
	if strings.TrimSpace(workerID) == "" {
		return permanentTrialJobError("INVALID_WORKER_ID", errors.New("worker ID is required"))
	}
	started, err := h.start.Start(ctx, ValidationEvaluationStartRequest{ExperimentID: ref.experimentID, EvaluationID: ref.evaluationID, JobID: job.ID, WorkerID: workerID, QueueAttempt: job.Attempts, StartedAt: h.timestamp()})
	if err != nil {
		return fmt.Errorf("start validation evaluation under active queue lease: %w", err)
	}
	if started.ExperimentID != ref.experimentID || started.EvaluationID != ref.evaluationID || started.JobID != job.ID || started.BacktestRunID == "" || started.QueueAttempt != job.Attempts {
		return permanentTrialJobError("INVALID_VALIDATION_START_RESULT", errors.New("validation start returned mismatched or incomplete identity"))
	}
	h.mu.Lock()
	h.started[job.ID] = started
	h.mu.Unlock()
	return nil
}
func (h *ManagedValidationEvaluationHandler) Execute(ctx context.Context, job jobs.Job) (any, error) {
	if h == nil || h.pipeline == nil {
		return nil, errors.New("validation evaluation handler is not initialized")
	}
	ref, err := parseValidationEvaluationJob(job)
	if err != nil {
		return nil, permanentTrialJobError("INVALID_VALIDATION_EVALUATION_JOB", err)
	}
	started, ok := h.getStarted(job.ID)
	if !ok {
		return nil, permanentTrialJobError("VALIDATION_EVALUATION_NOT_STARTED", errors.New("evaluation must be started under the current lease before execution"))
	}
	if started.ExperimentID != ref.experimentID || started.EvaluationID != ref.evaluationID {
		return nil, permanentTrialJobError("VALIDATION_START_BINDING_MISMATCH", errors.New("started evaluation differs from queue payload"))
	}
	output, err := h.pipeline.Execute(ctx, started.BacktestRunID)
	if err != nil {
		return nil, classifyTrialExecutionError(err)
	}
	return output, nil
}
func (h *ManagedValidationEvaluationHandler) FinalizeSuccess(ctx context.Context, job jobs.Job, workerID string, value any) error {
	if h == nil || h.success == nil {
		return errors.New("validation evaluation finalizer is not initialized")
	}
	ref, err := parseValidationEvaluationJob(job)
	if err != nil {
		return permanentTrialJobError("INVALID_VALIDATION_EVALUATION_JOB", err)
	}
	started, ok := h.getStarted(job.ID)
	if !ok {
		return permanentTrialJobError("VALIDATION_EVALUATION_NOT_STARTED", errors.New("validation start binding is missing"))
	}
	if started.ExperimentID != ref.experimentID || started.EvaluationID != ref.evaluationID {
		return permanentTrialJobError("VALIDATION_START_BINDING_MISMATCH", errors.New("started evaluation differs from queue payload"))
	}
	output, ok := value.(appBacktest.ExecutionOutput)
	if !ok {
		return permanentTrialJobError("INVALID_VALIDATION_EVALUATION_OUTPUT", fmt.Errorf("expected ExecutionOutput, received %T", value))
	}
	if output.Simulation.RunID != started.BacktestRunID {
		return permanentTrialJobError("VALIDATION_OUTPUT_RUN_MISMATCH", errors.New("M13 result run ID differs from persisted evaluation run"))
	}
	if strings.TrimSpace(workerID) == "" {
		return permanentTrialJobError("INVALID_WORKER_ID", errors.New("worker ID is required"))
	}
	if err := h.success.FinalizeSuccess(ctx, ValidationEvaluationSuccessRequest{ExperimentID: ref.experimentID, EvaluationID: ref.evaluationID, JobID: job.ID, BacktestRunID: started.BacktestRunID, WorkerID: workerID, QueueAttempt: job.Attempts, FinishedAt: h.timestamp(), Simulation: output.Simulation, Metrics: output.Metrics}); err != nil {
		return fmt.Errorf("atomically finalize validation evaluation success: %w", err)
	}
	h.deleteStarted(job.ID)
	return nil
}
func (h *ManagedValidationEvaluationHandler) FinalizeFailure(ctx context.Context, job jobs.Job, workerID string, failure jobs.JobError, retryDelay time.Duration) (string, error) {
	if h == nil || h.failure == nil {
		return "", errors.New("validation evaluation finalizer is not initialized")
	}
	ref, err := parseValidationEvaluationJob(job)
	if err != nil {
		return "", permanentTrialJobError("INVALID_VALIDATION_EVALUATION_JOB", err)
	}
	started, ok := h.getStarted(job.ID)
	if !ok {
		return "", errors.New("validation evaluation start binding is missing")
	}
	if started.ExperimentID != ref.experimentID || started.EvaluationID != ref.evaluationID {
		return "", permanentTrialJobError("VALIDATION_START_BINDING_MISMATCH", errors.New("started evaluation differs from queue payload"))
	}
	if strings.TrimSpace(workerID) == "" || strings.TrimSpace(failure.Code) == "" || strings.TrimSpace(failure.Message) == "" {
		return "", errors.New("worker ID and structured validation failure are required")
	}
	status, err := h.failure.FinalizeFailure(ctx, ValidationEvaluationFailureRequest{ExperimentID: ref.experimentID, EvaluationID: ref.evaluationID, JobID: job.ID, BacktestRunID: started.BacktestRunID, WorkerID: workerID, QueueAttempt: job.Attempts, OccurredAt: h.timestamp(), Failure: failure, RetryDelay: retryDelay})
	if err != nil {
		return "", fmt.Errorf("atomically finalize validation evaluation failure: %w", err)
	}
	h.deleteStarted(job.ID)
	return status, nil
}
func (h *ManagedValidationEvaluationHandler) FinalizeCancellation(ctx context.Context, job jobs.Job, workerID string) error {
	status, err := h.FinalizeFailure(ctx, job, workerID, jobs.JobError{Code: "VALIDATION_EVALUATION_CANCELLED", Message: "validation evaluation cancellation was requested", Retryable: false}, 0)
	if err != nil {
		return err
	}
	if status != "cancelled" {
		return fmt.Errorf("validation evaluation cancellation returned queue status %q, want cancelled", status)
	}
	return nil
}
func (h *ManagedValidationEvaluationHandler) getStarted(jobID string) (ValidationEvaluationStart, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	v, ok := h.started[jobID]
	return v, ok
}
func (h *ManagedValidationEvaluationHandler) deleteStarted(jobID string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(h.started, jobID)
}
func (h *ManagedValidationEvaluationHandler) timestamp() time.Time {
	if h != nil && h.now != nil {
		return h.now().UTC()
	}
	return time.Now().UTC()
}

func parseValidationEvaluationJob(job jobs.Job) (validationEvaluationJobReference, error) {
	if job.JobType != ValidationEvaluationExecuteJobType {
		return validationEvaluationJobReference{}, fmt.Errorf("unexpected job type %q", job.JobType)
	}
	if job.SchemaVersion != ValidationEvaluationExecuteJobSchema {
		return validationEvaluationJobReference{}, fmt.Errorf("unsupported validation queue schema %q", job.SchemaVersion)
	}
	if strings.TrimSpace(job.ID) == "" || len(job.Payload) != 3 {
		return validationEvaluationJobReference{}, errors.New("validation queue envelope must contain exactly three reference fields")
	}
	experimentID, ok := job.Payload["experiment_id"].(string)
	if !ok || strings.TrimSpace(experimentID) == "" || strings.TrimSpace(experimentID) != experimentID {
		return validationEvaluationJobReference{}, errors.New("experiment_id must be a canonical string")
	}
	evaluationID, ok := job.Payload["evaluation_id"].(string)
	if !ok || strings.TrimSpace(evaluationID) != evaluationID || !strings.HasPrefix(evaluationID, "evaluation_") {
		return validationEvaluationJobReference{}, errors.New("evaluation_id must be a canonical persisted reference")
	}
	version, ok := validationIntegerPayload(job.Payload["manifest_schema_version"])
	if !ok || version != domainExperiment.ValidationEvaluationSchemaVersion {
		return validationEvaluationJobReference{}, errors.New("unsupported validation manifest schema version")
	}
	if job.CorrelationID != experimentID {
		return validationEvaluationJobReference{}, errors.New("queue correlation ID differs from experiment reference")
	}
	return validationEvaluationJobReference{experimentID: experimentID, evaluationID: evaluationID}, nil
}

func validationIntegerPayload(value any) (int, bool) {
	switch number := value.(type) {
	case int:
		return number, true
	case int32:
		return int(number), true
	case int64:
		return int(number), int64(int(number)) == number
	case float64:
		converted := int(number)
		return converted, float64(converted) == number
	default:
		return 0, false
	}
}
