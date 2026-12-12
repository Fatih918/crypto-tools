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

var (
	ErrBacktestCancellationNotFound = errors.New("backtest run or queue job not found")
	ErrBacktestCancellationConflict = errors.New("backtest run is already terminal")
	ErrInvalidBacktestCancellation = errors.New("invalid backtest cancellation")
)

type CancellationResult struct {
	RunID string
	State string
}

type backtestCancellationRequester interface {
	RequestBacktestCancellationInTx(context.Context, pgx.Tx, string, string) (string, bool, error)
}

type queuedRunCancellationWriter interface {
	AppendQueuedCancellationInTx(context.Context, pgx.Tx, string, time.Time) error
}

// CancellationService commits queue cancellation and the corresponding queued
// run lifecycle event together. Running jobs receive only a durable cooperative
// request; the worker remains responsible for acknowledging cancellation.
type CancellationService struct {
	beginner interface {
		Begin(context.Context) (pgx.Tx, error)
	}
	runs queuedRunCancellationWriter
	jobs backtestCancellationRequester
}

func NewCancellationService(pool *pgxpool.Pool) (*CancellationService, error) {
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
	return NewCancellationServiceWithRepositories(pool, runRepository, jobRepository)
}

func NewCancellationServiceWithRepositories(
	beginner interface {
		Begin(context.Context) (pgx.Tx, error)
	},
	runs queuedRunCancellationWriter,
	jobQueue backtestCancellationRequester,
) (*CancellationService, error) {
	if beginner == nil || runs == nil || jobQueue == nil {
		return nil, errors.New("transaction manager and cancellation repositories are required")
	}
	return &CancellationService{beginner: beginner, runs: runs, jobs: jobQueue}, nil
}

// Cancel requests cancellation for the unique queue job correlated to runID.
// Queued jobs become terminal immediately. Running jobs remain running until
// their worker observes the request and commits cooperative cancellation.
func (s *CancellationService) Cancel(ctx context.Context, runID string, occurredAt time.Time) (CancellationResult, error) {
	if s == nil || s.beginner == nil || s.runs == nil || s.jobs == nil {
		return CancellationResult{}, errors.New("backtest cancellation service is not initialized")
	}
	if strings.TrimSpace(runID) == "" || strings.TrimSpace(runID) != runID ||
		occurredAt.IsZero() || occurredAt.Location() != time.UTC {
		return CancellationResult{}, fmt.Errorf("%w: canonical run ID and explicit UTC timestamp are required", ErrInvalidBacktestCancellation)
	}

	tx, err := s.beginner.Begin(ctx)
	if err != nil {
		return CancellationResult{}, fmt.Errorf("begin backtest cancellation: %w", err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()

	// Always lock the queue row before the run row. Worker start and terminal
	// finalizers use the same lock order, preventing queue/run deadlocks.
	queueStatus, changed, err := s.jobs.RequestBacktestCancellationInTx(
		ctx, tx, BacktestExecuteJobType, runID,
	)
	if err != nil {
		if errors.Is(err, jobs.ErrNotFound) {
			return CancellationResult{}, ErrBacktestCancellationNotFound
		}
		return CancellationResult{}, fmt.Errorf("request backtest queue cancellation: %w", err)
	}

	result := CancellationResult{RunID: runID}
	switch queueStatus {
	case "cancelled":
		if changed {
			if err := s.runs.AppendQueuedCancellationInTx(ctx, tx, runID, occurredAt); err != nil {
				return CancellationResult{}, fmt.Errorf("append queued run cancellation: %w", err)
			}
		}
		result.State = "cancelled"
	case "running":
		result.State = "cancellation_requested"
	case "succeeded", "failed":
		return CancellationResult{}, ErrBacktestCancellationConflict
	default:
		return CancellationResult{}, fmt.Errorf("%w: unsupported queue state %q", ErrInvalidBacktestCancellation, queueStatus)
	}

	if err := tx.Commit(ctx); err != nil {
		return CancellationResult{}, fmt.Errorf("commit backtest cancellation: %w", err)
	}
	return result, nil
}

var _ = domain.BacktestRunCancelled
