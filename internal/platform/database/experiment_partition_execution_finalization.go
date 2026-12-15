package database

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
)

// LockRunningInTx locks the immutable partition identity before any M13 run
// rows are touched and verifies the exact active attempt/run binding.
func (r *ExperimentPartitionExecutionRepository) LockRunningInTx(
	ctx context.Context,
	tx pgx.Tx,
	experimentID, executionID string,
	attempt int,
	runID string,
) error {
	if r == nil || r.db == nil || tx == nil ||
		strings.TrimSpace(experimentID) != experimentID || experimentID == "" ||
		strings.TrimSpace(executionID) != executionID || executionID == "" ||
		attempt <= 0 || strings.TrimSpace(runID) != runID || runID == "" {
		return fmt.Errorf("%w: canonical experiment/execution/run IDs and positive attempt are required", ErrInvalidExperimentRecord)
	}
	var persistedID string
	if err := tx.QueryRow(ctx, `SELECT partition_execution_id
		FROM cip.experiment_partition_executions
		WHERE experiment_id=$1 AND partition_execution_id=$2
		FOR UPDATE`, experimentID, executionID).Scan(&persistedID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrPartitionExecutionNotFound
		}
		return fmt.Errorf("lock partition execution for finalization: %w", err)
	}
	var eventType, boundRunID string
	var currentAttempt int
	if err := tx.QueryRow(ctx, `SELECT event_type, attempt_number, COALESCE(backtest_run_id,'')
		FROM cip.experiment_partition_execution_events
		WHERE partition_execution_id=$1 ORDER BY event_id DESC LIMIT 1`,
		executionID).Scan(&eventType, &currentAttempt, &boundRunID); err != nil {
		return fmt.Errorf("read latest partition event for finalization: %w", err)
	}
	if eventType != "running" || currentAttempt != attempt || boundRunID != runID {
		return fmt.Errorf("%w: partition latest event is %s attempt %d bound to run %q; expected running attempt %d bound to %q",
			ErrInvalidExperimentRecord, eventType, currentAttempt, boundRunID, attempt, runID)
	}
	return nil
}
