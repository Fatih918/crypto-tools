package database

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// LockRunningTrialInTx locks a trial and verifies that its latest running
// attempt is bound to the expected M13 run. Call after locking the queue job
// and before locking the M13 run to preserve queue -> trial -> run ordering.
func (r *ExperimentRepository) LockRunningTrialInTx(
	ctx context.Context,
	tx pgx.Tx,
	experimentID, trialID string,
	ordinal, attempt int,
	runID string,
) error {
	if r == nil || r.db == nil || tx == nil || strings.TrimSpace(experimentID) == "" ||
		strings.TrimSpace(trialID) != trialID || trialID == "" || ordinal < 0 ||
		attempt <= 0 || strings.TrimSpace(runID) != runID || runID == "" {
		return fmt.Errorf("%w: experiment/trial/run IDs and positive ordinal/attempt are required", ErrInvalidExperimentRecord)
	}
	var lockedID string
	if err := tx.QueryRow(ctx, `SELECT trial_id FROM cip.experiment_trials
		WHERE experiment_id=$1 AND trial_id=$2 AND ordinal=$3 FOR UPDATE`,
		experimentID, trialID, ordinal).Scan(&lockedID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrExperimentTrialNotFound
		}
		return fmt.Errorf("lock experiment trial for finalization: %w", err)
	}
	var eventType, boundRunID string
	var currentAttempt int
	if err := tx.QueryRow(ctx, `SELECT event_type, attempt_number, COALESCE(backtest_run_id,'')
		FROM cip.experiment_trial_events WHERE trial_id=$1 ORDER BY event_id DESC LIMIT 1`,
		trialID).Scan(&eventType, &currentAttempt, &boundRunID); err != nil {
		return fmt.Errorf("read latest trial event for finalization: %w", err)
	}
	if eventType != "running" || currentAttempt != attempt || boundRunID != runID {
		return fmt.Errorf("%w: trial latest event is %s attempt %d bound to run %q; expected running attempt %d bound to %q",
			ErrInvalidExperimentRecord, eventType, currentAttempt, boundRunID, attempt, runID)
	}
	return nil
}

// AppendTerminalEventInTx appends a terminal event for the already locked
// running attempt. It never changes prior events and requires a result digest
// for success; failed attempts require an error classification.
func (r *ExperimentRepository) AppendTerminalEventInTx(
	ctx context.Context,
	tx pgx.Tx,
	trialID string,
	attempt int,
	runID, eventType string,
	occurredAt time.Time,
	errorCode, resultFingerprint string,
) error {
	if r == nil || r.db == nil || tx == nil || strings.TrimSpace(trialID) != trialID ||
		trialID == "" || attempt <= 0 || strings.TrimSpace(runID) != runID || runID == "" ||
		occurredAt.IsZero() || occurredAt.Location() != time.UTC {
		return fmt.Errorf("%w: trial/run IDs, positive attempt and explicit UTC timestamp are required", ErrInvalidExperimentRecord)
	}
	if eventType != "succeeded" && eventType != "failed" && eventType != "cancelled" {
		return fmt.Errorf("%w: unsupported terminal trial event %q", ErrInvalidExperimentRecord, eventType)
	}
	if eventType == "succeeded" && (len(resultFingerprint) != 64 || strings.Trim(resultFingerprint, "0123456789abcdef") != "") {
		return fmt.Errorf("%w: successful trial requires a lowercase SHA-256 result fingerprint", ErrInvalidExperimentRecord)
	}
	if eventType == "failed" && strings.TrimSpace(errorCode) == "" {
		return fmt.Errorf("%w: failed trial requires an error code", ErrInvalidExperimentRecord)
	}
	var current string
	var currentAttempt int
	var previousAt time.Time
	var boundRunID string
	if err := tx.QueryRow(ctx, `SELECT event_type, attempt_number, occurred_at, COALESCE(backtest_run_id,'')
		FROM cip.experiment_trial_events WHERE trial_id=$1 ORDER BY event_id DESC LIMIT 1`,
		trialID).Scan(&current, &currentAttempt, &previousAt, &boundRunID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrExperimentTrialNotFound
		}
		return fmt.Errorf("read trial state before terminal append: %w", err)
	}
	if current != "running" || currentAttempt != attempt || boundRunID != runID {
		return fmt.Errorf("%w: terminal event does not match current running attempt", ErrInvalidExperimentRecord)
	}
	if occurredAt.Before(previousAt.UTC()) {
		return fmt.Errorf("%w: terminal timestamp precedes running event", ErrInvalidExperimentRecord)
	}
	_, err := tx.Exec(ctx, `INSERT INTO cip.experiment_trial_events
		(trial_id, attempt_number, event_type, occurred_at, error_code, backtest_run_id, result_fingerprint)
		VALUES ($1,$2,$3,$4,NULLIF($5,''),$6,NULLIF($7,''))`,
		trialID, attempt, eventType, occurredAt, errorCode, runID, resultFingerprint)
	if err != nil {
		return fmt.Errorf("append terminal experiment trial event: %w", err)
	}
	return nil
}

// ResultFingerprintInTx reads the persisted result digest from the caller's
// transaction after StoreInTx has inserted the immutable result envelope.
func (r *BacktestResultRepository) ResultFingerprintInTx(ctx context.Context, tx pgx.Tx, runID string) (string, error) {
	if r == nil || r.db == nil || tx == nil || strings.TrimSpace(runID) != runID || runID == "" {
		return "", fmt.Errorf("%w: result repository, transaction and canonical run ID are required", ErrInvalidBacktestResult)
	}
	var fingerprint string
	if err := tx.QueryRow(ctx, "SELECT result_fingerprint FROM cip.backtest_run_results WHERE run_id=$1", runID).Scan(&fingerprint); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return "", ErrBacktestResultNotFound
		}
		return "", fmt.Errorf("read persisted backtest result fingerprint: %w", err)
	}
	return fingerprint, nil
}
