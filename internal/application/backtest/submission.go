package backtest

import (
	"context"
	"errors"
	"fmt"
	"strings"

	domain "github.com/Fatih918/crypto-tools/internal/backtest"
	"github.com/Fatih918/crypto-tools/internal/jobs"
	"github.com/Fatih918/crypto-tools/internal/platform/database"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	BacktestExecuteJobType       = "backtest.execute"
	BacktestExecuteJobSchema     = "cip.backtest.execute.v1"
	BacktestExecuteIdempotencyNS = "backtest:"
)

var ErrInvalidSubmission = errors.New("invalid backtest submission")

type Submission struct {
	RunID    string
	JobID    string
	Status   domain.BacktestRunStatus
	JobState string
}

type SubmissionRequest struct {
	Manifest      domain.BacktestRunManifest
	CorrelationID string
	Priority      int16
	MaxAttempts   int
}

type runCreator interface {
	CreateInTx(context.Context, pgx.Tx, domain.BacktestRunManifest) error
}

type jobEnqueuer interface {
	EnqueueInTx(context.Context, pgx.Tx, jobs.EnqueueRequest) (jobs.Job, error)
}

type SubmissionService struct {
	beginner interface {
		Begin(context.Context) (pgx.Tx, error)
	}
	runs runCreator
	jobs jobEnqueuer
}

func NewSubmissionService(pool *pgxpool.Pool, maxPendingJobs int64) (*SubmissionService, error) {
	if pool == nil {
		return nil, errors.New("PostgreSQL pool is required")
	}
	runRepository, err := database.NewBacktestRunRepository(pool)
	if err != nil {
		return nil, fmt.Errorf("initialize backtest run repository: %w", err)
	}
	jobRepository, err := jobs.NewRepositoryWithConfig(pool, jobs.RepositoryConfig{MaxPendingJobs: maxPendingJobs})
	if err != nil {
		return nil, fmt.Errorf("initialize compute job repository: %w", err)
	}
	return NewSubmissionServiceWithRepositories(pool, runRepository, jobRepository)
}

func NewSubmissionServiceWithRepositories(
	beginner interface {
		Begin(context.Context) (pgx.Tx, error)
	},
	runs runCreator,
	jobQueue jobEnqueuer,
) (*SubmissionService, error) {
	if beginner == nil || runs == nil || jobQueue == nil {
		return nil, errors.New("transaction manager, run repository and job queue are required")
	}
	return &SubmissionService{beginner: beginner, runs: runs, jobs: jobQueue}, nil
}

// Submit creates the immutable run manifest and its queue job atomically.
// The job payload contains references only; market data is resolved by workers.
func (s *SubmissionService) Submit(ctx context.Context, request SubmissionRequest) (Submission, error) {
	if strings.TrimSpace(request.CorrelationID) == "" {
		return Submission{}, fmt.Errorf("%w: correlation ID is required", ErrInvalidSubmission)
	}
	manifest := request.Manifest
	if manifest.Status != domain.BacktestRunQueued || manifest.StartedAt != nil || manifest.FinishedAt != nil {
		return Submission{}, fmt.Errorf("%w: manifest must be a new queued run", ErrInvalidSubmission)
	}
	if err := manifest.Validate(); err != nil {
		return Submission{}, fmt.Errorf("%w: %v", ErrInvalidSubmission, err)
	}
	if err := domain.ValidateBacktestEngineVersion(manifest.Input.EngineVersion); err != nil {
		return Submission{}, fmt.Errorf("%w: %v", ErrInvalidSubmission, err)
	}
	if err := domain.ValidateCarryMarketSupport(manifest.Input.Scopes, manifest.Input.Portfolio); err != nil {
		return Submission{}, fmt.Errorf("%w: %v", ErrInvalidSubmission, err)
	}
	if strings.TrimSpace(manifest.RunID) != manifest.RunID {
		return Submission{}, fmt.Errorf("%w: canonical run ID is required", ErrInvalidSubmission)
	}
	if s == nil || s.beginner == nil || s.runs == nil || s.jobs == nil {
		return Submission{}, errors.New("backtest submission service is not initialized")
	}

	tx, err := s.beginner.Begin(ctx)
	if err != nil {
		return Submission{}, fmt.Errorf("begin backtest submission: %w", err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()

	if err := s.runs.CreateInTx(ctx, tx, manifest); err != nil {
		return Submission{}, fmt.Errorf("create backtest run: %w", err)
	}
	job, err := s.jobs.EnqueueInTx(ctx, tx, jobs.EnqueueRequest{
		JobType: BacktestExecuteJobType, SchemaVersion: BacktestExecuteJobSchema,
		Payload: map[string]any{
			"run_id":                  manifest.RunID,
			"manifest_schema_version": manifest.SchemaVersion,
		},
		CorrelationID:  request.CorrelationID,
		IdempotencyKey: BacktestExecuteIdempotencyNS + manifest.RunID,
		Priority:       request.Priority, MaxAttempts: request.MaxAttempts,
	})
	if err != nil {
		return Submission{}, fmt.Errorf("enqueue backtest execution: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return Submission{}, fmt.Errorf("commit backtest submission: %w", err)
	}
	return Submission{
		RunID: manifest.RunID, JobID: job.ID,
		Status: domain.BacktestRunQueued, JobState: job.Status,
	}, nil
}
