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

var ErrInvalidWalkForwardWindowTestStart = errors.New("invalid walk-forward window test start")

type walkForwardStartPlanReader interface {
	GetInTx(context.Context, pgx.Tx, string) (domainExperiment.Plan, error)
}
type walkForwardStartScheduleReader interface {
	Get(context.Context, string, string) (domainExperiment.WalkForwardSchedule, error)
}
type walkForwardStartSelectionReader interface {
	Get(context.Context, string, string, string) (domainExperiment.WalkForwardWindowSelection, error)
}
type walkForwardStartExecutionReader interface {
	Get(context.Context, string, string, string) (domainExperiment.WalkForwardWindowTestExecution, error)
}
type walkForwardStartLifecycle interface {
	LatestEventInTx(context.Context, pgx.Tx, string) (domainExperiment.WalkForwardWindowTestExecutionEvent, error)
	AppendEventInTx(context.Context, pgx.Tx, string, string, string, domainExperiment.WalkForwardWindowTestExecutionEvent) error
}
type walkForwardStartRunWriter interface {
	CreateInTx(context.Context, pgx.Tx, domainBacktest.BacktestRunManifest) error
	EnsureRunningInTx(context.Context, pgx.Tx, string, time.Time) error
	AssertInputFingerprintInTx(context.Context, pgx.Tx, string, string) error
}
type walkForwardStartLeaseVerifier interface {
	AssertLeaseInTx(context.Context, pgx.Tx, string, string) error
}

type WalkForwardWindowTestStartRequest struct {
	ExperimentID        string
	ScheduleFingerprint string
	ExecutionID         string
	JobID               string
	WorkerID            string
	StartedAt           time.Time
}
type WalkForwardWindowTestStart struct {
	ExperimentID         string
	ScheduleFingerprint  string
	ExecutionID          string
	SelectionFingerprint string
	SelectedTrialID      string
	Attempt              int
	BacktestRunID        string
	InputFingerprint     string
	ReusedExistingRun    bool
}
type WalkForwardWindowTestStartService struct {
	beginner interface {
		Begin(context.Context) (pgx.Tx, error)
	}
	plans      walkForwardStartPlanReader
	schedules  walkForwardStartScheduleReader
	selections walkForwardStartSelectionReader
	executions walkForwardStartExecutionReader
	lifecycle  walkForwardStartLifecycle
	runs       walkForwardStartRunWriter
	queue      walkForwardStartLeaseVerifier
}

func NewWalkForwardWindowTestStartService(pool *pgxpool.Pool) (*WalkForwardWindowTestStartService, error) {
	if pool == nil {
		return nil, errors.New("PostgreSQL pool is required")
	}
	plans, err := database.NewExperimentRepository(pool)
	if err != nil {
		return nil, err
	}
	schedules, err := database.NewExperimentWalkForwardScheduleRepository(pool)
	if err != nil {
		return nil, err
	}
	selections, err := database.NewExperimentWalkForwardWindowSelectionRepository(pool)
	if err != nil {
		return nil, err
	}
	executions, err := database.NewExperimentWalkForwardWindowTestExecutionRepository(pool)
	if err != nil {
		return nil, err
	}
	runs, err := database.NewBacktestRunRepository(pool)
	if err != nil {
		return nil, err
	}
	queue, err := jobs.NewRepository(pool)
	if err != nil {
		return nil, err
	}
	return NewWalkForwardWindowTestStartServiceWithRepositories(pool, plans, schedules, selections, executions, executions, runs, queue)
}

func NewWalkForwardWindowTestStartServiceWithRepositories(
	beginner interface {
		Begin(context.Context) (pgx.Tx, error)
	},
	plans walkForwardStartPlanReader, schedules walkForwardStartScheduleReader,
	selections walkForwardStartSelectionReader, executions walkForwardStartExecutionReader,
	lifecycle walkForwardStartLifecycle, runs walkForwardStartRunWriter, queue walkForwardStartLeaseVerifier,
) (*WalkForwardWindowTestStartService, error) {
	if beginner == nil || plans == nil || schedules == nil || selections == nil || executions == nil || lifecycle == nil || runs == nil || queue == nil {
		return nil, errors.New("transaction manager and all walk-forward start dependencies are required")
	}
	return &WalkForwardWindowTestStartService{beginner: beginner, plans: plans, schedules: schedules, selections: selections, executions: executions, lifecycle: lifecycle, runs: runs, queue: queue}, nil
}

// Start reconstructs the immutable M13 test input under the active queue lease,
// then creates or safely reuses the M13 run and appends the running event.
func (s *WalkForwardWindowTestStartService) Start(ctx context.Context, request WalkForwardWindowTestStartRequest) (WalkForwardWindowTestStart, error) {
	if s == nil || s.beginner == nil || s.plans == nil || s.schedules == nil || s.selections == nil || s.executions == nil || s.lifecycle == nil || s.runs == nil || s.queue == nil {
		return WalkForwardWindowTestStart{}, errors.New("walk-forward window test start service is not initialized")
	}
	if strings.TrimSpace(request.ExperimentID) != request.ExperimentID || request.ExperimentID == "" ||
		!isLowercaseSHA256(request.ScheduleFingerprint) || strings.TrimSpace(request.ExecutionID) != request.ExecutionID || request.ExecutionID == "" ||
		strings.TrimSpace(request.JobID) == "" || strings.TrimSpace(request.WorkerID) == "" ||
		request.StartedAt.IsZero() || !isZeroOffsetUTC(request.StartedAt) {
		return WalkForwardWindowTestStart{}, fmt.Errorf("%w: canonical references and explicit UTC timestamp are required", ErrInvalidWalkForwardWindowTestStart)
	}
	request.StartedAt = request.StartedAt.UTC().Truncate(time.Microsecond)
	schedule, err := s.schedules.Get(ctx, request.ExperimentID, request.ScheduleFingerprint)
	if err != nil {
		return WalkForwardWindowTestStart{}, fmt.Errorf("integrity-read canonical walk-forward schedule: %w", err)
	}
	execution, err := s.executions.Get(ctx, request.ExperimentID, request.ScheduleFingerprint, request.ExecutionID)
	if err != nil {
		return WalkForwardWindowTestStart{}, fmt.Errorf("integrity-read immutable window test execution: %w", err)
	}
	selection, err := s.selections.Get(ctx, request.ExperimentID, request.ScheduleFingerprint, execution.WindowID)
	if err != nil {
		return WalkForwardWindowTestStart{}, fmt.Errorf("integrity-read exact window selection: %w", err)
	}
	if execution.SelectionFingerprint != selection.Fingerprint || execution.WindowID == "" {
		return WalkForwardWindowTestStart{}, fmt.Errorf("%w: execution does not bind exact persisted window selection", ErrInvalidWalkForwardWindowTestStart)
	}

	tx, err := s.beginner.Begin(ctx)
	if err != nil {
		return WalkForwardWindowTestStart{}, fmt.Errorf("begin atomic walk-forward window start: %w", err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	// Global lock order: queue lease -> immutable window execution -> M13 run.
	if err := s.queue.AssertLeaseInTx(ctx, tx, request.JobID, request.WorkerID); err != nil {
		return WalkForwardWindowTestStart{}, fmt.Errorf("verify walk-forward queue lease: %w", err)
	}
	plan, err := s.plans.GetInTx(ctx, tx, request.ExperimentID)
	if err != nil {
		return WalkForwardWindowTestStart{}, fmt.Errorf("load immutable experiment plan: %w", err)
	}
	expected, input, err := domainExperiment.BuildWalkForwardWindowTestExecution(request.ExperimentID, schedule, execution.WindowID, plan, selection)
	if err != nil {
		return WalkForwardWindowTestStart{}, fmt.Errorf("reconstruct canonical window test input: %w", err)
	}
	if !reflect.DeepEqual(expected, execution) {
		return WalkForwardWindowTestStart{}, fmt.Errorf("%w: persisted execution differs from canonical reconstruction", ErrInvalidWalkForwardWindowTestStart)
	}
	if err := domainBacktest.ValidateBacktestEngineVersion(input.EngineVersion); err != nil {
		return WalkForwardWindowTestStart{}, fmt.Errorf("validate M13 engine version: %w", err)
	}
	if err := domainBacktest.ValidateCarryMarketSupport(input.Scopes, input.Portfolio); err != nil {
		return WalkForwardWindowTestStart{}, fmt.Errorf("validate M13 carry support: %w", err)
	}
	inputFingerprint, err := domainBacktest.FingerprintBacktestInput(input)
	if err != nil {
		return WalkForwardWindowTestStart{}, fmt.Errorf("fingerprint window test M13 input: %w", err)
	}
	if inputFingerprint != execution.InputFingerprint {
		return WalkForwardWindowTestStart{}, fmt.Errorf("%w: M13 input fingerprint differs from immutable identity", ErrInvalidWalkForwardWindowTestStart)
	}

	latest, err := s.lifecycle.LatestEventInTx(ctx, tx, request.ExecutionID)
	if err != nil {
		return WalkForwardWindowTestStart{}, fmt.Errorf("read window execution lifecycle: %w", err)
	}
	proposedRunID, err := newTrialRunID()
	if err != nil {
		return WalkForwardWindowTestStart{}, fmt.Errorf("generate M13 run ID: %w", err)
	}
	decision, err := resolveWalkForwardWindowTestStart(latest, proposedRunID)
	if err != nil {
		return WalkForwardWindowTestStart{}, err
	}
	if decision.Created {
		manifest := domainBacktest.BacktestRunManifest{
			SchemaVersion: domainBacktest.BacktestRunManifestSchemaVersion,
			RunID:         decision.BacktestRunID, Input: input, InputFingerprint: inputFingerprint,
			Status: domainBacktest.BacktestRunQueued, CreatedAt: request.StartedAt,
			Warnings: []string{}, MissingData: []domainBacktest.BacktestMissingData{},
		}
		if err := s.runs.CreateInTx(ctx, tx, manifest); err != nil {
			return WalkForwardWindowTestStart{}, fmt.Errorf("persist M13 run manifest: %w", err)
		}
		if err := s.lifecycle.AppendEventInTx(ctx, tx, request.ExperimentID, request.ScheduleFingerprint, request.ExecutionID,
			domainExperiment.WalkForwardWindowTestExecutionEvent{AttemptNumber: decision.AttemptNumber, Type: "running", OccurredAt: request.StartedAt, BacktestRunID: decision.BacktestRunID}); err != nil {
			return WalkForwardWindowTestStart{}, fmt.Errorf("append running window execution event: %w", err)
		}
	}
	if err := s.runs.AssertInputFingerprintInTx(ctx, tx, decision.BacktestRunID, inputFingerprint); err != nil {
		return WalkForwardWindowTestStart{}, fmt.Errorf("verify bound M13 input: %w", err)
	}
	if err := s.runs.EnsureRunningInTx(ctx, tx, decision.BacktestRunID, request.StartedAt); err != nil {
		return WalkForwardWindowTestStart{}, fmt.Errorf("start M13 run: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return WalkForwardWindowTestStart{}, fmt.Errorf("commit walk-forward window start: %w", err)
	}
	return WalkForwardWindowTestStart{
		ExperimentID: request.ExperimentID, ScheduleFingerprint: request.ScheduleFingerprint, ExecutionID: execution.ID,
		SelectionFingerprint: execution.SelectionFingerprint, SelectedTrialID: execution.SelectedTrialID,
		Attempt: decision.AttemptNumber, BacktestRunID: decision.BacktestRunID,
		InputFingerprint: inputFingerprint, ReusedExistingRun: !decision.Created,
	}, nil
}

type walkForwardWindowStartDecision struct {
	BacktestRunID string
	AttemptNumber int
	Created       bool
}

func resolveWalkForwardWindowTestStart(latest domainExperiment.WalkForwardWindowTestExecutionEvent, proposedRunID string) (walkForwardWindowStartDecision, error) {
	if strings.TrimSpace(proposedRunID) != proposedRunID || proposedRunID == "" {
		return walkForwardWindowStartDecision{}, fmt.Errorf("%w: proposed M13 run ID required", ErrInvalidWalkForwardWindowTestStart)
	}
	switch latest.Type {
	case "queued":
		if latest.AttemptNumber != 0 || latest.BacktestRunID != "" {
			return walkForwardWindowStartDecision{}, fmt.Errorf("%w: invalid initial queued event", ErrInvalidWalkForwardWindowTestStart)
		}
		return walkForwardWindowStartDecision{BacktestRunID: proposedRunID, AttemptNumber: 1, Created: true}, nil
	case "failed":
		if latest.AttemptNumber <= 0 || latest.BacktestRunID == "" || latest.ErrorCode == "" || latest.BacktestRunID == proposedRunID || latest.AttemptNumber == int(^uint(0)>>1) {
			return walkForwardWindowStartDecision{}, fmt.Errorf("%w: invalid failed-attempt history", ErrInvalidWalkForwardWindowTestStart)
		}
		return walkForwardWindowStartDecision{BacktestRunID: proposedRunID, AttemptNumber: latest.AttemptNumber + 1, Created: true}, nil
	case "running":
		if latest.AttemptNumber <= 0 || latest.BacktestRunID == "" || latest.ErrorCode != "" || latest.ResultFingerprint != "" {
			return walkForwardWindowStartDecision{}, fmt.Errorf("%w: invalid running M13 binding", ErrInvalidWalkForwardWindowTestStart)
		}
		return walkForwardWindowStartDecision{BacktestRunID: latest.BacktestRunID, AttemptNumber: latest.AttemptNumber}, nil
	default:
		return walkForwardWindowStartDecision{}, fmt.Errorf("%w: execution in state %q cannot start", ErrInvalidWalkForwardWindowTestStart, latest.Type)
	}
}
