package experiment

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"time"

	domainBacktest "github.com/Fatih918/crypto-tools/internal/backtest"
	domainExperiment "github.com/Fatih918/crypto-tools/internal/experiment"
	"github.com/Fatih918/crypto-tools/internal/jobs"
	"github.com/Fatih918/crypto-tools/internal/platform/database"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var ErrInvalidPartitionStart = errors.New("invalid experiment partition start")

type partitionPlanReader interface {
	GetInTx(context.Context, pgx.Tx, string) (domainExperiment.Plan, error)
}

type partitionExecutionReader interface {
	GetInTx(context.Context, pgx.Tx, string, string) (domainExperiment.PartitionExecution, domainExperiment.LeakageSafeSplit, error)
}

type partitionLifecycleWriter interface {
	LatestEventInTx(context.Context, pgx.Tx, string, string) (domainExperiment.PartitionExecutionEvent, error)
	AppendEventInTx(context.Context, pgx.Tx, string, string, domainExperiment.PartitionExecutionEvent) error
}

type partitionRunWriter interface {
	CreateInTx(context.Context, pgx.Tx, domainBacktest.BacktestRunManifest) error
	EnsureRunningInTx(context.Context, pgx.Tx, string, time.Time) error
	AssertInputFingerprintInTx(context.Context, pgx.Tx, string, string) error
}

type partitionLeaseVerifier interface {
	AssertLeaseInTx(context.Context, pgx.Tx, string, string) error
}

type PartitionStartRequest struct {
	ExperimentID string
	ExecutionID  string
	JobID        string
	WorkerID     string
	StartedAt    time.Time
}

type PartitionStart struct {
	ExperimentID      string
	ExecutionID       string
	TrialID           string
	Partition         domainExperiment.PartitionName
	Attempt           int
	BacktestRunID     string
	InputFingerprint  string
	ReusedExistingRun bool
}

type PartitionStartService struct {
	beginner interface {
		Begin(context.Context) (pgx.Tx, error)
	}
	plans      partitionPlanReader
	executions partitionExecutionReader
	lifecycle  partitionLifecycleWriter
	runs       partitionRunWriter
	queue      partitionLeaseVerifier
}

func NewPartitionStartService(pool *pgxpool.Pool) (*PartitionStartService, error) {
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
	runs, err := database.NewBacktestRunRepository(pool)
	if err != nil {
		return nil, fmt.Errorf("initialize M13 run repository: %w", err)
	}
	queue, err := jobs.NewRepository(pool)
	if err != nil {
		return nil, fmt.Errorf("initialize compute queue repository: %w", err)
	}
	return NewPartitionStartServiceWithRepositories(pool, plans, executions, executions, runs, queue)
}

func NewPartitionStartServiceWithRepositories(
	beginner interface {
		Begin(context.Context) (pgx.Tx, error)
	},
	plans partitionPlanReader,
	executions partitionExecutionReader,
	lifecycle partitionLifecycleWriter,
	runs partitionRunWriter,
	queue partitionLeaseVerifier,
) (*PartitionStartService, error) {
	if beginner == nil || plans == nil || executions == nil || lifecycle == nil || runs == nil || queue == nil {
		return nil, errors.New("transaction manager and all partition-start repositories are required")
	}
	return &PartitionStartService{beginner: beginner, plans: plans, executions: executions,
		lifecycle: lifecycle, runs: runs, queue: queue}, nil
}

// Start verifies the active queue lease, reconstructs the exact partition-scoped
// M13 input from immutable plan/split records, and atomically binds one M13 run
// to the partition attempt. Retries reuse the currently running run; retries
// after a terminal failure create a new auditable attempt and run.
func (s *PartitionStartService) Start(ctx context.Context, request PartitionStartRequest) (PartitionStart, error) {
	if s == nil || s.beginner == nil || s.plans == nil || s.executions == nil ||
		s.lifecycle == nil || s.runs == nil || s.queue == nil {
		return PartitionStart{}, errors.New("partition start service is not initialized")
	}
	if strings.TrimSpace(request.ExperimentID) != request.ExperimentID || request.ExperimentID == "" ||
		strings.TrimSpace(request.ExecutionID) != request.ExecutionID || request.ExecutionID == "" ||
		strings.TrimSpace(request.JobID) == "" || strings.TrimSpace(request.WorkerID) == "" ||
		request.StartedAt.IsZero() || request.StartedAt.Location() != time.UTC {
		return PartitionStart{}, fmt.Errorf("%w: canonical IDs and explicit UTC start time are required", ErrInvalidPartitionStart)
	}

	tx, err := s.beginner.Begin(ctx)
	if err != nil {
		return PartitionStart{}, fmt.Errorf("begin partition start: %w", err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()

	// Preserve global lock order: queue lease -> partition execution -> M13 run.
	if err := s.queue.AssertLeaseInTx(ctx, tx, request.JobID, request.WorkerID); err != nil {
		return PartitionStart{}, fmt.Errorf("verify partition queue lease: %w", err)
	}
	plan, err := s.plans.GetInTx(ctx, tx, request.ExperimentID)
	if err != nil {
		return PartitionStart{}, fmt.Errorf("load immutable experiment plan: %w", err)
	}
	execution, split, err := s.executions.GetInTx(ctx, tx, request.ExperimentID, request.ExecutionID)
	if err != nil {
		return PartitionStart{}, fmt.Errorf("load immutable partition execution: %w", err)
	}
	expected, input, err := domainExperiment.BuildPartitionExecution(plan, execution.TrialID, split, execution.Partition)
	if err != nil {
		return PartitionStart{}, fmt.Errorf("reconstruct partition-scoped M13 input: %w", err)
	}
	if !reflect.DeepEqual(expected, execution) {
		return PartitionStart{}, fmt.Errorf("%w: persisted partition identity differs from reconstructed input", ErrInvalidPartitionStart)
	}
	if err := domainBacktest.ValidateBacktestEngineVersion(input.EngineVersion); err != nil {
		return PartitionStart{}, fmt.Errorf("validate M13 engine version: %w", err)
	}
	if err := domainBacktest.ValidateCarryMarketSupport(input.Scopes, input.Portfolio); err != nil {
		return PartitionStart{}, fmt.Errorf("validate M13 carry support: %w", err)
	}
	inputFingerprint, err := domainBacktest.FingerprintBacktestInput(input)
	if err != nil {
		return PartitionStart{}, fmt.Errorf("fingerprint partition M13 input: %w", err)
	}

	latest, err := s.lifecycle.LatestEventInTx(ctx, tx, request.ExperimentID, request.ExecutionID)
	if err != nil {
		return PartitionStart{}, fmt.Errorf("read partition lifecycle state: %w", err)
	}
	proposedRunID, err := newTrialRunID()
	if err != nil {
		return PartitionStart{}, fmt.Errorf("generate partition M13 run ID: %w", err)
	}
	decision, err := resolvePartitionStart(latest, proposedRunID)
	if err != nil {
		return PartitionStart{}, err
	}

	if decision.Created {
		manifest := domainBacktest.BacktestRunManifest{
			SchemaVersion: domainBacktest.BacktestRunManifestSchemaVersion,
			RunID:         decision.BacktestRunID, Input: input, InputFingerprint: inputFingerprint,
			Status: domainBacktest.BacktestRunQueued, CreatedAt: request.StartedAt,
			Warnings: []string{}, MissingData: []domainBacktest.BacktestMissingData{},
		}
		if err := s.runs.CreateInTx(ctx, tx, manifest); err != nil {
			return PartitionStart{}, fmt.Errorf("persist M13 partition run manifest: %w", err)
		}
		if err := s.lifecycle.AppendEventInTx(ctx, tx, request.ExperimentID, request.ExecutionID,
			domainExperiment.PartitionExecutionEvent{
				AttemptNumber: decision.AttemptNumber, Type: "running", OccurredAt: request.StartedAt,
				BacktestRunID: decision.BacktestRunID,
			}); err != nil {
			return PartitionStart{}, fmt.Errorf("append running partition event: %w", err)
		}
	}
	if err := s.runs.AssertInputFingerprintInTx(ctx, tx, decision.BacktestRunID, inputFingerprint); err != nil {
		return PartitionStart{}, fmt.Errorf("verify bound M13 partition input: %w", err)
	}
	if err := s.runs.EnsureRunningInTx(ctx, tx, decision.BacktestRunID, request.StartedAt); err != nil {
		return PartitionStart{}, fmt.Errorf("start M13 partition run: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return PartitionStart{}, fmt.Errorf("commit atomic partition start: %w", err)
	}
	return PartitionStart{
		ExperimentID: request.ExperimentID, ExecutionID: request.ExecutionID,
		TrialID: execution.TrialID, Partition: execution.Partition,
		Attempt: decision.AttemptNumber, BacktestRunID: decision.BacktestRunID,
		InputFingerprint: inputFingerprint, ReusedExistingRun: !decision.Created,
	}, nil
}

type partitionStartDecision struct {
	BacktestRunID string
	AttemptNumber int
	Created       bool
}

func resolvePartitionStart(latest domainExperiment.PartitionExecutionEvent, proposedRunID string) (partitionStartDecision, error) {
	if strings.TrimSpace(proposedRunID) != proposedRunID || proposedRunID == "" {
		return partitionStartDecision{}, fmt.Errorf("%w: proposed M13 run ID is required", ErrInvalidPartitionStart)
	}
	switch latest.Type {
	case "queued":
		if latest.AttemptNumber != 0 {
			return partitionStartDecision{}, fmt.Errorf("%w: queued partition has non-zero attempt history", ErrInvalidPartitionStart)
		}
		return partitionStartDecision{BacktestRunID: proposedRunID, AttemptNumber: 1, Created: true}, nil
	case "failed":
		return partitionStartDecision{BacktestRunID: proposedRunID, AttemptNumber: latest.AttemptNumber + 1, Created: true}, nil
	case "running":
		if latest.AttemptNumber <= 0 || strings.TrimSpace(latest.BacktestRunID) == "" {
			return partitionStartDecision{}, fmt.Errorf("%w: running partition has no bound M13 run", ErrInvalidPartitionStart)
		}
		return partitionStartDecision{BacktestRunID: latest.BacktestRunID, AttemptNumber: latest.AttemptNumber}, nil
	default:
		return partitionStartDecision{}, fmt.Errorf("%w: partition in state %q cannot start", ErrInvalidPartitionStart, latest.Type)
	}
}
