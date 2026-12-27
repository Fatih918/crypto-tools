package database

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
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
	if execution.ExperimentID == "" || execution.ID == "" || execution.Fingerprint == "" ||
		createdAt.IsZero() || createdAt.Location() != time.UTC {
		return false, fmt.Errorf("%w: complete execution identity and explicit UTC timestamp are required", ErrInvalidExperimentRecord)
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
	err = tx.QueryRow(ctx, `SELECT execution_payload::text FROM cip.experiment_walk_forward_window_test_executions
		WHERE experiment_id=$1 AND schedule_fingerprint=$2 AND window_id=$3 FOR SHARE`,
		execution.ExperimentID, execution.ScheduleFingerprint, execution.WindowID).Scan(&existingPayload)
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
	return false, nil
}
