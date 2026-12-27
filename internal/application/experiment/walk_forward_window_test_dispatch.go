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

const (
	WalkForwardWindowTestExecuteJobType   = "experiment.walk_forward.window_test.execute"
	WalkForwardWindowTestExecuteJobSchema = "cip.experiment.walk_forward.window_test.v1"
	walkForwardWindowTestJobNamespace     = "experiment:walk-forward-window-test:"
)

var ErrInvalidWalkForwardWindowTestDispatch = errors.New("invalid walk-forward window test dispatch")

type WalkForwardWindowTestJobReference struct {
	ExperimentID        string
	ScheduleFingerprint string
	ExecutionID         string
}

type WalkForwardWindowTestDispatchRequest struct {
	ExperimentID        string
	ScheduleFingerprint string
	CreatedAt           time.Time
	Priority            int16
	MaxAttempts         int
}

type WalkForwardWindowTestDispatchResult struct {
	ExperimentID        string
	ScheduleFingerprint string
	Executions          []domain.WalkForwardWindowTestExecution
	Jobs                []jobs.Job
}

type walkForwardDispatchScheduleReader interface {
	Get(context.Context, string, string) (domain.WalkForwardSchedule, error)
}
type walkForwardDispatchPlanReader interface {
	Get(context.Context, string) (domain.Plan, error)
}
type walkForwardDispatchSelectionReader interface {
	Get(context.Context, string, string, string) (domain.WalkForwardWindowSelection, error)
}
type walkForwardDispatchExecutionWriter interface {
	StoreInTx(context.Context, pgx.Tx, domain.WalkForwardWindowTestExecution, time.Time) (bool, error)
	LatestEventInTx(context.Context, pgx.Tx, string) (domain.WalkForwardWindowTestExecutionEvent, error)
	AppendEventInTx(context.Context, pgx.Tx, string, string, string, domain.WalkForwardWindowTestExecutionEvent) error
}
type walkForwardDispatchQueue interface {
	EnqueueInTx(context.Context, pgx.Tx, jobs.EnqueueRequest) (jobs.Job, error)
}

type WalkForwardWindowTestDispatchService struct {
	beginner interface {
		Begin(context.Context) (pgx.Tx, error)
	}
	schedules  walkForwardDispatchScheduleReader
	plans      walkForwardDispatchPlanReader
	selections walkForwardDispatchSelectionReader
	executions walkForwardDispatchExecutionWriter
	queue      walkForwardDispatchQueue
}

func NewWalkForwardWindowTestDispatchService(pool *pgxpool.Pool, maxPendingJobs int64) (*WalkForwardWindowTestDispatchService, error) {
	if pool == nil {
		return nil, errors.New("PostgreSQL pool is required")
	}
	schedules, err := database.NewExperimentWalkForwardScheduleRepository(pool)
	if err != nil {
		return nil, fmt.Errorf("initialize schedule repository: %w", err)
	}
	plans, err := database.NewExperimentRepository(pool)
	if err != nil {
		return nil, fmt.Errorf("initialize experiment repository: %w", err)
	}
	selections, err := database.NewExperimentWalkForwardWindowSelectionRepository(pool)
	if err != nil {
		return nil, fmt.Errorf("initialize window-selection repository: %w", err)
	}
	executions, err := database.NewExperimentWalkForwardWindowTestExecutionRepository(pool)
	if err != nil {
		return nil, fmt.Errorf("initialize window-execution repository: %w", err)
	}
	queue, err := jobs.NewRepositoryWithConfig(pool, jobs.RepositoryConfig{MaxPendingJobs: maxPendingJobs})
	if err != nil {
		return nil, fmt.Errorf("initialize compute queue repository: %w", err)
	}
	return NewWalkForwardWindowTestDispatchServiceWithRepositories(pool, schedules, plans, selections, executions, queue)
}

func NewWalkForwardWindowTestDispatchServiceWithRepositories(
	beginner interface {
		Begin(context.Context) (pgx.Tx, error)
	},
	schedules walkForwardDispatchScheduleReader,
	plans walkForwardDispatchPlanReader,
	selections walkForwardDispatchSelectionReader,
	executions walkForwardDispatchExecutionWriter,
	queue walkForwardDispatchQueue,
) (*WalkForwardWindowTestDispatchService, error) {
	if beginner == nil || schedules == nil || plans == nil || selections == nil || executions == nil || queue == nil {
		return nil, errors.New("transaction manager and all walk-forward dispatch repositories are required")
	}
	return &WalkForwardWindowTestDispatchService{beginner: beginner, schedules: schedules, plans: plans, selections: selections, executions: executions, queue: queue}, nil
}

// DispatchAll atomically persists all executable window identities, initial
// queued events, and reference-only queue jobs. Skipped schedule windows are
// never dispatched. A queue-capacity error rolls back the entire operation.
func (s *WalkForwardWindowTestDispatchService) DispatchAll(ctx context.Context, request WalkForwardWindowTestDispatchRequest) (WalkForwardWindowTestDispatchResult, error) {
	if s == nil || s.beginner == nil || s.schedules == nil || s.plans == nil || s.selections == nil || s.executions == nil || s.queue == nil {
		return WalkForwardWindowTestDispatchResult{}, errors.New("walk-forward window test dispatch service is not initialized")
	}
	if strings.TrimSpace(request.ExperimentID) != request.ExperimentID || request.ExperimentID == "" ||
		len(request.ScheduleFingerprint) != 64 || strings.Trim(request.ScheduleFingerprint, "0123456789abcdef") != "" ||
		request.CreatedAt.IsZero() || request.CreatedAt.UTC().Format(time.RFC3339Nano) != request.CreatedAt.Format(time.RFC3339Nano) ||
		request.MaxAttempts < 0 || request.MaxAttempts > 100 {
		return WalkForwardWindowTestDispatchResult{}, fmt.Errorf("%w: canonical experiment, schedule digest, UTC timestamp and bounded attempts are required", ErrInvalidWalkForwardWindowTestDispatch)
	}
	if request.MaxAttempts == 0 {
		request.MaxAttempts = 3
	}
	request.CreatedAt = request.CreatedAt.UTC().Truncate(time.Microsecond)

	schedule, err := s.schedules.Get(ctx, request.ExperimentID, request.ScheduleFingerprint)
	if err != nil {
		return WalkForwardWindowTestDispatchResult{}, fmt.Errorf("integrity-read canonical schedule: %w", err)
	}
	plan, err := s.plans.Get(ctx, request.ExperimentID)
	if err != nil {
		return WalkForwardWindowTestDispatchResult{}, fmt.Errorf("read immutable experiment plan: %w", err)
	}
	if len(schedule.Windows) == 0 {
		return WalkForwardWindowTestDispatchResult{}, fmt.Errorf("%w: schedule has no executable windows", ErrInvalidWalkForwardWindowTestDispatch)
	}

	executions := make([]domain.WalkForwardWindowTestExecution, 0, len(schedule.Windows))
	for _, window := range schedule.Windows {
		selection, err := s.selections.Get(ctx, request.ExperimentID, schedule.Fingerprint, window.ID)
		if err != nil {
			return WalkForwardWindowTestDispatchResult{}, fmt.Errorf("integrity-read selection for window %s: %w", window.ID, err)
		}
		execution, _, err := domain.BuildWalkForwardWindowTestExecution(request.ExperimentID, schedule, window.ID, plan, selection)
		if err != nil {
			return WalkForwardWindowTestDispatchResult{}, fmt.Errorf("build test execution for window %s: %w", window.ID, err)
		}
		executions = append(executions, execution)
	}

	tx, err := s.beginner.Begin(ctx)
	if err != nil {
		return WalkForwardWindowTestDispatchResult{}, fmt.Errorf("begin atomic walk-forward dispatch: %w", err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	result := WalkForwardWindowTestDispatchResult{ExperimentID: request.ExperimentID, ScheduleFingerprint: schedule.Fingerprint, Executions: executions, Jobs: make([]jobs.Job, 0, len(executions))}
	for _, execution := range executions {
		if _, err := s.executions.StoreInTx(ctx, tx, execution, request.CreatedAt); err != nil {
			return WalkForwardWindowTestDispatchResult{}, fmt.Errorf("persist window execution %s: %w", execution.ID, err)
		}
		latest, err := s.executions.LatestEventInTx(ctx, tx, execution.ID)
		if errors.Is(err, database.ErrWalkForwardWindowTestExecutionNotFound) {
			if err := s.executions.AppendEventInTx(ctx, tx, request.ExperimentID, schedule.Fingerprint, execution.ID,
				domain.WalkForwardWindowTestExecutionEvent{AttemptNumber: 0, Type: "queued", OccurredAt: request.CreatedAt}); err != nil {
				return WalkForwardWindowTestDispatchResult{}, fmt.Errorf("persist initial queued lifecycle event for %s: %w", execution.ID, err)
			}
		} else if err != nil {
			return WalkForwardWindowTestDispatchResult{}, fmt.Errorf("integrity-read window execution lifecycle %s: %w", execution.ID, err)
		} else if latest.Type == "queued" && latest.AttemptNumber != 0 {
			return WalkForwardWindowTestDispatchResult{}, fmt.Errorf("%w: persisted initial lifecycle event has invalid attempt", ErrInvalidWalkForwardWindowTestDispatch)
		}
		payload := map[string]any{
			"experiment_id":        request.ExperimentID,
			"schedule_fingerprint": schedule.Fingerprint,
			"execution_id":         execution.ID,
		}
		job, err := s.queue.EnqueueInTx(ctx, tx, jobs.EnqueueRequest{
			JobType: WalkForwardWindowTestExecuteJobType, SchemaVersion: WalkForwardWindowTestExecuteJobSchema,
			Payload: payload, CorrelationID: request.ExperimentID,
			IdempotencyKey: walkForwardWindowTestJobNamespace + request.ExperimentID + ":" + schedule.Fingerprint + ":" + execution.ID,
			Priority:       request.Priority, MaxAttempts: request.MaxAttempts, AvailableAt: request.CreatedAt,
		})
		if err != nil {
			return WalkForwardWindowTestDispatchResult{}, fmt.Errorf("enqueue window test job %s: %w", execution.ID, err)
		}
		ref, err := ParseWalkForwardWindowTestJob(job)
		if err != nil || ref.ExperimentID != request.ExperimentID || ref.ScheduleFingerprint != schedule.Fingerprint || ref.ExecutionID != execution.ID ||
			job.CorrelationID != request.ExperimentID || !reflect.DeepEqual(job.Payload, payload) {
			return WalkForwardWindowTestDispatchResult{}, fmt.Errorf("%w: idempotent queue job conflicts with immutable execution reference", ErrInvalidWalkForwardWindowTestDispatch)
		}
		result.Jobs = append(result.Jobs, job)
	}
	if err := tx.Commit(ctx); err != nil {
		return WalkForwardWindowTestDispatchResult{}, fmt.Errorf("commit atomic walk-forward dispatch: %w", err)
	}
	return result, nil
}

func ParseWalkForwardWindowTestJob(job jobs.Job) (WalkForwardWindowTestJobReference, error) {
	if job.JobType != WalkForwardWindowTestExecuteJobType || job.SchemaVersion != WalkForwardWindowTestExecuteJobSchema ||
		len(job.Payload) != 3 || job.CorrelationID == "" {
		return WalkForwardWindowTestJobReference{}, fmt.Errorf("%w: job type, schema, correlation ID or payload shape is invalid", ErrInvalidWalkForwardWindowTestDispatch)
	}
	experimentID, okExperiment := job.Payload["experiment_id"].(string)
	scheduleFingerprint, okSchedule := job.Payload["schedule_fingerprint"].(string)
	executionID, okExecution := job.Payload["execution_id"].(string)
	if !okExperiment || !okSchedule || !okExecution || experimentID == "" || experimentID != job.CorrelationID ||
		len(scheduleFingerprint) != 64 || strings.Trim(scheduleFingerprint, "0123456789abcdef") != "" ||
		!strings.HasPrefix(executionID, "walk_forward_test_") {
		return WalkForwardWindowTestJobReference{}, fmt.Errorf("%w: reference-only payload is malformed", ErrInvalidWalkForwardWindowTestDispatch)
	}
	return WalkForwardWindowTestJobReference{ExperimentID: experimentID, ScheduleFingerprint: scheduleFingerprint, ExecutionID: executionID}, nil
}
