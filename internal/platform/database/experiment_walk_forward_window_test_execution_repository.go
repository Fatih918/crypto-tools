package database

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"time"

	"github.com/Fatih918/crypto-tools/internal/experiment"
	"github.com/jackc/pgx/v5"
)

var (
	ErrWalkForwardWindowTestExecutionNotFound = errors.New("walk-forward window test execution not found")
	ErrWalkForwardWindowTestExecutionConflict = errors.New("walk-forward window test execution conflicts with immutable record")
)

type ExperimentWalkForwardWindowTestExecutionRepository struct {
	db         experimentDB
	plans      *ExperimentRepository
	schedules  *ExperimentWalkForwardScheduleRepository
	selections *ExperimentWalkForwardWindowSelectionRepository
}

func NewExperimentWalkForwardWindowTestExecutionRepository(db experimentDB) (*ExperimentWalkForwardWindowTestExecutionRepository, error) {
	if db == nil {
		return nil, errors.New("PostgreSQL database is required")
	}
	plans, err := NewExperimentRepository(db)
	if err != nil {
		return nil, err
	}
	schedules, err := NewExperimentWalkForwardScheduleRepository(db)
	if err != nil {
		return nil, err
	}
	selections, err := NewExperimentWalkForwardWindowSelectionRepository(db)
	if err != nil {
		return nil, err
	}
	return &ExperimentWalkForwardWindowTestExecutionRepository{db: db, plans: plans, schedules: schedules, selections: selections}, nil
}

// Store persists an execution only after reconstructing it from persisted
// immutable plan, schedule, and exact per-window selection records.
func (r *ExperimentWalkForwardWindowTestExecutionRepository) Store(
	ctx context.Context, experimentID string, execution experiment.WalkForwardWindowTestExecution, createdAt time.Time,
) (bool, error) {
	if r == nil || r.db == nil {
		return false, errors.New("walk-forward window test execution repository is not initialized")
	}
	if strings.TrimSpace(experimentID) != experimentID || experimentID == "" ||
		createdAt.IsZero() || createdAt.Location() != time.UTC {
		return false, fmt.Errorf("%w: canonical experiment ID and explicit UTC timestamp are required", ErrInvalidExperimentRecord)
	}
	schedule, err := r.schedules.Get(ctx, experimentID, execution.ScheduleFingerprint)
	if err != nil {
		return false, fmt.Errorf("load canonical walk-forward schedule: %w", err)
	}
	selection, err := r.selections.Get(ctx, experimentID, execution.ScheduleFingerprint, execution.WindowID)
	if err != nil {
		return false, fmt.Errorf("integrity-read exact window selection: %w", err)
	}
	plan, err := r.plans.Get(ctx, experimentID)
	if err != nil {
		return false, fmt.Errorf("load immutable experiment plan: %w", err)
	}
	if err := experiment.ValidateWalkForwardWindowTestExecution(execution, schedule, plan, selection); err != nil {
		return false, fmt.Errorf("%w: validate supplied window execution: %v", ErrInvalidExperimentRecord, err)
	}
	if execution.ExperimentID != experimentID {
		return false, fmt.Errorf("%w: execution experiment ID differs from storage key", ErrInvalidExperimentRecord)
	}

	tx, err := r.db.Begin(ctx)
	if err != nil {
		return false, fmt.Errorf("begin walk-forward test execution persistence: %w", err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	tag, err := tx.Exec(ctx, `INSERT INTO cip.experiment_walk_forward_window_test_executions
		(execution_id, experiment_id, schedule_fingerprint, window_id, window_index,
		 selection_fingerprint, selected_trial_id, plan_fingerprint, dataset_fingerprint,
		 strategy_fingerprint, engine_version, metric_version, execution_cost_fingerprint,
		 split_fingerprint, leakage_safe_split_fingerprint, input_fingerprint,
		 test_range_start, test_range_end, candle_count, execution_fingerprint,
		 execution_payload, created_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21::jsonb,$22)
		ON CONFLICT DO NOTHING`,
		execution.ID, experimentID, execution.ScheduleFingerprint, execution.WindowID, execution.WindowIndex,
		execution.SelectionFingerprint, execution.SelectedTrialID, execution.PlanFingerprint, execution.DatasetFingerprint,
		execution.StrategyFingerprint, execution.EngineVersion, execution.MetricVersion, execution.ExecutionCostFingerprint,
		execution.SplitFingerprint, execution.LeakageSafeSplitFingerprint, execution.InputFingerprint,
		execution.TestRange.Start, execution.TestRange.End, execution.CandleCount, execution.Fingerprint,
		mustMarshalWalkForwardWindowTestExecution(execution), createdAt)
	if err != nil {
		return false, fmt.Errorf("insert immutable walk-forward window test execution: %w", err)
	}
	if tag.RowsAffected() == 1 {
		if _, err := tx.Exec(ctx, `INSERT INTO cip.experiment_walk_forward_window_test_execution_events
			(execution_id, attempt_number, event_type, occurred_at) VALUES ($1,0,'queued',$2)`, execution.ID, createdAt); err != nil {
			return false, fmt.Errorf("append initial queued window execution event: %w", err)
		}
		if err := tx.Commit(ctx); err != nil {
			return false, fmt.Errorf("commit walk-forward window test execution: %w", err)
		}
		return true, nil
	}
	var payload string
	var storedFingerprint, storedSelection, storedPlan, storedDataset, storedStrategy, storedEngine, storedMetric, storedCost, storedSplit, storedLeakage, storedInput string
	var storedWindowID string
	var storedIndex int
	var storedStart, storedEnd time.Time
	var storedCandles int64
	err = tx.QueryRow(ctx, `SELECT execution_payload::text, execution_fingerprint, selection_fingerprint,
		plan_fingerprint, dataset_fingerprint, strategy_fingerprint, engine_version, metric_version,
		execution_cost_fingerprint, split_fingerprint, leakage_safe_split_fingerprint, input_fingerprint,
		window_id, window_index, test_range_start, test_range_end, candle_count
		FROM cip.experiment_walk_forward_window_test_executions
		WHERE execution_id=$1 OR (experiment_id=$2 AND schedule_fingerprint=$3 AND window_id=$4)
		FOR SHARE`, execution.ID, experimentID, execution.ScheduleFingerprint, execution.WindowID).Scan(
		&payload, &storedFingerprint, &storedSelection, &storedPlan, &storedDataset, &storedStrategy,
		&storedEngine, &storedMetric, &storedCost, &storedSplit, &storedLeakage, &storedInput,
		&storedWindowID, &storedIndex, &storedStart, &storedEnd, &storedCandles)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, ErrWalkForwardWindowTestExecutionConflict
	}
	if err != nil {
		return false, fmt.Errorf("read existing immutable window execution: %w", err)
	}
	var existing experiment.WalkForwardWindowTestExecution
	if err := json.Unmarshal([]byte(payload), &existing); err != nil {
		return false, fmt.Errorf("%w: decode existing window execution: %v", ErrInvalidExperimentRecord, err)
	}
	if !reflect.DeepEqual(existing, execution) {
		return false, ErrWalkForwardWindowTestExecutionConflict
	}
	if storedFingerprint != existing.Fingerprint || storedSelection != existing.SelectionFingerprint ||
		storedPlan != existing.PlanFingerprint || storedDataset != existing.DatasetFingerprint ||
		storedStrategy != existing.StrategyFingerprint || storedEngine != existing.EngineVersion ||
		storedMetric != existing.MetricVersion || storedCost != existing.ExecutionCostFingerprint ||
		storedSplit != existing.SplitFingerprint || storedLeakage != existing.LeakageSafeSplitFingerprint ||
		storedInput != existing.InputFingerprint || storedWindowID != existing.WindowID ||
		storedIndex != existing.WindowIndex || !storedStart.Equal(existing.TestRange.Start) ||
		!storedEnd.Equal(existing.TestRange.End) || storedCandles != existing.CandleCount {
		return false, fmt.Errorf("%w: normalized window execution columns differ from immutable payload", ErrInvalidExperimentRecord)
	}
	if err := experiment.ValidateWalkForwardWindowTestExecution(existing, schedule, plan, selection); err != nil {
		return false, fmt.Errorf("%w: existing window execution integrity failure: %v", ErrInvalidExperimentRecord, err)
	}
	if err := tx.Commit(ctx); err != nil {
		return false, fmt.Errorf("commit idempotent window execution read: %w", err)
	}
	return false, nil
}

func (r *ExperimentWalkForwardWindowTestExecutionRepository) Get(
	ctx context.Context, experimentID, scheduleFingerprint, executionID string,
) (experiment.WalkForwardWindowTestExecution, error) {
	if r == nil || r.db == nil {
		return experiment.WalkForwardWindowTestExecution{}, errors.New("walk-forward window test execution repository is not initialized")
	}
	if strings.TrimSpace(experimentID) != experimentID || experimentID == "" ||
		!isLowercaseSHA256(scheduleFingerprint) || strings.TrimSpace(executionID) != executionID || executionID == "" {
		return experiment.WalkForwardWindowTestExecution{}, fmt.Errorf("%w: canonical experiment, schedule, and execution references are required", ErrInvalidExperimentRecord)
	}
	tx, err := r.db.Begin(ctx)
	if err != nil {
		return experiment.WalkForwardWindowTestExecution{}, fmt.Errorf("begin walk-forward test execution read: %w", err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	var payload string
	var normalized struct {
		ID, WindowID, SelectionFingerprint, PlanFingerprint, DatasetFingerprint      string
		StrategyFingerprint, EngineVersion, MetricVersion, ExecutionCostFingerprint  string
		SplitFingerprint, LeakageSafeSplitFingerprint, InputFingerprint, Fingerprint string
		WindowIndex                                                                  int
		TestStart, TestEnd                                                           time.Time
		CandleCount                                                                  int64
	}
	err = tx.QueryRow(ctx, `SELECT execution_payload::text, execution_id, window_id, window_index,
		selection_fingerprint, plan_fingerprint, dataset_fingerprint, strategy_fingerprint,
		engine_version, metric_version, execution_cost_fingerprint, split_fingerprint,
		leakage_safe_split_fingerprint, input_fingerprint, test_range_start, test_range_end,
		candle_count, execution_fingerprint
		FROM cip.experiment_walk_forward_window_test_executions
		WHERE experiment_id=$1 AND schedule_fingerprint=$2 AND execution_id=$3`,
		experimentID, scheduleFingerprint, executionID).Scan(
		&payload, &normalized.ID, &normalized.WindowID, &normalized.WindowIndex, &normalized.SelectionFingerprint,
		&normalized.PlanFingerprint, &normalized.DatasetFingerprint, &normalized.StrategyFingerprint,
		&normalized.EngineVersion, &normalized.MetricVersion, &normalized.ExecutionCostFingerprint,
		&normalized.SplitFingerprint, &normalized.LeakageSafeSplitFingerprint, &normalized.InputFingerprint,
		&normalized.TestStart, &normalized.TestEnd, &normalized.CandleCount, &normalized.Fingerprint)
	if errors.Is(err, pgx.ErrNoRows) {
		return experiment.WalkForwardWindowTestExecution{}, ErrWalkForwardWindowTestExecutionNotFound
	}
	if err != nil {
		return experiment.WalkForwardWindowTestExecution{}, fmt.Errorf("read immutable window test execution: %w", err)
	}
	var stored experiment.WalkForwardWindowTestExecution
	if err := json.Unmarshal([]byte(payload), &stored); err != nil {
		return experiment.WalkForwardWindowTestExecution{}, fmt.Errorf("%w: decode persisted window execution: %v", ErrInvalidExperimentRecord, err)
	}
	if stored.ID != executionID || stored.ExperimentID != experimentID || stored.ScheduleFingerprint != scheduleFingerprint ||
		normalized.ID != stored.ID || normalized.WindowID != stored.WindowID || normalized.WindowIndex != stored.WindowIndex ||
		normalized.SelectionFingerprint != stored.SelectionFingerprint || normalized.PlanFingerprint != stored.PlanFingerprint ||
		normalized.DatasetFingerprint != stored.DatasetFingerprint || normalized.StrategyFingerprint != stored.StrategyFingerprint ||
		normalized.EngineVersion != stored.EngineVersion || normalized.MetricVersion != stored.MetricVersion ||
		normalized.ExecutionCostFingerprint != stored.ExecutionCostFingerprint || normalized.SplitFingerprint != stored.SplitFingerprint ||
		normalized.LeakageSafeSplitFingerprint != stored.LeakageSafeSplitFingerprint || normalized.InputFingerprint != stored.InputFingerprint ||
		!normalized.TestStart.Equal(stored.TestRange.Start) || !normalized.TestEnd.Equal(stored.TestRange.End) ||
		normalized.CandleCount != stored.CandleCount || normalized.Fingerprint != stored.Fingerprint {
		return experiment.WalkForwardWindowTestExecution{}, fmt.Errorf("%w: normalized execution columns differ from immutable payload", ErrInvalidExperimentRecord)
	}
	schedule, err := r.schedules.Get(ctx, experimentID, scheduleFingerprint)
	if err != nil {
		return experiment.WalkForwardWindowTestExecution{}, fmt.Errorf("integrity-read canonical schedule: %w", err)
	}
	selection, err := r.selections.Get(ctx, experimentID, scheduleFingerprint, stored.WindowID)
	if err != nil {
		return experiment.WalkForwardWindowTestExecution{}, fmt.Errorf("integrity-read exact window selection: %w", err)
	}
	plan, err := r.plans.Get(ctx, experimentID)
	if err != nil {
		return experiment.WalkForwardWindowTestExecution{}, fmt.Errorf("read immutable experiment plan: %w", err)
	}
	if err := experiment.ValidateWalkForwardWindowTestExecution(stored, schedule, plan, selection); err != nil {
		return experiment.WalkForwardWindowTestExecution{}, fmt.Errorf("%w: persisted window execution integrity failure: %v", ErrInvalidExperimentRecord, err)
	}
	if err := tx.Commit(ctx); err != nil {
		return experiment.WalkForwardWindowTestExecution{}, fmt.Errorf("commit window execution read: %w", err)
	}
	return stored, nil
}

func (r *ExperimentWalkForwardWindowTestExecutionRepository) LatestEventInTx(
	ctx context.Context, tx pgx.Tx, executionID string,
) (experiment.WalkForwardWindowTestExecutionEvent, error) {
	rows, err := tx.Query(ctx, `SELECT attempt_number, event_type, occurred_at, COALESCE(error_code,''),
		COALESCE(backtest_run_id,''), COALESCE(result_fingerprint,'')
		FROM cip.experiment_walk_forward_window_test_execution_events
		WHERE execution_id=$1 ORDER BY event_id`, executionID)
	if err != nil {
		return experiment.WalkForwardWindowTestExecutionEvent{}, fmt.Errorf("read window execution event chain: %w", err)
	}
	defer rows.Close()
	var previous *experiment.WalkForwardWindowTestExecutionEvent
	count := 0
	for rows.Next() {
		var event experiment.WalkForwardWindowTestExecutionEvent
		if err := rows.Scan(&event.AttemptNumber, &event.Type, &event.OccurredAt, &event.ErrorCode,
			&event.BacktestRunID, &event.ResultFingerprint); err != nil {
			return experiment.WalkForwardWindowTestExecutionEvent{}, fmt.Errorf("scan window execution event: %w", err)
		}
		if err := experiment.ValidateWalkForwardWindowTestExecutionEventTransition(previous, event); err != nil {
			return experiment.WalkForwardWindowTestExecutionEvent{}, fmt.Errorf("%w: persisted event chain is invalid: %v", ErrInvalidExperimentRecord, err)
		}
		copy := event
		previous = &copy
		count++
	}
	if err := rows.Err(); err != nil {
		return experiment.WalkForwardWindowTestExecutionEvent{}, fmt.Errorf("iterate window execution event chain: %w", err)
	}
	if count == 0 || previous == nil {
		return experiment.WalkForwardWindowTestExecutionEvent{}, ErrWalkForwardWindowTestExecutionNotFound
	}
	return *previous, nil
}

func (r *ExperimentWalkForwardWindowTestExecutionRepository) AppendEventInTx(
	ctx context.Context, tx pgx.Tx, experimentID, scheduleFingerprint, executionID string,
	next experiment.WalkForwardWindowTestExecutionEvent,
) error {
	if r == nil || tx == nil {
		return errors.New("window execution repository and transaction are required")
	}
	var persistedExperiment, persistedSchedule string
	if err := tx.QueryRow(ctx, `SELECT experiment_id::text, schedule_fingerprint
		FROM cip.experiment_walk_forward_window_test_executions
		WHERE experiment_id=$1 AND schedule_fingerprint=$2 AND execution_id=$3 FOR UPDATE`,
		experimentID, scheduleFingerprint, executionID).Scan(&persistedExperiment, &persistedSchedule); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrWalkForwardWindowTestExecutionNotFound
		}
		return fmt.Errorf("lock immutable window execution identity: %w", err)
	}
	previous, err := r.LatestEventInTx(ctx, tx, executionID)
	if errors.Is(err, ErrWalkForwardWindowTestExecutionNotFound) {
		if next.Type != "queued" {
			return fmt.Errorf("%w: first lifecycle event must be queued", ErrInvalidExperimentRecord)
		}
		if err := experiment.ValidateWalkForwardWindowTestExecutionEventTransition(nil, next); err != nil {
			return err
		}
	} else {
		if err != nil {
			return err
		}
		// Re-dispatch may replay the initial queue admission. Treat the same
		// queued state as idempotent; never append a duplicate lifecycle fact.
		if previous.Type == "queued" && next.Type == "queued" &&
			previous.AttemptNumber == 0 && next.AttemptNumber == 0 &&
			previous.BacktestRunID == "" && next.BacktestRunID == "" &&
			previous.ErrorCode == "" && next.ErrorCode == "" &&
			previous.ResultFingerprint == "" && next.ResultFingerprint == "" {
			return nil
		}
		if err := experiment.ValidateWalkForwardWindowTestExecutionEventTransition(&previous, next); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(ctx, `INSERT INTO cip.experiment_walk_forward_window_test_execution_events
		(execution_id, attempt_number, event_type, occurred_at, error_code, backtest_run_id, result_fingerprint)
		VALUES ($1,$2,$3,$4,NULLIF($5,''),NULLIF($6,''),NULLIF($7,''))`,
		executionID, next.AttemptNumber, next.Type, next.OccurredAt, next.ErrorCode,
		next.BacktestRunID, next.ResultFingerprint); err != nil {
		return fmt.Errorf("append walk-forward window execution event: %w", err)
	}
	return nil
}

func (r *ExperimentWalkForwardWindowTestExecutionRepository) LockRunningInTx(
	ctx context.Context, tx pgx.Tx, experimentID, scheduleFingerprint, executionID string,
	attempt int, runID, selectionFingerprint, inputFingerprint string,
) error {
	if r == nil || tx == nil || attempt <= 0 || !isLowercaseSHA256(scheduleFingerprint) ||
		!isLowercaseSHA256(selectionFingerprint) || !isLowercaseSHA256(inputFingerprint) || runID == "" {
		return fmt.Errorf("%w: canonical running execution identity is required", ErrInvalidExperimentRecord)
	}
	var storedSelection, storedInput string
	err := tx.QueryRow(ctx, `SELECT selection_fingerprint, input_fingerprint
		FROM cip.experiment_walk_forward_window_test_executions
		WHERE experiment_id=$1 AND schedule_fingerprint=$2 AND execution_id=$3 FOR UPDATE`,
		experimentID, scheduleFingerprint, executionID).Scan(&storedSelection, &storedInput)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrWalkForwardWindowTestExecutionNotFound
	}
	if err != nil {
		return fmt.Errorf("lock walk-forward execution for finalization: %w", err)
	}
	if storedSelection != selectionFingerprint || storedInput != inputFingerprint {
		return fmt.Errorf("%w: window execution differs from immutable selection or M13 input", ErrInvalidExperimentRecord)
	}
	latest, err := r.LatestEventInTx(ctx, tx, executionID)
	if err != nil {
		return err
	}
	if latest.Type != "running" || latest.AttemptNumber != attempt || latest.BacktestRunID != runID ||
		latest.ErrorCode != "" || latest.ResultFingerprint != "" {
		return fmt.Errorf("%w: latest window event is not the requested running attempt", ErrInvalidExperimentRecord)
	}
	return nil
}

func mustMarshalWalkForwardWindowTestExecution(execution experiment.WalkForwardWindowTestExecution) string {
	payload, _ := json.Marshal(execution)
	return string(payload)
}
