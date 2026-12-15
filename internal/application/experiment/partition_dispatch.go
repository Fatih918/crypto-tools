package experiment

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"time"

	domain "github.com/Fatih918/crypto-tools/internal/experiment"
	"github.com/Fatih918/crypto-tools/internal/jobs"
	"github.com/Fatih918/crypto-tools/internal/platform/database"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const partitionJobIdempotencyNS = "experiment:partition:"

var ErrInvalidPartitionDispatch = errors.New("invalid experiment partition dispatch")

type partitionPlanLoader interface {
	GetInTx(context.Context, pgx.Tx, string) (domain.Plan, error)
}

type partitionExecutionPersister interface {
	StoreInTx(context.Context, pgx.Tx, string, domain.PartitionExecution, domain.LeakageSafeSplit, time.Time) (bool, error)
}

type partitionJobEnqueuer interface {
	EnqueueInTx(context.Context, pgx.Tx, jobs.EnqueueRequest) (jobs.Job, error)
}

type PartitionDispatchRequest struct {
	ExperimentID string
	Split        domain.LeakageSafeSplit
	CreatedAt    time.Time
	Priority     int16
	MaxAttempts  int
}

type PartitionDispatch struct {
	ExperimentID string
	Executions   []domain.PartitionExecution
	Jobs         []jobs.Job
	Created      int
}

type PartitionDispatchService struct {
	beginner interface {
		Begin(context.Context) (pgx.Tx, error)
	}
	plans      partitionPlanLoader
	executions partitionExecutionPersister
	queue      partitionJobEnqueuer
}

func NewPartitionDispatchService(pool *pgxpool.Pool, maxPendingJobs int64) (*PartitionDispatchService, error) {
	if pool == nil {
		return nil, errors.New("PostgreSQL pool is required")
	}
	plans, err := database.NewExperimentRepository(pool)
	if err != nil {
		return nil, fmt.Errorf("initialize experiment repository: %w", err)
	}
	executions, err := database.NewExperimentPartitionExecutionRepository(pool)
	if err != nil {
		return nil, fmt.Errorf("initialize partition execution repository: %w", err)
	}
	queue, err := jobs.NewRepositoryWithConfig(pool, jobs.RepositoryConfig{MaxPendingJobs: maxPendingJobs})
	if err != nil {
		return nil, fmt.Errorf("initialize compute queue repository: %w", err)
	}
	return NewPartitionDispatchServiceWithRepositories(pool, plans, executions, queue)
}

func NewPartitionDispatchServiceWithRepositories(
	beginner interface {
		Begin(context.Context) (pgx.Tx, error)
	},
	plans partitionPlanLoader,
	executions partitionExecutionPersister,
	queue partitionJobEnqueuer,
) (*PartitionDispatchService, error) {
	if beginner == nil || plans == nil || executions == nil || queue == nil {
		return nil, errors.New("transaction manager, plan loader, execution repository and queue are required")
	}
	return &PartitionDispatchService{beginner: beginner, plans: plans, executions: executions, queue: queue}, nil
}

// DispatchAll atomically persists and enqueues exactly one train and one
// validation execution for every immutable trial. It never creates a test job.
func (s *PartitionDispatchService) DispatchAll(ctx context.Context, request PartitionDispatchRequest) (PartitionDispatch, error) {
	if s == nil || s.beginner == nil || s.plans == nil || s.executions == nil || s.queue == nil {
		return PartitionDispatch{}, errors.New("partition dispatch service is not initialized")
	}
	if err := validatePartitionDispatchRequest(request); err != nil {
		return PartitionDispatch{}, err
	}
	if request.MaxAttempts == 0 {
		request.MaxAttempts = 3
	}

	tx, err := s.beginner.Begin(ctx)
	if err != nil {
		return PartitionDispatch{}, fmt.Errorf("begin partition queue admission: %w", err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()

	plan, err := s.plans.GetInTx(ctx, tx, request.ExperimentID)
	if err != nil {
		return PartitionDispatch{}, fmt.Errorf("load persisted immutable experiment plan: %w", err)
	}
	if plan.TrialCount <= 0 || plan.TrialCount != len(plan.Trials) || plan.TrialCount > domain.HardMaxTrials {
		return PartitionDispatch{}, fmt.Errorf("%w: persisted plan trial count is invalid", ErrInvalidPartitionDispatch)
	}

	result := PartitionDispatch{
		ExperimentID: request.ExperimentID,
		Executions:   make([]domain.PartitionExecution, 0, plan.TrialCount*2),
		Jobs:         make([]jobs.Job, 0, plan.TrialCount*2),
	}
	for _, trial := range plan.Trials {
		if trial.ID == "" || trial.Ordinal < 0 {
			return PartitionDispatch{}, fmt.Errorf("%w: persisted trial identity is invalid", ErrInvalidPartitionDispatch)
		}
		for _, partition := range []domain.PartitionName{domain.PartitionTrain, domain.PartitionValidation} {
			execution, _, err := domain.BuildPartitionExecution(plan, trial.ID, request.Split, partition)
			if err != nil {
				return PartitionDispatch{}, fmt.Errorf("build %s execution for trial %s: %w", partition, trial.ID, err)
			}
			created, err := s.executions.StoreInTx(ctx, tx, request.ExperimentID, execution, request.Split, request.CreatedAt)
			if err != nil {
				return PartitionDispatch{}, fmt.Errorf("persist %s execution for trial %s: %w", partition, trial.ID, err)
			}
			if created {
				result.Created++
			}
			job, err := s.queue.EnqueueInTx(ctx, tx, jobs.EnqueueRequest{
				JobType: PartitionExecuteJobType, SchemaVersion: PartitionExecuteJobSchema,
				Payload: map[string]any{
					"experiment_id":          request.ExperimentID,
					"partition_execution_id": execution.ID,
				},
				CorrelationID:  request.ExperimentID,
				IdempotencyKey: partitionJobIdempotencyNS + request.ExperimentID + ":" + execution.ID,
				Priority:       request.Priority, MaxAttempts: request.MaxAttempts, AvailableAt: request.CreatedAt,
			})
			if err != nil {
				return PartitionDispatch{}, fmt.Errorf("enqueue %s execution for trial %s: %w", partition, trial.ID, err)
			}
			if !validPartitionQueueBinding(job, request.ExperimentID, execution.ID) {
				return PartitionDispatch{}, fmt.Errorf("%w: idempotent queue job conflicts with immutable partition reference", ErrInvalidPartitionDispatch)
			}
			result.Executions = append(result.Executions, execution)
			result.Jobs = append(result.Jobs, job)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return PartitionDispatch{}, fmt.Errorf("commit atomic partition execution and queue admission: %w", err)
	}
	return result, nil
}

func validPartitionQueueBinding(job jobs.Job, experimentID, executionID string) bool {
	ref, err := ParsePartitionJob(job)
	if err != nil {
		return false
	}
	return ref.ExperimentID == experimentID && ref.PartitionExecutionID == executionID &&
		job.CorrelationID == experimentID && reflect.DeepEqual(job.Payload, map[string]any{
		"experiment_id":          experimentID,
		"partition_execution_id": executionID,
	})
}

func validatePartitionDispatchRequest(request PartitionDispatchRequest) error {
	if strings.TrimSpace(request.ExperimentID) != request.ExperimentID || request.ExperimentID == "" ||
		request.CreatedAt.IsZero() || request.CreatedAt.Location() != time.UTC {
		return fmt.Errorf("%w: canonical experiment ID and explicit UTC creation time are required", ErrInvalidPartitionDispatch)
	}
	if request.MaxAttempts < 0 || request.MaxAttempts > 100 {
		return fmt.Errorf("%w: max attempts must be between zero (default) and 100", ErrInvalidPartitionDispatch)
	}
	return nil
}
