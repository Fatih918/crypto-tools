package experiment

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	domainBacktest "github.com/Fatih918/crypto-tools/internal/backtest"
	domainExperiment "github.com/Fatih918/crypto-tools/internal/experiment"
	"github.com/Fatih918/crypto-tools/internal/jobs"
	"github.com/Fatih918/crypto-tools/internal/platform/database"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

var (
	ErrInvalidValidationExecution = errors.New("invalid validation evaluation execution")
	ErrValidationFinalTestClaimed = errors.New("experiment final-test evaluation has already been claimed")
)

type ValidationEvaluationStartRequest struct {
	ExperimentID string
	EvaluationID string
	JobID        string
	WorkerID     string
	QueueAttempt int
	StartedAt    time.Time
}
type ValidationEvaluationStart struct {
	ExperimentID      string
	EvaluationID      string
	JobID             string
	BacktestRunID     string
	InputFingerprint  string
	QueueAttempt      int
	ReusedExistingRun bool
}
type ValidationEvaluationStartService struct {
	pool      *pgxpool.Pool
	manifests interface {
		GetManifest(context.Context, string, string) (domainExperiment.ValidationEvaluationManifest, error)
	}
	runs interface {
		CreateInTx(context.Context, pgx.Tx, domainBacktest.BacktestRunManifest) error
		EnsureRunningInTx(context.Context, pgx.Tx, string, time.Time) error
		AssertInputFingerprintInTx(context.Context, pgx.Tx, string, string) error
	}
	queue interface {
		AssertLeaseInTx(context.Context, pgx.Tx, string, string) error
	}
}

func NewValidationEvaluationStartService(pool *pgxpool.Pool) (*ValidationEvaluationStartService, error) {
	if pool == nil {
		return nil, errors.New("PostgreSQL pool is required")
	}
	manifests, err := database.NewExperimentValidationRepository(pool)
	if err != nil {
		return nil, fmt.Errorf("initialize validation manifest repository: %w", err)
	}
	runs, err := database.NewBacktestRunRepository(pool)
	if err != nil {
		return nil, fmt.Errorf("initialize M13 run repository: %w", err)
	}
	queue, err := jobs.NewRepository(pool)
	if err != nil {
		return nil, fmt.Errorf("initialize compute queue repository: %w", err)
	}
	return &ValidationEvaluationStartService{pool: pool, manifests: manifests, runs: runs, queue: queue}, nil
}

// Start re-resolves the immutable manifest for every lease. A unique binding
// makes a reclaimed lease reuse its original M13 run.
func (s *ValidationEvaluationStartService) Start(ctx context.Context, req ValidationEvaluationStartRequest) (ValidationEvaluationStart, error) {
	if s == nil || s.pool == nil || s.manifests == nil || s.runs == nil || s.queue == nil {
		return ValidationEvaluationStart{}, errors.New("validation evaluation start service is not initialized")
	}
	if strings.TrimSpace(req.ExperimentID) == "" || strings.TrimSpace(req.EvaluationID) != req.EvaluationID || !strings.HasPrefix(req.EvaluationID, "evaluation_") || strings.TrimSpace(req.JobID) == "" || strings.TrimSpace(req.WorkerID) == "" || req.QueueAttempt < 1 || req.QueueAttempt > 100 || req.StartedAt.IsZero() || req.StartedAt.Location() != time.UTC {
		return ValidationEvaluationStart{}, fmt.Errorf("%w: canonical references, positive queue attempt and UTC timestamp are required", ErrInvalidValidationExecution)
	}
	manifest, err := s.manifests.GetManifest(ctx, req.ExperimentID, req.EvaluationID)
	if err != nil {
		return ValidationEvaluationStart{}, fmt.Errorf("integrity-resolve persisted validation manifest: %w", err)
	}
	if err := validateM13ValidationInput(manifest); err != nil {
		return ValidationEvaluationStart{}, fmt.Errorf("%w: persisted manifest input: %v", ErrInvalidValidationExecution, err)
	}
	fingerprint, err := domainBacktest.FingerprintBacktestInput(manifest.Input)
	if err != nil || fingerprint != manifest.InputFingerprint {
		return ValidationEvaluationStart{}, fmt.Errorf("%w: derived M13 input fingerprint mismatch", ErrInvalidValidationExecution)
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return ValidationEvaluationStart{}, fmt.Errorf("begin validation evaluation start: %w", err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	if err := s.queue.AssertLeaseInTx(ctx, tx, req.JobID, req.WorkerID); err != nil {
		return ValidationEvaluationStart{}, fmt.Errorf("verify active validation queue lease: %w", err)
	}
	proposed, err := newTrialRunID()
	if err != nil {
		return ValidationEvaluationStart{}, fmt.Errorf("generate validation M13 run ID: %w", err)
	}
	var runID string
	err = tx.QueryRow(ctx, "INSERT INTO cip.experiment_validation_evaluation_runs (experiment_id,evaluation_id,job_id,run_id,evaluation_role,input_fingerprint,created_at) VALUES ($1,$2,$3,$4,$5,$6,$7) ON CONFLICT (experiment_id,evaluation_id) DO NOTHING RETURNING run_id::text", req.ExperimentID, req.EvaluationID, req.JobID, proposed, string(manifest.Role), fingerprint, req.StartedAt).Scan(&runID)
	created := err == nil
	if errors.Is(err, pgx.ErrNoRows) {
		var oldJob, oldFingerprint, oldRole string
		if readErr := tx.QueryRow(ctx, "SELECT job_id::text,run_id::text,input_fingerprint,evaluation_role FROM cip.experiment_validation_evaluation_runs WHERE experiment_id=$1 AND evaluation_id=$2 FOR UPDATE", req.ExperimentID, req.EvaluationID).Scan(&oldJob, &runID, &oldFingerprint, &oldRole); readErr != nil {
			return ValidationEvaluationStart{}, fmt.Errorf("read existing validation run binding: %w", readErr)
		}
		if oldJob != req.JobID || oldFingerprint != fingerprint || oldRole != string(manifest.Role) {
			return ValidationEvaluationStart{}, fmt.Errorf("%w: persisted evaluation is bound to a different job or input", ErrInvalidValidationExecution)
		}
	} else if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" && pgErr.ConstraintName == "experiment_validation_final_test_once" {
			return ValidationEvaluationStart{}, fmt.Errorf("%w: only one final-test run is allowed per experiment", ErrValidationFinalTestClaimed)
		}
		return ValidationEvaluationStart{}, fmt.Errorf("persist immutable evaluation-to-run binding: %w", err)
	}
	if created {
		run := domainBacktest.BacktestRunManifest{SchemaVersion: domainBacktest.BacktestRunManifestSchemaVersion, RunID: runID, Input: manifest.Input, InputFingerprint: fingerprint, Status: domainBacktest.BacktestRunQueued, CreatedAt: req.StartedAt.UTC().Truncate(time.Microsecond), Warnings: []string{}, MissingData: []domainBacktest.BacktestMissingData{}}
		if err := s.runs.CreateInTx(ctx, tx, run); err != nil {
			return ValidationEvaluationStart{}, fmt.Errorf("create immutable M13 validation run: %w", err)
		}
	}
	if err := s.runs.AssertInputFingerprintInTx(ctx, tx, runID, fingerprint); err != nil {
		return ValidationEvaluationStart{}, fmt.Errorf("verify M13 run input binding: %w", err)
	}
	if err := s.runs.EnsureRunningInTx(ctx, tx, runID, req.StartedAt); err != nil {
		return ValidationEvaluationStart{}, fmt.Errorf("start M13 validation run: %w", err)
	}
	if _, err := tx.Exec(ctx, "INSERT INTO cip.experiment_validation_execution_events (experiment_id,evaluation_id,job_id,run_id,queue_attempt,event_type,occurred_at) VALUES ($1,$2,$3,$4,$5,'started',$6) ON CONFLICT DO NOTHING", req.ExperimentID, req.EvaluationID, req.JobID, runID, req.QueueAttempt, req.StartedAt); err != nil {
		return ValidationEvaluationStart{}, fmt.Errorf("append validation execution start event: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return ValidationEvaluationStart{}, fmt.Errorf("commit atomic validation evaluation start: %w", err)
	}
	return ValidationEvaluationStart{ExperimentID: req.ExperimentID, EvaluationID: req.EvaluationID, JobID: req.JobID, BacktestRunID: runID, InputFingerprint: fingerprint, QueueAttempt: req.QueueAttempt, ReusedExistingRun: !created}, nil
}

type ValidationEvaluationSuccessRequest struct {
	ExperimentID, EvaluationID, JobID, BacktestRunID, WorkerID string
	QueueAttempt                                               int
	FinishedAt                                                 time.Time
	Simulation                                                 domainBacktest.PortfolioSimulationResult
	Metrics                                                    domainBacktest.PerformanceMetrics
}
type ValidationEvaluationFailureRequest struct {
	ExperimentID, EvaluationID, JobID, BacktestRunID, WorkerID string
	QueueAttempt                                               int
	OccurredAt                                                 time.Time
	Failure                                                    jobs.JobError
	RetryDelay                                                 time.Duration
}
type ValidationEvaluationFinalizationService struct {
	pool    *pgxpool.Pool
	results interface {
		StoreInTx(context.Context, pgx.Tx, domainBacktest.PortfolioSimulationResult, domainBacktest.PerformanceMetrics) error
		ResultFingerprintInTx(context.Context, pgx.Tx, string) (string, error)
	}
	runs interface {
		AppendStatusInTx(context.Context, pgx.Tx, string, domainBacktest.BacktestRunStatus, time.Time) error
	}
	queue interface {
		AssertLeaseInTx(context.Context, pgx.Tx, string, string) error
		CompleteInTx(context.Context, pgx.Tx, string, string, map[string]any) error
		FailInTx(context.Context, pgx.Tx, string, string, jobs.JobError, time.Duration) (string, error)
	}
}

func NewValidationEvaluationFinalizationService(pool *pgxpool.Pool) (*ValidationEvaluationFinalizationService, error) {
	if pool == nil {
		return nil, errors.New("PostgreSQL pool is required")
	}
	results, err := database.NewBacktestResultRepository(pool)
	if err != nil {
		return nil, fmt.Errorf("initialize M13 result repository: %w", err)
	}
	runs, err := database.NewBacktestRunRepository(pool)
	if err != nil {
		return nil, fmt.Errorf("initialize M13 run repository: %w", err)
	}
	queue, err := jobs.NewRepository(pool)
	if err != nil {
		return nil, fmt.Errorf("initialize compute queue repository: %w", err)
	}
	return &ValidationEvaluationFinalizationService{pool: pool, results: results, runs: runs, queue: queue}, nil
}
func (s *ValidationEvaluationFinalizationService) FinalizeSuccess(ctx context.Context, req ValidationEvaluationSuccessRequest) error {
	if s == nil || s.pool == nil || s.results == nil || s.runs == nil || s.queue == nil {
		return errors.New("validation evaluation finalizer is not initialized")
	}
	if err := validateValidationFinalizationRequest(req.ExperimentID, req.EvaluationID, req.JobID, req.BacktestRunID, req.WorkerID, req.QueueAttempt, req.FinishedAt); err != nil {
		return err
	}
	if req.Simulation.RunID != req.BacktestRunID {
		return fmt.Errorf("%w: M13 output run ID differs from persisted evaluation binding", ErrInvalidValidationExecution)
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin validation evaluation success finalization: %w", err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	if err := s.queue.AssertLeaseInTx(ctx, tx, req.JobID, req.WorkerID); err != nil {
		return fmt.Errorf("verify validation queue lease: %w", err)
	}
	if err := lockValidationRunBinding(ctx, tx, req.ExperimentID, req.EvaluationID, req.JobID, req.BacktestRunID); err != nil {
		return err
	}
	if err := s.results.StoreInTx(ctx, tx, req.Simulation, req.Metrics); err != nil {
		return fmt.Errorf("persist M13 validation result: %w", err)
	}
	fingerprint, err := s.results.ResultFingerprintInTx(ctx, tx, req.BacktestRunID)
	if err != nil {
		return fmt.Errorf("read persisted M13 result fingerprint: %w", err)
	}
	if err := s.runs.AppendStatusInTx(ctx, tx, req.BacktestRunID, domainBacktest.BacktestRunSucceeded, req.FinishedAt); err != nil {
		return fmt.Errorf("succeed M13 validation run: %w", err)
	}
	if _, err := tx.Exec(ctx, "INSERT INTO cip.experiment_validation_execution_events (experiment_id,evaluation_id,job_id,run_id,queue_attempt,event_type,occurred_at) VALUES ($1,$2,$3,$4,$5,'succeeded',$6)", req.ExperimentID, req.EvaluationID, req.JobID, req.BacktestRunID, req.QueueAttempt, req.FinishedAt); err != nil {
		return fmt.Errorf("append validation success event: %w", err)
	}
	if err := s.queue.CompleteInTx(ctx, tx, req.JobID, req.WorkerID, map[string]any{"experiment_id": req.ExperimentID, "evaluation_id": req.EvaluationID, "run_id": req.BacktestRunID, "status": "succeeded", "result_fingerprint": fingerprint}); err != nil {
		return fmt.Errorf("complete validation evaluation queue job: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit validation evaluation success: %w", err)
	}
	return nil
}
func (s *ValidationEvaluationFinalizationService) FinalizeFailure(ctx context.Context, req ValidationEvaluationFailureRequest) (string, error) {
	if s == nil || s.pool == nil || s.runs == nil || s.queue == nil {
		return "", errors.New("validation evaluation finalizer is not initialized")
	}
	if err := validateValidationFinalizationRequest(req.ExperimentID, req.EvaluationID, req.JobID, req.BacktestRunID, req.WorkerID, req.QueueAttempt, req.OccurredAt); err != nil {
		return "", err
	}
	if strings.TrimSpace(req.Failure.Code) == "" || strings.TrimSpace(req.Failure.Message) == "" || req.RetryDelay < 0 {
		return "", fmt.Errorf("%w: structured failure and non-negative retry delay are required", ErrInvalidValidationExecution)
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return "", fmt.Errorf("begin validation evaluation failure finalization: %w", err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	next, err := s.queue.FailInTx(ctx, tx, req.JobID, req.WorkerID, req.Failure, req.RetryDelay)
	if err != nil {
		return "", fmt.Errorf("transition validation queue after execution failure: %w", err)
	}
	if err := lockValidationRunBinding(ctx, tx, req.ExperimentID, req.EvaluationID, req.JobID, req.BacktestRunID); err != nil {
		return "", err
	}
	eventType := "retry_scheduled"
	errorCode := req.Failure.Code
	switch next {
	case "queued":
	case "failed", "cancelled":
		status := domainBacktest.BacktestRunFailed
		eventType = "failed"
		if next == "cancelled" {
			status = domainBacktest.BacktestRunCancelled
			eventType = "cancelled"
			errorCode = ""
		}
		if err := s.runs.AppendStatusInTx(ctx, tx, req.BacktestRunID, status, req.OccurredAt); err != nil {
			return "", fmt.Errorf("append terminal M13 validation run status: %w", err)
		}
	default:
		return "", fmt.Errorf("%w: unexpected queue transition %q", ErrInvalidValidationExecution, next)
	}
	var eventErr error
	if eventType == "retry_scheduled" || eventType == "failed" {
		_, eventErr = tx.Exec(ctx, "INSERT INTO cip.experiment_validation_execution_events (experiment_id,evaluation_id,job_id,run_id,queue_attempt,event_type,error_code,occurred_at) VALUES ($1,$2,$3,$4,$5,$6,$7,$8)", req.ExperimentID, req.EvaluationID, req.JobID, req.BacktestRunID, req.QueueAttempt, eventType, errorCode, req.OccurredAt)
	} else {
		_, eventErr = tx.Exec(ctx, "INSERT INTO cip.experiment_validation_execution_events (experiment_id,evaluation_id,job_id,run_id,queue_attempt,event_type,occurred_at) VALUES ($1,$2,$3,$4,$5,$6,$7)", req.ExperimentID, req.EvaluationID, req.JobID, req.BacktestRunID, req.QueueAttempt, eventType, req.OccurredAt)
	}
	if eventErr != nil {
		return "", fmt.Errorf("append validation execution failure event: %w", eventErr)
	}
	if err := tx.Commit(ctx); err != nil {
		return "", fmt.Errorf("commit validation evaluation failure: %w", err)
	}
	return next, nil
}
func lockValidationRunBinding(ctx context.Context, tx pgx.Tx, experimentID, evaluationID, jobID, runID string) error {
	var persistedJob, persistedRun string
	err := tx.QueryRow(ctx, "SELECT job_id::text,run_id::text FROM cip.experiment_validation_evaluation_runs WHERE experiment_id=$1 AND evaluation_id=$2 FOR UPDATE", experimentID, evaluationID).Scan(&persistedJob, &persistedRun)
	if errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("%w: evaluation has no persisted M13 run binding", ErrInvalidValidationExecution)
	}
	if err != nil {
		return fmt.Errorf("lock validation M13 run binding: %w", err)
	}
	if persistedJob != jobID || persistedRun != runID {
		return fmt.Errorf("%w: queue job and M13 run differ from immutable binding", ErrInvalidValidationExecution)
	}
	return nil
}
func validateValidationFinalizationRequest(experimentID, evaluationID, jobID, runID, workerID string, attempt int, at time.Time) error {
	if strings.TrimSpace(experimentID) == "" || strings.TrimSpace(evaluationID) != evaluationID || !strings.HasPrefix(evaluationID, "evaluation_") || strings.TrimSpace(jobID) == "" || strings.TrimSpace(runID) == "" || strings.TrimSpace(workerID) == "" || attempt < 1 || attempt > 100 || at.IsZero() || at.Location() != time.UTC {
		return fmt.Errorf("%w: canonical IDs, positive queue attempt and UTC timestamp are required", ErrInvalidValidationExecution)
	}
	return nil
}
