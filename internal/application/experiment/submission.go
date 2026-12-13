package experiment

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	domain "github.com/Fatih918/crypto-tools/internal/experiment"
	"github.com/Fatih918/crypto-tools/internal/jobs"
	"github.com/Fatih918/crypto-tools/internal/platform/database"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	TrialExecuteJobType   = "experiment.trial.execute"
	TrialExecuteJobSchema = "cip.experiment.trial.execute.v1"
	trialJobIdempotencyNS = "experiment:"
)

var ErrInvalidSubmission = errors.New("invalid experiment submission")

type transactionBeginner interface {
	Begin(context.Context) (pgx.Tx, error)
}

type experimentCreator interface {
	CreateIdempotentInTx(context.Context, pgx.Tx, string, string, domain.Plan, time.Time) (string, bool, error)
	GetInTx(context.Context, pgx.Tx, string) (domain.Plan, error)
}

type jobEnqueuer interface {
	EnqueueInTx(context.Context, pgx.Tx, jobs.EnqueueRequest) (jobs.Job, error)
}

type SubmissionRequest struct {
	ExperimentID   string
	IdempotencyKey string
	Plan           domain.Plan
	CreatedAt      time.Time
	Priority       int16
	MaxAttempts    int
}

type Submission struct {
	ExperimentID string
	Created      bool
	TrialJobs    []jobs.Job
}

type SubmissionService struct {
	beginner    transactionBeginner
	experiments experimentCreator
	jobs        jobEnqueuer
}

func NewSubmissionService(pool *pgxpool.Pool, maxPendingJobs int64) (*SubmissionService, error) {
	if pool == nil {
		return nil, errors.New("PostgreSQL pool is required")
	}
	experimentRepository, err := database.NewExperimentRepository(pool)
	if err != nil {
		return nil, fmt.Errorf("initialize experiment repository: %w", err)
	}
	jobRepository, err := jobs.NewRepositoryWithConfig(pool, jobs.RepositoryConfig{MaxPendingJobs: maxPendingJobs})
	if err != nil {
		return nil, fmt.Errorf("initialize compute job repository: %w", err)
	}
	return NewSubmissionServiceWithRepositories(pool, experimentRepository, jobRepository)
}

func NewSubmissionServiceWithRepositories(
	beginner transactionBeginner,
	experiments experimentCreator,
	jobQueue jobEnqueuer,
) (*SubmissionService, error) {
	if beginner == nil || experiments == nil || jobQueue == nil {
		return nil, errors.New("transaction manager, experiment repository and job queue are required")
	}
	return &SubmissionService{beginner: beginner, experiments: experiments, jobs: jobQueue}, nil
}

// Submit atomically persists the experiment, idempotency mapping, every trial,
// and one reference-only queue job per trial. It does not execute any backtest.
func (s *SubmissionService) Submit(ctx context.Context, request SubmissionRequest) (Submission, error) {
	if s == nil || s.beginner == nil || s.experiments == nil || s.jobs == nil {
		return Submission{}, errors.New("experiment submission service is not initialized")
	}
	if strings.TrimSpace(request.ExperimentID) == "" ||
		strings.TrimSpace(request.IdempotencyKey) == "" ||
		request.CreatedAt.IsZero() || request.CreatedAt.Location() != time.UTC {
		return Submission{}, fmt.Errorf("%w: experiment ID, idempotency key and explicit UTC creation time are required", ErrInvalidSubmission)
	}
	if request.Plan.TrialCount <= 0 || request.Plan.TrialCount != len(request.Plan.Trials) ||
		request.Plan.TrialCount > domain.HardMaxTrials {
		return Submission{}, fmt.Errorf("%w: plan trial count is invalid", ErrInvalidSubmission)
	}
	if err := request.Plan.Limits.Validate(); err != nil {
		return Submission{}, fmt.Errorf("%w: resource limits: %v", ErrInvalidSubmission, err)
	}

	tx, err := s.beginner.Begin(ctx)
	if err != nil {
		return Submission{}, fmt.Errorf("begin experiment submission: %w", err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()

	experimentID, created, err := s.experiments.CreateIdempotentInTx(
		ctx, tx, request.ExperimentID, request.IdempotencyKey, request.Plan, request.CreatedAt,
	)
	if err != nil {
		return Submission{}, fmt.Errorf("persist idempotent experiment: %w", err)
	}

	planToDispatch := request.Plan
	if !created {
		persistedPlan, err := s.experiments.GetInTx(ctx, tx, experimentID)
		if err != nil {
			return Submission{}, fmt.Errorf("load persisted experiment plan for idempotent dispatch: %w", err)
		}
		planToDispatch = persistedPlan
	}
	trialJobs := make([]jobs.Job, 0, len(planToDispatch.Trials))
	for _, trial := range planToDispatch.Trials {
		if trial.ID == "" || trial.Ordinal < 0 {
			return Submission{}, fmt.Errorf("%w: trial identity is invalid", ErrInvalidSubmission)
		}
		job, err := s.jobs.EnqueueInTx(ctx, tx, jobs.EnqueueRequest{
			JobType:       TrialExecuteJobType,
			SchemaVersion: TrialExecuteJobSchema,
			Payload: map[string]any{
				"experiment_id": experimentID,
				"trial_id":      trial.ID,
				"ordinal":       trial.Ordinal,
			},
			CorrelationID:  experimentID,
			IdempotencyKey: trialJobIdempotencyNS + experimentID + ":trial:" + trial.ID,
			Priority:       request.Priority,
			MaxAttempts:    request.MaxAttempts,
			AvailableAt:    request.CreatedAt,
		})
		if err != nil {
			return Submission{}, fmt.Errorf("enqueue experiment trial %d: %w", trial.Ordinal, err)
		}
		trialJobs = append(trialJobs, job)
	}

	if err := tx.Commit(ctx); err != nil {
		return Submission{}, fmt.Errorf("commit experiment and trial queue admission: %w", err)
	}
	return Submission{ExperimentID: experimentID, Created: created, TrialJobs: trialJobs}, nil
}
