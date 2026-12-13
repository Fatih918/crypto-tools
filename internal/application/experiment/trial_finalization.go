package experiment

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	domainBacktest "github.com/Fatih918/crypto-tools/internal/backtest"
	"github.com/Fatih918/crypto-tools/internal/jobs"
	"github.com/Fatih918/crypto-tools/internal/platform/database"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var ErrInvalidTrialFinalization = errors.New("invalid experiment trial finalization")

type TrialSuccessFinalizationRequest struct {
	ExperimentID  string
	TrialID       string
	Ordinal       int
	Attempt       int
	BacktestRunID string
	JobID         string
	WorkerID      string
	FinishedAt    time.Time
	Simulation    domainBacktest.PortfolioSimulationResult
	Metrics       domainBacktest.PerformanceMetrics
}

type TrialFailureFinalizationRequest struct {
	ExperimentID  string
	TrialID       string
	Ordinal       int
	Attempt       int
	BacktestRunID string
	JobID         string
	WorkerID      string
	OccurredAt    time.Time
	Failure       jobs.JobError
	RetryDelay    time.Duration
}

type trialResultWriter interface {
	StoreInTx(context.Context, pgx.Tx, domainBacktest.PortfolioSimulationResult, domainBacktest.PerformanceMetrics) error
}

type trialResultFingerprintReader interface {
	ResultFingerprintInTx(context.Context, pgx.Tx, string) (string, error)
}

type trialRunFinalizer interface {
	AppendStatusInTx(context.Context, pgx.Tx, string, domainBacktest.BacktestRunStatus, time.Time) error
}

type trialLifecycleRepository interface {
	LockRunningTrialInTx(context.Context, pgx.Tx, string, string, int, int, string) error
	AppendTerminalEventInTx(context.Context, pgx.Tx, string, int, string, string, time.Time, string, string) error
}

type trialQueueFinalizer interface {
	AssertLeaseInTx(context.Context, pgx.Tx, string, string) error
	CompleteInTx(context.Context, pgx.Tx, string, string, map[string]any) error
	FailInTx(context.Context, pgx.Tx, string, string, jobs.JobError, time.Duration) (string, error)
}

// TrialFinalizationService binds experiment accounting to the existing M13
// result/run lifecycle and durable queue. Every terminal transition is atomic.
type TrialFinalizationService struct {
	beginner interface {
		Begin(context.Context) (pgx.Tx, error)
	}
	results trialResultWriter
	digests trialResultFingerprintReader
	runs    trialRunFinalizer
	trials  trialLifecycleRepository
	queue   trialQueueFinalizer
}

func NewTrialFinalizationService(pool *pgxpool.Pool) (*TrialFinalizationService, error) {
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
	experiments, err := database.NewExperimentRepository(pool)
	if err != nil {
		return nil, fmt.Errorf("initialize experiment repository: %w", err)
	}
	queue, err := jobs.NewRepository(pool)
	if err != nil {
		return nil, fmt.Errorf("initialize compute queue repository: %w", err)
	}
	return NewTrialFinalizationServiceWithRepositories(pool, results, results, runs, experiments, queue)
}

func NewTrialFinalizationServiceWithRepositories(
	beginner interface {
		Begin(context.Context) (pgx.Tx, error)
	},
	results trialResultWriter,
	digests trialResultFingerprintReader,
	runs trialRunFinalizer,
	trials trialLifecycleRepository,
	queue trialQueueFinalizer,
) (*TrialFinalizationService, error) {
	if beginner == nil || results == nil || digests == nil || runs == nil || trials == nil || queue == nil {
		return nil, errors.New("transaction manager and all trial finalization repositories are required")
	}
	return &TrialFinalizationService{
		beginner: beginner, results: results, digests: digests,
		runs: runs, trials: trials, queue: queue,
	}, nil
}

// FinalizeSuccess stores the M13 result, binds its persisted digest to the
// trial, succeeds the M13 run, and completes the queue under one active lease.
func (s *TrialFinalizationService) FinalizeSuccess(ctx context.Context, request TrialSuccessFinalizationRequest) error {
	if s == nil || s.beginner == nil || s.results == nil || s.digests == nil ||
		s.runs == nil || s.trials == nil || s.queue == nil {
		return errors.New("experiment trial finalization service is not initialized")
	}
	if err := validateTrialFinalizationIdentity(
		request.ExperimentID, request.TrialID, request.Ordinal, request.Attempt,
		request.BacktestRunID, request.JobID, request.WorkerID, request.FinishedAt,
	); err != nil {
		return err
	}
	if request.Simulation.RunID != request.BacktestRunID {
		return fmt.Errorf("%w: M13 simulation run ID does not match trial binding", ErrInvalidTrialFinalization)
	}

	tx, err := s.beginner.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin successful trial finalization: %w", err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()

	// Global lock order: queue lease -> experiment trial -> M13 run.
	if err := s.queue.AssertLeaseInTx(ctx, tx, request.JobID, request.WorkerID); err != nil {
		return fmt.Errorf("verify trial queue lease: %w", err)
	}
	if err := s.trials.LockRunningTrialInTx(ctx, tx, request.ExperimentID, request.TrialID,
		request.Ordinal, request.Attempt, request.BacktestRunID); err != nil {
		return fmt.Errorf("lock exact running trial attempt: %w", err)
	}
	if err := s.results.StoreInTx(ctx, tx, request.Simulation, request.Metrics); err != nil {
		return fmt.Errorf("persist M13 trial result: %w", err)
	}
	fingerprint, err := s.digests.ResultFingerprintInTx(ctx, tx, request.BacktestRunID)
	if err != nil {
		return fmt.Errorf("read persisted M13 result fingerprint: %w", err)
	}
	if err := s.runs.AppendStatusInTx(ctx, tx, request.BacktestRunID, domainBacktest.BacktestRunSucceeded, request.FinishedAt); err != nil {
		return fmt.Errorf("succeed M13 run: %w", err)
	}
	if err := s.trials.AppendTerminalEventInTx(ctx, tx, request.TrialID, request.Attempt,
		request.BacktestRunID, "succeeded", request.FinishedAt, "", fingerprint); err != nil {
		return fmt.Errorf("append successful trial event: %w", err)
	}
	if err := s.queue.CompleteInTx(ctx, tx, request.JobID, request.WorkerID, map[string]any{
		"experiment_id":      request.ExperimentID,
		"trial_id":           request.TrialID,
		"run_id":             request.BacktestRunID,
		"status":             "succeeded",
		"result_fingerprint": fingerprint,
	}); err != nil {
		return fmt.Errorf("complete successful trial queue job: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit successful trial finalization: %w", err)
	}
	return nil
}

// FinalizeFailure requeues retryable attempts without terminating the trial.
// Exhausted/permanent failures and requested cancellations atomically terminate
// the M13 run and trial together with the queue job.
func (s *TrialFinalizationService) FinalizeFailure(ctx context.Context, request TrialFailureFinalizationRequest) (string, error) {
	if s == nil || s.beginner == nil || s.runs == nil || s.trials == nil || s.queue == nil {
		return "", errors.New("experiment trial finalization service is not initialized")
	}
	if err := validateTrialFinalizationIdentity(
		request.ExperimentID, request.TrialID, request.Ordinal, request.Attempt,
		request.BacktestRunID, request.JobID, request.WorkerID, request.OccurredAt,
	); err != nil {
		return "", err
	}
	if strings.TrimSpace(request.Failure.Code) == "" || strings.TrimSpace(request.Failure.Message) == "" || request.RetryDelay < 0 {
		return "", fmt.Errorf("%w: structured failure and non-negative retry delay are required", ErrInvalidTrialFinalization)
	}

	tx, err := s.beginner.Begin(ctx)
	if err != nil {
		return "", fmt.Errorf("begin failed trial finalization: %w", err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()

	// FailInTx locks the queue row first. Subsequent trial/run locks preserve
	// queue -> trial -> run ordering. A persisted cancellation wins in the queue.
	nextStatus, err := s.queue.FailInTx(ctx, tx, request.JobID, request.WorkerID, request.Failure, request.RetryDelay)
	if err != nil {
		return "", fmt.Errorf("transition trial queue job after failure: %w", err)
	}
	// Validate the exact running trial/run binding even when the queue will be
	// requeued. This prevents a stale or malformed job from changing queue state.
	if err := s.trials.LockRunningTrialInTx(ctx, tx, request.ExperimentID, request.TrialID,
		request.Ordinal, request.Attempt, request.BacktestRunID); err != nil {
		return "", fmt.Errorf("lock expected running trial attempt: %w", err)
	}
	switch nextStatus {
	case "queued":
		// Same trial attempt and M13 run remain running; the next lease resumes it.
	case "failed", "cancelled":
		runStatus := domainBacktest.BacktestRunFailed
		eventType := "failed"
		errorCode := request.Failure.Code
		if nextStatus == "cancelled" {
			runStatus = domainBacktest.BacktestRunCancelled
			eventType = "cancelled"
			errorCode = ""
		}
		if err := s.runs.AppendStatusInTx(ctx, tx, request.BacktestRunID, runStatus, request.OccurredAt); err != nil {
			return "", fmt.Errorf("append terminal M13 run status: %w", err)
		}
		if err := s.trials.AppendTerminalEventInTx(ctx, tx, request.TrialID, request.Attempt,
			request.BacktestRunID, eventType, request.OccurredAt, errorCode, ""); err != nil {
			return "", fmt.Errorf("append terminal experiment trial event: %w", err)
		}
	default:
		return "", fmt.Errorf("%w: unexpected queue status %q", ErrInvalidTrialFinalization, nextStatus)
	}
	if err := tx.Commit(ctx); err != nil {
		return "", fmt.Errorf("commit failed trial finalization: %w", err)
	}
	return nextStatus, nil
}

func validateTrialFinalizationIdentity(
	experimentID, trialID string,
	ordinal, attempt int,
	runID, jobID, workerID string,
	occurredAt time.Time,
) error {
	if strings.TrimSpace(experimentID) == "" || strings.TrimSpace(trialID) != trialID || trialID == "" ||
		ordinal < 0 || attempt <= 0 || strings.TrimSpace(runID) != runID || runID == "" ||
		strings.TrimSpace(jobID) == "" || strings.TrimSpace(workerID) == "" ||
		occurredAt.IsZero() || occurredAt.Location() != time.UTC {
		return fmt.Errorf("%w: canonical IDs, non-negative ordinal, positive attempt and explicit UTC timestamp are required", ErrInvalidTrialFinalization)
	}
	return nil
}
