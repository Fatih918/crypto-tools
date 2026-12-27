package database

import (
	"context"
	"errors"
	"fmt"

	"github.com/Fatih918/crypto-tools/internal/experiment"
)

// ListEvents returns the complete append-only lifecycle chain after validating
// every transition. The caller must not infer state from the latest row alone.
func (r *ExperimentWalkForwardWindowTestExecutionRepository) ListEvents(
	ctx context.Context, executionID string,
) ([]experiment.WalkForwardWindowTestExecutionEvent, error) {
	if r == nil || r.db == nil || executionID == "" {
		return nil, errors.New("initialized execution repository and execution ID are required")
	}
	rows, err := r.db.Query(ctx, `SELECT attempt_number, event_type, occurred_at,
		COALESCE(error_code,''), COALESCE(backtest_run_id,''), COALESCE(result_fingerprint,'')
		FROM cip.experiment_walk_forward_window_test_execution_events
		WHERE execution_id=$1 ORDER BY event_id`, executionID)
	if err != nil {
		return nil, fmt.Errorf("query walk-forward execution lifecycle: %w", err)
	}
	defer rows.Close()
	events := make([]experiment.WalkForwardWindowTestExecutionEvent, 0)
	var previous *experiment.WalkForwardWindowTestExecutionEvent
	for rows.Next() {
		var event experiment.WalkForwardWindowTestExecutionEvent
		if err := rows.Scan(&event.AttemptNumber, &event.Type, &event.OccurredAt,
			&event.ErrorCode, &event.BacktestRunID, &event.ResultFingerprint); err != nil {
			return nil, fmt.Errorf("scan walk-forward execution lifecycle: %w", err)
		}
		if err := experiment.ValidateWalkForwardWindowTestExecutionEventTransition(previous, event); err != nil {
			return nil, fmt.Errorf("%w: invalid lifecycle chain: %v", ErrInvalidExperimentRecord, err)
		}
		copy := event
		previous = &copy
		events = append(events, event)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate walk-forward execution lifecycle: %w", err)
	}
	if len(events) == 0 {
		return nil, ErrWalkForwardWindowTestExecutionNotFound
	}
	return events, nil
}
