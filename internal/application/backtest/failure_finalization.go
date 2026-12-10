package backtest

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	domain "github.com/Fatih918/crypto-tools/internal/backtest"
	"github.com/Fatih918/crypto-tools/internal/jobs"
	"github.com/Fatih918/crypto-tools/internal/platform/database"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var ErrInvalidFailureFinalization = errors.New("invalid backtest failure finalization")

type FailureFinalizationRequest struct {
	RunID      string
	JobID      string
	WorkerID   string
	OccurredAt time.Time
	Failure    jobs.JobError
	RetryDelay time.Duration
}

type jobFailureWriter interface {
	FailInTx(context.Context, pgx.Tx, string, string, jobs.JobError, time.Duration) (string, error)
}

// FailureFinalizationService keeps the durable queue transition and terminal
// run lifecycle event in one transaction. Retryable failures keep the run
// non-terminal while the queue job is requeued.
type FailureFinalizationService struct {
	beginner interface {
		Begin(context.Context) (pgx.Tx, error)
	}
	runs runStatusWriter
	jobs jobFailureWriter
}

func NewFailureFinalizationService(pool *pgxpool.Pool) (*FailureFinalizationService, error) {
	if pool == nil {
		return nil, errors.New("PostgreSQL pool is required")
	}
	runRepository, err := databaseRunRepository(pool)
	if err != nil {
		return nil, err
	}
	jobRepository, err := jobs.NewRepository(pool)
	if err != nil {
		return nil, err
	}
	return NewFailureFinalizationServiceWithRepositories(pool, runRepository, jobRepository)
}

// databaseRunRepository is a small constructor seam to keep failure
// finalization dependent on the lifecycle contract rather than SQL details.
func databaseRunRepository(pool *pgxpool.Pool) (runStatusWriter, error) {
	repository, err := database.NewBacktestRunRepository(pool)
	if err != nil {
		return nil, fmt.Errorf("initialize backtest run repository: %w", err)
	}
	return repository, nil
}

func NewFailureFinalizationServiceWithRepositories(
	beginner interface {
		Begin(context.Context) (pgx.Tx, error)
	},
	runs runStatusWriter,
	jobQueue jobFailureWriter,
) (*FailureFinalizationService, error) {
	if beginner == nil || runs == nil || jobQueue == nil {
		return nil, errors.New("transaction manager and failure finalization repositories are required")
	}
	return &FailureFinalizationService{beginner: beginner, runs: runs, jobs: jobQueue}, nil
}

// Finalize records a retryable queue failure without terminating the run.
// Permanent failures and requested cancellations append the corresponding
// terminal run event before the transaction commits.
func (s *FailureFinalizationService) Finalize(ctx context.Context, request FailureFinalizationRequest) (string, error) {
	if s == nil || s.beginner == nil || s.runs == nil || s.jobs == nil {
		return "", errors.New("backtest failure finalization service is not initialized")
	}
	if strings.TrimSpace(request.RunID) == "" || strings.TrimSpace(request.RunID) != request.RunID ||
		strings.TrimSpace(request.JobID) == "" || strings.TrimSpace(request.WorkerID) == "" ||
		strings.TrimSpace(request.Failure.Code) == "" || strings.TrimSpace(request.Failure.Message) == "" ||
		request.RetryDelay < 0 || request.OccurredAt.IsZero() || request.OccurredAt.Location() != time.UTC {
		return "", fmt.Errorf("%w: canonical IDs, UTC timestamp and valid failure details are required", ErrInvalidFailureFinalization)
	}
	tx, err := s.beginner.Begin(ctx)
	if err != nil {
		return "", fmt.Errorf("begin backtest failure finalization: %w", err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()

	nextStatus, err := s.jobs.FailInTx(ctx, tx, request.JobID, request.WorkerID, request.Failure, request.RetryDelay)
	if err != nil {
		return "", fmt.Errorf("persist backtest queue failure: %w", err)
	}
	switch nextStatus {
	case "queued":
		// The queue will retry under a fresh lease. Keep the run lifecycle
		// running; the immutable manifest and prior event remain unchanged.
	case "failed":
		if err := s.runs.AppendStatusInTx(ctx, tx, request.RunID, domain.BacktestRunFailed, request.OccurredAt); err != nil {
			return "", fmt.Errorf("append failed run event: %w", err)
		}
	case "cancelled":
		if err := s.runs.AppendStatusInTx(ctx, tx, request.RunID, domain.BacktestRunCancelled, request.OccurredAt); err != nil {
			return "", fmt.Errorf("append cancelled run event: %w", err)
		}
	default:
		return "", fmt.Errorf("%w: unexpected queue status %q", ErrInvalidFailureFinalization, nextStatus)
	}
	if err := tx.Commit(ctx); err != nil {
		return "", fmt.Errorf("commit backtest failure finalization: %w", err)
	}
	return nextStatus, nil
}
