package backtest

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Fatih918/crypto-tools/internal/jobs"
	"github.com/Fatih918/crypto-tools/internal/platform/database"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var ErrInvalidStartFinalization = errors.New("invalid backtest start finalization")

type StartFinalizationRequest struct {
	RunID     string
	JobID     string
	WorkerID  string
	StartedAt time.Time
}

type jobLeaseVerifier interface {
	AssertLeaseInTx(context.Context, pgx.Tx, string, string) error
}

type runStartWriter interface {
	EnsureRunningInTx(context.Context, pgx.Tx, string, time.Time) error
}

// StartFinalizationService ensures the run is running only when the
// corresponding queue job is still leased by the current worker. It is
// idempotent for retries that already have a running lifecycle event.
type StartFinalizationService struct {
	beginner interface {
		Begin(context.Context) (pgx.Tx, error)
	}
	runs runStartWriter
	jobs jobLeaseVerifier
}

func NewStartFinalizationService(pool *pgxpool.Pool) (*StartFinalizationService, error) {
	if pool == nil {
		return nil, errors.New("PostgreSQL pool is required")
	}
	runRepository, err := database.NewBacktestRunRepository(pool)
	if err != nil {
		return nil, fmt.Errorf("initialize backtest run repository: %w", err)
	}
	jobRepository, err := jobs.NewRepository(pool)
	if err != nil {
		return nil, fmt.Errorf("initialize compute job repository: %w", err)
	}
	return NewStartFinalizationServiceWithRepositories(pool, runRepository, jobRepository)
}

func NewStartFinalizationServiceWithRepositories(
	beginner interface {
		Begin(context.Context) (pgx.Tx, error)
	},
	runs runStartWriter,
	jobQueue jobLeaseVerifier,
) (*StartFinalizationService, error) {
	if beginner == nil || runs == nil || jobQueue == nil {
		return nil, errors.New("transaction manager, run repository and lease verifier are required")
	}
	return &StartFinalizationService{beginner: beginner, runs: runs, jobs: jobQueue}, nil
}

// Finalize appends the running event and validates the queue lease in one
// transaction. A lost lease causes the run transition to roll back.
func (s *StartFinalizationService) Finalize(ctx context.Context, request StartFinalizationRequest) error {
	if s == nil || s.beginner == nil || s.runs == nil || s.jobs == nil {
		return errors.New("backtest start finalization service is not initialized")
	}
	if strings.TrimSpace(request.RunID) == "" || strings.TrimSpace(request.RunID) != request.RunID ||
		strings.TrimSpace(request.JobID) == "" || strings.TrimSpace(request.WorkerID) == "" ||
		request.StartedAt.IsZero() || request.StartedAt.Location() != time.UTC {
		return fmt.Errorf("%w: canonical IDs and explicit UTC start timestamp are required", ErrInvalidStartFinalization)
	}

	tx, err := s.beginner.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin backtest start finalization: %w", err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()

	// Acquire the queue lease row before the run row. Success and failure
	// finalizers use the same queue -> run lock order.
	if err := s.jobs.AssertLeaseInTx(ctx, tx, request.JobID, request.WorkerID); err != nil {
		return fmt.Errorf("verify claimed backtest job lease: %w", err)
	}
	// A retry leaves an existing running event unchanged; a first attempt
	// appends it. Any failure rolls back within this transaction.
	if err := s.runs.EnsureRunningInTx(ctx, tx, request.RunID, request.StartedAt); err != nil {
		return fmt.Errorf("ensure running run state: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit backtest start finalization: %w", err)
	}
	return nil
}
