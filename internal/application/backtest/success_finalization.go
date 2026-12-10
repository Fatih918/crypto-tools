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

var ErrInvalidSuccessFinalization = errors.New("invalid backtest success finalization")

type SuccessFinalizationRequest struct {
	RunID      string
	JobID      string
	WorkerID   string
	FinishedAt time.Time
	Simulation domain.PortfolioSimulationResult
	Metrics    domain.PerformanceMetrics
}

type resultWriter interface {
	StoreInTx(context.Context, pgx.Tx, domain.PortfolioSimulationResult, domain.PerformanceMetrics) error
}

type runStatusWriter interface {
	AppendStatusInTx(context.Context, pgx.Tx, string, domain.BacktestRunStatus, time.Time) error
}

type jobSuccessWriter interface {
	AssertLeaseInTx(context.Context, pgx.Tx, string, string) error
	CompleteInTx(context.Context, pgx.Tx, string, string, map[string]any) error
}

// SuccessFinalizationService commits result rows, the succeeded run event, and
// queue completion under the same transaction and current worker lease.
type SuccessFinalizationService struct {
	beginner interface {
		Begin(context.Context) (pgx.Tx, error)
	}
	results resultWriter
	runs    runStatusWriter
	jobs    jobSuccessWriter
}

func NewSuccessFinalizationService(pool *pgxpool.Pool) (*SuccessFinalizationService, error) {
	if pool == nil {
		return nil, errors.New("PostgreSQL pool is required")
	}
	resultRepository, err := database.NewBacktestResultRepository(pool)
	if err != nil {
		return nil, fmt.Errorf("initialize backtest result repository: %w", err)
	}
	runRepository, err := database.NewBacktestRunRepository(pool)
	if err != nil {
		return nil, fmt.Errorf("initialize backtest run repository: %w", err)
	}
	jobRepository, err := jobs.NewRepository(pool)
	if err != nil {
		return nil, fmt.Errorf("initialize compute job repository: %w", err)
	}
	return NewSuccessFinalizationServiceWithRepositories(pool, resultRepository, runRepository, jobRepository)
}

func NewSuccessFinalizationServiceWithRepositories(
	beginner interface {
		Begin(context.Context) (pgx.Tx, error)
	},
	results resultWriter,
	runs runStatusWriter,
	jobQueue jobSuccessWriter,
) (*SuccessFinalizationService, error) {
	if beginner == nil || results == nil || runs == nil || jobQueue == nil {
		return nil, errors.New("transaction manager and finalization repositories are required")
	}
	return &SuccessFinalizationService{
		beginner: beginner, results: results, runs: runs, jobs: jobQueue,
	}, nil
}

// Finalize stores the immutable result before appending terminal lifecycle
// state, then completes the queue job. Any error rolls back all three writes.
func (s *SuccessFinalizationService) Finalize(ctx context.Context, request SuccessFinalizationRequest) error {
	if s == nil || s.beginner == nil || s.results == nil || s.runs == nil || s.jobs == nil {
		return errors.New("backtest success finalization service is not initialized")
	}
	if strings.TrimSpace(request.RunID) == "" || strings.TrimSpace(request.RunID) != request.RunID ||
		strings.TrimSpace(request.JobID) == "" || strings.TrimSpace(request.WorkerID) == "" ||
		request.Simulation.RunID != request.RunID {
		return fmt.Errorf("%w: canonical run, job, worker IDs and matching simulation are required", ErrInvalidSuccessFinalization)
	}
	if request.FinishedAt.IsZero() || request.FinishedAt.Location() != time.UTC {
		return fmt.Errorf("%w: finished timestamp must be explicit UTC", ErrInvalidSuccessFinalization)
	}

	tx, err := s.beginner.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin backtest success finalization: %w", err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()

	// Lock and validate the queue lease before locking the run/result rows.
	// All finalizers use queue -> run lock order to avoid retry/finalization
	// deadlocks between an expired worker and a newly claimed attempt.
	if err := s.jobs.AssertLeaseInTx(ctx, tx, request.JobID, request.WorkerID); err != nil {
		return fmt.Errorf("verify backtest queue lease: %w", err)
	}
	if err := s.results.StoreInTx(ctx, tx, request.Simulation, request.Metrics); err != nil {
		return fmt.Errorf("persist backtest result: %w", err)
	}
	if err := s.runs.AppendStatusInTx(ctx, tx, request.RunID, domain.BacktestRunSucceeded, request.FinishedAt); err != nil {
		return fmt.Errorf("append succeeded run event: %w", err)
	}
	if err := s.jobs.CompleteInTx(ctx, tx, request.JobID, request.WorkerID, map[string]any{
		"run_id": request.RunID, "status": string(domain.BacktestRunSucceeded),
	}); err != nil {
		return fmt.Errorf("complete backtest queue job: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit backtest success finalization: %w", err)
	}
	return nil
}
