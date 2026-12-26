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
	"github.com/jackc/pgx/v5/pgxpool"
)

var ErrInvalidPartitionFinalization = errors.New("invalid experiment partition finalization")

type PartitionSuccessFinalizationRequest struct {
	ExperimentID  string
	ExecutionID   string
	Attempt       int
	BacktestRunID string
	JobID         string
	WorkerID      string
	FinishedAt    time.Time
	Simulation    domainBacktest.PortfolioSimulationResult
	Metrics       domainBacktest.PerformanceMetrics
}

type PartitionFailureFinalizationRequest struct {
	ExperimentID  string
	ExecutionID   string
	Attempt       int
	BacktestRunID string
	JobID         string
	WorkerID      string
	OccurredAt    time.Time
	Failure       jobs.JobError
	RetryDelay    time.Duration
}

type partitionResultWriter interface {
	StoreInTx(context.Context, pgx.Tx, domainBacktest.PortfolioSimulationResult, domainBacktest.PerformanceMetrics) error
}

type partitionResultFingerprintReader interface {
	ResultFingerprintInTx(context.Context, pgx.Tx, string) (string, error)
}

type partitionRunFinalizer interface {
	AppendStatusInTx(context.Context, pgx.Tx, string, domainBacktest.BacktestRunStatus, time.Time) error
}

type partitionLifecycleFinalizer interface {
	LockRunningInTx(context.Context, pgx.Tx, string, string, int, string) error
	AppendEventInTx(context.Context, pgx.Tx, string, string, domainExperiment.PartitionExecutionEvent) error
}

type partitionQueueFinalizer interface {
	AssertLeaseInTx(context.Context, pgx.Tx, string, string) error
	CompleteInTx(context.Context, pgx.Tx, string, string, map[string]any) error
	FailInTx(context.Context, pgx.Tx, string, string, jobs.JobError, time.Duration) (string, error)
}

// PartitionFinalizationService atomically binds partition, M13 run/result, and
// queue terminal state. Retryable queue failures retain the running partition
// attempt and M13 run so the next lease can resume the exact same execution.
type PartitionFinalizationService struct {
	beginner interface {
		Begin(context.Context) (pgx.Tx, error)
	}
	results partitionResultWriter
	digests partitionResultFingerprintReader
	runs    partitionRunFinalizer
	parts   partitionLifecycleFinalizer
	queue   partitionQueueFinalizer
}

func NewPartitionFinalizationService(pool *pgxpool.Pool) (*PartitionFinalizationService, error) {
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
	parts, err := database.NewExperimentPartitionExecutionRepository(pool)
	if err != nil {
		return nil, fmt.Errorf("initialize partition lifecycle repository: %w", err)
	}
	queue, err := jobs.NewRepository(pool)
	if err != nil {
		return nil, fmt.Errorf("initialize compute queue repository: %w", err)
	}
	return NewPartitionFinalizationServiceWithRepositories(pool, results, results, runs, parts, queue)
}

func NewPartitionFinalizationServiceWithRepositories(
	beginner interface {
		Begin(context.Context) (pgx.Tx, error)
	},
	results partitionResultWriter,
	digests partitionResultFingerprintReader,
	runs partitionRunFinalizer,
	parts partitionLifecycleFinalizer,
	queue partitionQueueFinalizer,
) (*PartitionFinalizationService, error) {
	if beginner == nil || results == nil || digests == nil || runs == nil || parts == nil || queue == nil {
		return nil, errors.New("transaction manager and all partition finalization repositories are required")
	}
	return &PartitionFinalizationService{
		beginner: beginner, results: results, digests: digests,
		runs: runs, parts: parts, queue: queue,
	}, nil
}

func (s *PartitionFinalizationService) FinalizeSuccess(ctx context.Context, request PartitionSuccessFinalizationRequest) error {
	if s == nil || s.beginner == nil || s.results == nil || s.digests == nil ||
		s.runs == nil || s.parts == nil || s.queue == nil {
		return errors.New("partition finalization service is not initialized")
	}
	if err := validatePartitionFinalizationIdentity(
		request.ExperimentID, request.ExecutionID, request.Attempt, request.BacktestRunID,
		request.JobID, request.WorkerID, request.FinishedAt,
	); err != nil {
		return err
	}
	if request.Simulation.RunID != request.BacktestRunID {
		return fmt.Errorf("%w: M13 simulation run ID does not match partition binding", ErrInvalidPartitionFinalization)
	}

	tx, err := s.beginner.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin successful partition finalization: %w", err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()

	// Global lock order: queue lease -> partition execution -> M13 run.
	if err := s.queue.AssertLeaseInTx(ctx, tx, request.JobID, request.WorkerID); err != nil {
		return fmt.Errorf("verify partition queue lease: %w", err)
	}
	if err := s.parts.LockRunningInTx(ctx, tx, request.ExperimentID, request.ExecutionID,
		request.Attempt, request.BacktestRunID); err != nil {
		return fmt.Errorf("lock exact running partition attempt: %w", err)
	}
	if err := s.results.StoreInTx(ctx, tx, request.Simulation, request.Metrics); err != nil {
		return fmt.Errorf("persist M13 partition result: %w", err)
	}
	fingerprint, err := s.digests.ResultFingerprintInTx(ctx, tx, request.BacktestRunID)
	if err != nil {
		return fmt.Errorf("read persisted M13 partition result fingerprint: %w", err)
	}
	if err := s.runs.AppendStatusInTx(ctx, tx, request.BacktestRunID,
		domainBacktest.BacktestRunSucceeded, request.FinishedAt); err != nil {
		return fmt.Errorf("succeed M13 partition run: %w", err)
	}
	if err := s.parts.AppendEventInTx(ctx, tx, request.ExperimentID, request.ExecutionID,
		domainExperiment.PartitionExecutionEvent{
			AttemptNumber: request.Attempt, Type: "succeeded", OccurredAt: request.FinishedAt,
			BacktestRunID: request.BacktestRunID, ResultFingerprint: fingerprint,
		}); err != nil {
		return fmt.Errorf("append successful partition event: %w", err)
	}
	// Durable outbox insertion is part of the same commit as the successful
	// partition/M13 lifecycle. Evidence generation runs asynchronously and can
	// be retried without reopening or mutating the completed partition.
	if _, err := tx.Exec(ctx, `INSERT INTO cip.experiment_partition_evidence_assembly_outbox
		(experiment_id, partition_execution_id, status, available_at, created_at)
		VALUES ($1, $2, 'pending', $3, $3)
		ON CONFLICT (experiment_id, partition_execution_id) DO NOTHING`,
		request.ExperimentID, request.ExecutionID, request.FinishedAt); err != nil {
		return fmt.Errorf("enqueue durable partition evidence assembly: %w", err)
	}
	if err := s.queue.CompleteInTx(ctx, tx, request.JobID, request.WorkerID, map[string]any{
		"experiment_id": request.ExperimentID, "partition_execution_id": request.ExecutionID,
		"run_id": request.BacktestRunID, "status": "succeeded", "result_fingerprint": fingerprint,
	}); err != nil {
		return fmt.Errorf("complete successful partition queue job: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit successful partition finalization: %w", err)
	}
	return nil
}

// FinalizeFailure leaves the partition and M13 run running when the queue
// schedules another attempt. Exhausted/permanent failures and cancellations
// append matching terminal events to both ledgers in the same transaction.
func (s *PartitionFinalizationService) FinalizeFailure(ctx context.Context, request PartitionFailureFinalizationRequest) (string, error) {
	if s == nil || s.beginner == nil || s.runs == nil || s.parts == nil || s.queue == nil {
		return "", errors.New("partition finalization service is not initialized")
	}
	if err := validatePartitionFinalizationIdentity(
		request.ExperimentID, request.ExecutionID, request.Attempt, request.BacktestRunID,
		request.JobID, request.WorkerID, request.OccurredAt,
	); err != nil {
		return "", err
	}
	if strings.TrimSpace(request.Failure.Code) == "" || strings.TrimSpace(request.Failure.Message) == "" || request.RetryDelay < 0 {
		return "", fmt.Errorf("%w: structured failure and non-negative retry delay are required", ErrInvalidPartitionFinalization)
	}

	tx, err := s.beginner.Begin(ctx)
	if err != nil {
		return "", fmt.Errorf("begin failed partition finalization: %w", err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()

	// FailInTx locks the queue row first. Partition and M13 locks follow.
	nextStatus, err := s.queue.FailInTx(ctx, tx, request.JobID, request.WorkerID,
		request.Failure, request.RetryDelay)
	if err != nil {
		return "", fmt.Errorf("transition partition queue job after failure: %w", err)
	}
	if err := s.parts.LockRunningInTx(ctx, tx, request.ExperimentID, request.ExecutionID,
		request.Attempt, request.BacktestRunID); err != nil {
		return "", fmt.Errorf("lock expected running partition attempt: %w", err)
	}
	switch nextStatus {
	case "queued":
		// The next queue lease resumes the same partition attempt and M13 run.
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
			return "", fmt.Errorf("append terminal M13 partition run status: %w", err)
		}
		if err := s.parts.AppendEventInTx(ctx, tx, request.ExperimentID, request.ExecutionID,
			domainExperiment.PartitionExecutionEvent{
				AttemptNumber: request.Attempt, Type: eventType, OccurredAt: request.OccurredAt,
				BacktestRunID: request.BacktestRunID, ErrorCode: errorCode,
			}); err != nil {
			return "", fmt.Errorf("append terminal partition event: %w", err)
		}
	default:
		return "", fmt.Errorf("%w: unexpected queue status %q", ErrInvalidPartitionFinalization, nextStatus)
	}
	if err := tx.Commit(ctx); err != nil {
		return "", fmt.Errorf("commit failed partition finalization: %w", err)
	}
	return nextStatus, nil
}

func validatePartitionFinalizationIdentity(
	experimentID, executionID string,
	attempt int,
	runID, jobID, workerID string,
	occurredAt time.Time,
) error {
	if strings.TrimSpace(experimentID) != experimentID || experimentID == "" ||
		strings.TrimSpace(executionID) != executionID || executionID == "" ||
		attempt <= 0 || strings.TrimSpace(runID) != runID || runID == "" ||
		strings.TrimSpace(jobID) == "" || strings.TrimSpace(workerID) == "" ||
		occurredAt.IsZero() || occurredAt.Location() != time.UTC {
		return fmt.Errorf("%w: canonical IDs, positive attempt and explicit UTC timestamp are required", ErrInvalidPartitionFinalization)
	}
	return nil
}
