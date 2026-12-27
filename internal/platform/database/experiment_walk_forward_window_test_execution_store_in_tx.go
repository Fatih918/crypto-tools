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

// StoreInTx persists an already reconstructed identity in the caller's
// transaction. It is used by atomic schedule-wide queue admission.
func (r *ExperimentWalkForwardWindowTestExecutionRepository) StoreInTx(
	ctx context.Context, tx pgx.Tx, execution experiment.WalkForwardWindowTestExecution, createdAt time.Time,
) (bool, error) {
	if r == nil || r.db == nil || tx == nil {
		return false, errors.New("window execution repository and transaction are required")
	}
	if strings.TrimSpace(execution.ExperimentID) != execution.ExperimentID || execution.ExperimentID == "" ||
		execution.ID == "" || execution.Fingerprint == "" ||
		createdAt.IsZero() || createdAt.Location() != time.UTC {
		return false, fmt.Errorf("%w: complete execution identity and explicit UTC timestamp are required", ErrInvalidExperimentRecord)
	}
	schedule, err := r.schedules.Get(ctx, execution.ExperimentID, execution.ScheduleFingerprint)
	if err != nil {
		return false, fmt.Errorf("load canonical schedule before transactional execution store: %w", err)
	}
	selection, err := r.selections.Get(ctx, execution.ExperimentID, execution.ScheduleFingerprint, execution.WindowID)
	if err != nil {
		return false, fmt.Errorf("integrity-read exact selection before transactional execution store: %w", err)
	}
	plan, err := r.plans.Get(ctx, execution.ExperimentID)
	if err != nil {
		return false, fmt.Errorf("load immutable plan before transactional execution store: %w", err)
	}
	if err := experiment.ValidateWalkForwardWindowTestExecution(execution, schedule, plan, selection); err != nil {
		return false, fmt.Errorf("%w: validate transactional execution identity: %v", ErrInvalidExperimentRecord, err)
	}
	payload, err := json.Marshal(execution)
	if err != nil {
		return false, fmt.Errorf("marshal walk-forward execution: %w", err)
	}
	tag, err := tx.Exec(ctx, `INSERT INTO cip.experiment_walk_forward_window_test_executions
		(execution_id, experiment_id, schedule_fingerprint, window_id, window_index,
		 selection_fingerprint, selected_trial_id, plan_fingerprint, dataset_fingerprint,
		 strategy_fingerprint, engine_version, metric_version, execution_cost_fingerprint,
		 split_fingerprint, leakage_safe_split_fingerprint, input_fingerprint,
		 test_range_start, test_range_end, candle_count, execution_fingerprint,
		 execution_payload, created_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21::jsonb,$22)
		ON CONFLICT DO NOTHING`,
		execution.ID, execution.ExperimentID, execution.ScheduleFingerprint, execution.WindowID, execution.WindowIndex,
		execution.SelectionFingerprint, execution.SelectedTrialID, execution.PlanFingerprint, execution.DatasetFingerprint,
		execution.StrategyFingerprint, execution.EngineVersion, execution.MetricVersion, execution.ExecutionCostFingerprint,
		execution.SplitFingerprint, execution.LeakageSafeSplitFingerprint, execution.InputFingerprint,
		execution.TestRange.Start, execution.TestRange.End, execution.CandleCount, execution.Fingerprint,
		string(payload), createdAt)
	if err != nil {
		return false, fmt.Errorf("insert walk-forward execution identity in transaction: %w", err)
	}
	if tag.RowsAffected() == 1 {
		if _, err := tx.Exec(ctx, `INSERT INTO cip.experiment_walk_forward_window_test_execution_events
			(execution_id, attempt_number, event_type, occurred_at) VALUES ($1,0,'queued',$2)`, execution.ID, createdAt); err != nil {
			return false, fmt.Errorf("insert initial queued window event: %w", err)
		}
		return true, nil
	}
	var existingPayload string
	var normalized struct {
		ID, WindowID, SelectionFingerprint, PlanFingerprint, DatasetFingerprint string
		StrategyFingerprint, EngineVersion, MetricVersion, ExecutionCostFingerprint string
		SplitFingerprint, LeakageSafeSplitFingerprint, InputFingerprint, Fingerprint string
		WindowIndex int
		TestStart, TestEnd time.Time
		CandleCount int64
	}
	err = tx.QueryRow(ctx, `SELECT execution_payload::text, execution_id, window_id, window_index,
		selection_fingerprint, plan_fingerprint, dataset_fingerprint, strategy_fingerprint,
		engine_version, metric_version, execution_cost_fingerprint, split_fingerprint,
		leakage_safe_split_fingerprint, input_fingerprint, test_range_start, test_range_end,
		candle_count, execution_fingerprint
		FROM cip.experiment_walk_forward_window_test_executions
		WHERE experiment_id=$1 AND schedule_fingerprint=$2 AND window_id=$3 FOR SHARE`,
		execution.ExperimentID, execution.ScheduleFingerprint, execution.WindowID).Scan(
		&existingPayload, &normalized.ID, &normalized.WindowID, &normalized.WindowIndex,
		&normalized.SelectionFingerprint, &normalized.PlanFingerprint, &normalized.DatasetFingerprint,
		&normalized.StrategyFingerprint, &normalized.EngineVersion, &normalized.MetricVersion,
		&normalized.ExecutionCostFingerprint, &normalized.SplitFingerprint, &normalized.LeakageSafeSplitFingerprint,
		&normalized.InputFingerprint, &normalized.TestStart, &normalized.TestEnd, &normalized.CandleCount, &normalized.Fingerprint)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, ErrWalkForwardWindowTestExecutionConflict
	}
	if err != nil {
		return false, fmt.Errorf("read idempotent walk-forward execution: %w", err)
	}
	var existing experiment.WalkForwardWindowTestExecution
	if err := json.Unmarshal([]byte(existingPayload), &existing); err != nil {
		return false, fmt.Errorf("%w: decode existing walk-forward execution: %v", ErrInvalidExperimentRecord, err)
	}
	if !reflect.DeepEqual(existing, execution) {
		return false, ErrWalkForwardWindowTestExecutionConflict
	}
	if normalized.ID != existing.ID || normalized.WindowID != existing.WindowID ||
		normalized.WindowIndex != existing.WindowIndex || normalized.SelectionFingerprint != existing.SelectionFingerprint ||
		normalized.PlanFingerprint != existing.PlanFingerprint || normalized.DatasetFingerprint != existing.DatasetFingerprint ||
		normalized.StrategyFingerprint != existing.StrategyFingerprint || normalized.EngineVersion != existing.EngineVersion ||
		normalized.MetricVersion != existing.MetricVersion || normalized.ExecutionCostFingerprint != existing.ExecutionCostFingerprint ||
		normalized.SplitFingerprint != existing.SplitFingerprint || normalized.LeakageSafeSplitFingerprint != existing.LeakageSafeSplitFingerprint ||
		normalized.InputFingerprint != existing.InputFingerprint || !normalized.TestStart.Equal(existing.TestRange.Start) ||
		!normalized.TestEnd.Equal(existing.TestRange.End) || normalized.CandleCount != existing.CandleCount ||
		normalized.Fingerprint != existing.Fingerprint {
		return false, fmt.Errorf("%w: normalized execution columns differ from immutable payload", ErrInvalidExperimentRecord)
	}
	return false, nil
}
