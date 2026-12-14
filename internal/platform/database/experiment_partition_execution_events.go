package database

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Fatih918/crypto-tools/internal/experiment"
	"github.com/jackc/pgx/v5"
)

// AppendEventInTx appends one lifecycle transition under the partition identity
// row lock. Callers own the transaction so event changes can commit atomically
// with queue and M13 run lifecycle changes.
func (r *ExperimentPartitionExecutionRepository) AppendEventInTx(
	ctx context.Context,
	tx pgx.Tx,
	experimentID, executionID string,
	next experiment.PartitionExecutionEvent,
) error {
	if r == nil || r.db == nil || tx == nil {
		return errors.New("partition execution repository and transaction are required")
	}
	if strings.TrimSpace(experimentID) != experimentID || experimentID == "" ||
		strings.TrimSpace(executionID) != executionID || executionID == "" {
		return fmt.Errorf("%w: canonical experiment and execution IDs are required", ErrInvalidExperimentRecord)
	}
	var persistedID string
	if err := tx.QueryRow(ctx, `SELECT partition_execution_id
		FROM cip.experiment_partition_executions
		WHERE experiment_id=$1 AND partition_execution_id=$2
		FOR UPDATE`, experimentID, executionID).Scan(&persistedID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrPartitionExecutionNotFound
		}
		return fmt.Errorf("lock partition execution lifecycle: %w", err)
	}

	var previous experiment.PartitionExecutionEvent
	err := tx.QueryRow(ctx, `SELECT attempt_number, event_type, occurred_at,
		COALESCE(error_code,''), COALESCE(backtest_run_id,''), COALESCE(result_fingerprint,'')
		FROM cip.experiment_partition_execution_events
		WHERE partition_execution_id=$1 ORDER BY event_id DESC LIMIT 1`,
		executionID).Scan(&previous.AttemptNumber, &previous.Type, &previous.OccurredAt,
		&previous.ErrorCode, &previous.BacktestRunID, &previous.ResultFingerprint)
	var previousPtr *experiment.PartitionExecutionEvent
	if err == nil {
		previousPtr = &previous
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("read latest partition lifecycle event: %w", err)
	}
	if err := experiment.ValidatePartitionEventTransition(previousPtr, next); err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO cip.experiment_partition_execution_events
		(partition_execution_id, attempt_number, event_type, occurred_at, error_code, backtest_run_id, result_fingerprint)
		VALUES ($1,$2,$3,$4,NULLIF($5,''),NULLIF($6,''),NULLIF($7,''))`,
		executionID, next.AttemptNumber, next.Type, next.OccurredAt,
		next.ErrorCode, next.BacktestRunID, next.ResultFingerprint)
	if err != nil {
		return fmt.Errorf("append partition lifecycle event: %w", err)
	}
	return nil
}

// LatestEventInTx returns the current durable partition lifecycle state using
// the caller's transaction. The identity row is locked to serialize concurrent
// event writers.
func (r *ExperimentPartitionExecutionRepository) LatestEventInTx(
	ctx context.Context,
	tx pgx.Tx,
	experimentID, executionID string,
) (experiment.PartitionExecutionEvent, error) {
	if r == nil || r.db == nil || tx == nil {
		return experiment.PartitionExecutionEvent{}, errors.New("partition execution repository and transaction are required")
	}
	var event experiment.PartitionExecutionEvent
	err := tx.QueryRow(ctx, `SELECT ev.attempt_number, ev.event_type, ev.occurred_at,
		COALESCE(ev.error_code,''), COALESCE(ev.backtest_run_id,''), COALESCE(ev.result_fingerprint,'')
		FROM cip.experiment_partition_execution_events ev
		JOIN cip.experiment_partition_executions p USING (partition_execution_id)
		WHERE p.experiment_id=$1 AND p.partition_execution_id=$2
		ORDER BY ev.event_id DESC LIMIT 1`, experimentID, executionID).Scan(
		&event.AttemptNumber, &event.Type, &event.OccurredAt,
		&event.ErrorCode, &event.BacktestRunID, &event.ResultFingerprint)
	if errors.Is(err, pgx.ErrNoRows) {
		return experiment.PartitionExecutionEvent{}, ErrPartitionExecutionNotFound
	}
	if err != nil {
		return experiment.PartitionExecutionEvent{}, fmt.Errorf("read latest partition lifecycle event: %w", err)
	}
	return event, nil
}

var _ = time.UTC
