package experiment

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	domainBacktest "github.com/Fatih918/crypto-tools/internal/backtest"
	domainExperiment "github.com/Fatih918/crypto-tools/internal/experiment"
	"github.com/Fatih918/crypto-tools/internal/jobs"
	"github.com/Fatih918/crypto-tools/internal/platform/database"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var ErrInvalidWalkForwardWindowTestFinalization = errors.New("invalid walk-forward window test finalization")

type WalkForwardWindowTestSuccessRequest struct {
	ExperimentID         string
	ScheduleFingerprint  string
	ExecutionID          string
	WindowID             string
	SelectionFingerprint string
	SelectedTrialID      string
	DatasetFingerprint   string
	InputFingerprint     string
	Attempt              int
	BacktestRunID        string
	JobID                string
	WorkerID             string
	FinishedAt           time.Time
	Simulation           domainBacktest.PortfolioSimulationResult
	Metrics              domainBacktest.PerformanceMetrics
}
type WalkForwardWindowTestFailureRequest struct {
	ExperimentID         string
	ScheduleFingerprint  string
	ExecutionID          string
	WindowID             string
	SelectionFingerprint string
	InputFingerprint     string
	Attempt              int
	BacktestRunID        string
	JobID                string
	WorkerID             string
	OccurredAt           time.Time
	Failure              jobs.JobError
	RetryDelay           time.Duration
}

type walkForwardResultWriter interface {
	StoreInTx(context.Context, pgx.Tx, domainBacktest.PortfolioSimulationResult, domainBacktest.PerformanceMetrics) error
}
type walkForwardResultDigestReader interface {
	ResultFingerprintInTx(context.Context, pgx.Tx, string) (string, error)
}
type walkForwardRunFinalizer interface {
	AssertInputFingerprintInTx(context.Context, pgx.Tx, string, string) error
	AppendStatusInTx(context.Context, pgx.Tx, string, domainBacktest.BacktestRunStatus, time.Time) error
}
type walkForwardLifecycleFinalizer interface {
	LockRunningInTx(context.Context, pgx.Tx, string, string, string, int, string, string, string) error
	AppendEventInTx(context.Context, pgx.Tx, string, string, string, domainExperiment.WalkForwardWindowTestExecutionEvent) error
}
type walkForwardEvidenceWriter interface {
	StoreInTx(context.Context, pgx.Tx, database.WalkForwardWindowTestEvidenceArtifact, time.Time) error
}
type walkForwardQueueFinalizer interface {
	AssertLeaseInTx(context.Context, pgx.Tx, string, string) error
	CompleteInTx(context.Context, pgx.Tx, string, string, map[string]any) error
	FailInTx(context.Context, pgx.Tx, string, string, jobs.JobError, time.Duration) (string, error)
}

type WalkForwardWindowTestFinalizationService struct {
	beginner interface {
		Begin(context.Context) (pgx.Tx, error)
	}
	results   walkForwardResultWriter
	digests   walkForwardResultDigestReader
	runs      walkForwardRunFinalizer
	lifecycle walkForwardLifecycleFinalizer
	evidence  walkForwardEvidenceWriter
	queue     walkForwardQueueFinalizer
}

func NewWalkForwardWindowTestFinalizationService(pool *pgxpool.Pool) (*WalkForwardWindowTestFinalizationService, error) {
	if pool == nil {
		return nil, errors.New("PostgreSQL pool is required")
	}
	results, err := database.NewBacktestResultRepository(pool)
	if err != nil {
		return nil, err
	}
	runs, err := database.NewBacktestRunRepository(pool)
	if err != nil {
		return nil, err
	}
	lifecycle, err := database.NewExperimentWalkForwardWindowTestExecutionRepository(pool)
	if err != nil {
		return nil, err
	}
	evidence, err := database.NewExperimentWalkForwardWindowTestEvidenceRepository(pool)
	if err != nil {
		return nil, err
	}
	queue, err := jobs.NewRepository(pool)
	if err != nil {
		return nil, err
	}
	return NewWalkForwardWindowTestFinalizationServiceWithRepositories(pool, results, results, runs, lifecycle, evidence, queue)
}
func NewWalkForwardWindowTestFinalizationServiceWithRepositories(
	beginner interface {
		Begin(context.Context) (pgx.Tx, error)
	},
	results walkForwardResultWriter, digests walkForwardResultDigestReader, runs walkForwardRunFinalizer,
	lifecycle walkForwardLifecycleFinalizer, evidence walkForwardEvidenceWriter, queue walkForwardQueueFinalizer,
) (*WalkForwardWindowTestFinalizationService, error) {
	if beginner == nil || results == nil || digests == nil || runs == nil || lifecycle == nil || evidence == nil || queue == nil {
		return nil, errors.New("transaction manager and all walk-forward finalization repositories are required")
	}
	return &WalkForwardWindowTestFinalizationService{beginner: beginner, results: results, digests: digests, runs: runs, lifecycle: lifecycle, evidence: evidence, queue: queue}, nil
}

func (s *WalkForwardWindowTestFinalizationService) FinalizeSuccess(ctx context.Context, request WalkForwardWindowTestSuccessRequest) error {
	if s == nil || s.beginner == nil || s.results == nil || s.digests == nil || s.runs == nil || s.lifecycle == nil || s.evidence == nil || s.queue == nil {
		return errors.New("walk-forward window test finalizer is not initialized")
	}
	if err := validateWalkForwardWindowTestFinalizationIdentity(request.ExperimentID, request.ScheduleFingerprint, request.ExecutionID, request.WindowID, request.SelectionFingerprint, request.SelectedTrialID, request.InputFingerprint, request.Attempt, request.BacktestRunID, request.JobID, request.WorkerID, request.FinishedAt); err != nil {
		return err
	}
	if request.Simulation.RunID != request.BacktestRunID {
		return fmt.Errorf("%w: M13 result run ID differs from execution binding", ErrInvalidWalkForwardWindowTestFinalization)
	}
	if !isLowercaseSHA256(request.DatasetFingerprint) || request.Simulation.DatasetFingerprint != request.DatasetFingerprint {
		return fmt.Errorf("%w: M13 result dataset fingerprint differs from immutable window execution", ErrInvalidWalkForwardWindowTestFinalization)
	}
	tx, err := s.beginner.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin successful window finalization: %w", err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	if err := s.queue.AssertLeaseInTx(ctx, tx, request.JobID, request.WorkerID); err != nil {
		return fmt.Errorf("verify active queue lease: %w", err)
	}
	if err := s.lifecycle.LockRunningInTx(ctx, tx, request.ExperimentID, request.ScheduleFingerprint, request.ExecutionID, request.Attempt, request.BacktestRunID, request.SelectionFingerprint, request.InputFingerprint); err != nil {
		return fmt.Errorf("lock exact running window execution: %w", err)
	}
	if err := s.runs.AssertInputFingerprintInTx(ctx, tx, request.BacktestRunID, request.InputFingerprint); err != nil {
		return fmt.Errorf("verify M13 run input: %w", err)
	}
	if err := s.results.StoreInTx(ctx, tx, request.Simulation, request.Metrics); err != nil {
		return fmt.Errorf("persist M13 result: %w", err)
	}
	resultFingerprint, err := s.digests.ResultFingerprintInTx(ctx, tx, request.BacktestRunID)
	if err != nil {
		return fmt.Errorf("read persisted M13 result fingerprint: %w", err)
	}
	payload, err := json.Marshal(struct {
		SchemaVersion        int                               `json:"schema_version"`
		ExperimentID         string                            `json:"experiment_id"`
		ScheduleFingerprint  string                            `json:"schedule_fingerprint"`
		ExecutionID          string                            `json:"execution_id"`
		WindowID             string                            `json:"window_id"`
		SelectionFingerprint string                            `json:"selection_fingerprint"`
		SelectedTrialID      string                            `json:"selected_trial_id"`
		InputFingerprint     string                            `json:"input_fingerprint"`
		BacktestRunID        string                            `json:"backtest_run_id"`
		Attempt              int                               `json:"attempt"`
		FinishedAt           time.Time                         `json:"finished_at"`
		ResultFingerprint    string                            `json:"result_fingerprint"`
		DatasetFingerprint   string                            `json:"dataset_fingerprint"`
		TradeCount           int                               `json:"trade_count"`
		EquityPointCount     int                               `json:"equity_point_count"`
		CarryRecordCount     int                               `json:"carry_record_count"`
		RejectionCount       int                               `json:"rejection_count"`
		Metrics              domainBacktest.PerformanceMetrics `json:"metrics"`
	}{1, request.ExperimentID, request.ScheduleFingerprint, request.ExecutionID, request.WindowID, request.SelectionFingerprint, request.SelectedTrialID,
		request.InputFingerprint, request.BacktestRunID, request.Attempt, request.FinishedAt, resultFingerprint,
		request.DatasetFingerprint, len(request.Simulation.Trades), len(request.Simulation.Equity),
		len(request.Simulation.CarryRecords), len(request.Simulation.Rejections), request.Metrics})
	if err != nil {
		return fmt.Errorf("encode immutable window evidence: %w", err)
	}
	if err := s.evidence.StoreInTx(ctx, tx, database.WalkForwardWindowTestEvidenceArtifact{
		ExecutionID: request.ExecutionID, ExperimentID: request.ExperimentID,
		ScheduleFingerprint: request.ScheduleFingerprint, WindowID: request.WindowID,
		SelectionFingerprint: request.SelectionFingerprint, BacktestRunID: request.BacktestRunID,
		InputFingerprint: request.InputFingerprint, ResultFingerprint: resultFingerprint,
		SchemaVersion: 1, Payload: payload,
	}, request.FinishedAt); err != nil {
		return fmt.Errorf("persist immutable window evidence: %w", err)
	}
	if err := s.runs.AppendStatusInTx(ctx, tx, request.BacktestRunID, domainBacktest.BacktestRunSucceeded, request.FinishedAt); err != nil {
		return fmt.Errorf("mark M13 run succeeded: %w", err)
	}
	if err := s.lifecycle.AppendEventInTx(ctx, tx, request.ExperimentID, request.ScheduleFingerprint, request.ExecutionID,
		domainExperiment.WalkForwardWindowTestExecutionEvent{AttemptNumber: request.Attempt, Type: "succeeded", OccurredAt: request.FinishedAt, BacktestRunID: request.BacktestRunID, ResultFingerprint: resultFingerprint}); err != nil {
		return fmt.Errorf("append successful window lifecycle event: %w", err)
	}
	if err := s.queue.CompleteInTx(ctx, tx, request.JobID, request.WorkerID, map[string]any{
		"experiment_id": request.ExperimentID, "schedule_fingerprint": request.ScheduleFingerprint,
		"execution_id": request.ExecutionID, "run_id": request.BacktestRunID,
		"status": "succeeded", "result_fingerprint": resultFingerprint,
	}); err != nil {
		return fmt.Errorf("complete window test queue job: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit successful window finalization: %w", err)
	}
	return nil
}

func (s *WalkForwardWindowTestFinalizationService) FinalizeFailure(ctx context.Context, request WalkForwardWindowTestFailureRequest) (string, error) {
	if s == nil || s.beginner == nil || s.runs == nil || s.lifecycle == nil || s.queue == nil {
		return "", errors.New("walk-forward window test finalizer is not initialized")
	}
	if err := validateWalkForwardWindowTestFinalizationIdentity(request.ExperimentID, request.ScheduleFingerprint, request.ExecutionID, request.WindowID, request.SelectionFingerprint, "", request.InputFingerprint, request.Attempt, request.BacktestRunID, request.JobID, request.WorkerID, request.OccurredAt); err != nil {
		return "", err
	}
	if strings.TrimSpace(request.Failure.Code) == "" || strings.TrimSpace(request.Failure.Message) == "" || request.RetryDelay < 0 {
		return "", fmt.Errorf("%w: structured failure and non-negative retry delay required", ErrInvalidWalkForwardWindowTestFinalization)
	}
	tx, err := s.beginner.Begin(ctx)
	if err != nil {
		return "", fmt.Errorf("begin failed window finalization: %w", err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	nextStatus, err := s.queue.FailInTx(ctx, tx, request.JobID, request.WorkerID, request.Failure, request.RetryDelay)
	if err != nil {
		return "", fmt.Errorf("transition queue after window execution failure: %w", err)
	}
	if err := s.lifecycle.LockRunningInTx(ctx, tx, request.ExperimentID, request.ScheduleFingerprint, request.ExecutionID, request.Attempt, request.BacktestRunID, request.SelectionFingerprint, request.InputFingerprint); err != nil {
		return "", fmt.Errorf("lock running window execution: %w", err)
	}
	if err := s.runs.AssertInputFingerprintInTx(ctx, tx, request.BacktestRunID, request.InputFingerprint); err != nil {
		return "", fmt.Errorf("verify failed M13 input binding: %w", err)
	}
	switch nextStatus {
	case "queued":
		// Retryable failure preserves the current running lifecycle and M13 run.
	case "failed", "cancelled":
		runStatus := domainBacktest.BacktestRunFailed
		eventType := "failed"
		errorCode := request.Failure.Code
		if nextStatus == "cancelled" {
			runStatus = domainBacktest.BacktestRunCancelled
			eventType = "cancelled"
			errorCode = ""
		}
		if err := s.runs.AppendStatusInTx(ctx, tx, request.BacktestRunID, runStatus, request.OccurredAt); err != nil {
			return "", fmt.Errorf("terminalize M13 run: %w", err)
		}
		if err := s.lifecycle.AppendEventInTx(ctx, tx, request.ExperimentID, request.ScheduleFingerprint, request.ExecutionID,
			domainExperiment.WalkForwardWindowTestExecutionEvent{AttemptNumber: request.Attempt, Type: eventType, OccurredAt: request.OccurredAt, BacktestRunID: request.BacktestRunID, ErrorCode: errorCode}); err != nil {
			return "", fmt.Errorf("append terminal window lifecycle event: %w", err)
		}
	default:
		return "", fmt.Errorf("%w: unexpected queue status %q", ErrInvalidWalkForwardWindowTestFinalization, nextStatus)
	}
	if err := tx.Commit(ctx); err != nil {
		return "", fmt.Errorf("commit failed window finalization: %w", err)
	}
	return nextStatus, nil
}

func validateWalkForwardWindowTestFinalizationIdentity(experimentID, scheduleFingerprint, executionID, windowID, selectionFingerprint, selectedTrialID, inputFingerprint string, attempt int, runID, jobID, workerID string, occurredAt time.Time) error {
	if strings.TrimSpace(experimentID) != experimentID || experimentID == "" ||
		!isLowercaseSHA256(scheduleFingerprint) || executionID == "" ||
		!isLowercaseSHA256(windowID) || !isLowercaseSHA256(selectionFingerprint) || (selectedTrialID != "" && strings.TrimSpace(selectedTrialID) != selectedTrialID) ||
		!isLowercaseSHA256(inputFingerprint) || attempt <= 0 || strings.TrimSpace(runID) != runID || runID == "" ||
		strings.TrimSpace(jobID) == "" || strings.TrimSpace(workerID) == "" || occurredAt.IsZero() || !isZeroOffsetUTC(occurredAt) {
		return fmt.Errorf("%w: canonical identities, positive attempt, M13 run and UTC timestamp are required", ErrInvalidWalkForwardWindowTestFinalization)
	}
	return nil
}
