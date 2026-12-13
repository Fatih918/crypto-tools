package database

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

type TrialStartDecision struct {
	BacktestRunID string
	AttemptNumber int
	Created       bool
}

// ResolveTrialAttemptInTx locks the trial and determines whether this delivery
// must create a new M13 run or reuse the run already bound to a running attempt.
// The caller must insert a new M13 run before appending its trial event because
// experiment_trial_events.backtest_run_id has a foreign key to backtest_runs.
func (r *ExperimentRepository) ResolveTrialAttemptInTx(
	ctx context.Context,
	tx pgx.Tx,
	experimentID, trialID string,
	ordinal int,
	proposedRunID string,
	occurredAt time.Time,
) (TrialStartDecision, error) {
	if r == nil || r.db == nil || tx == nil {
		return TrialStartDecision{}, errors.New("experiment repository and transaction are required")
	}
	if strings.TrimSpace(experimentID) == "" || strings.TrimSpace(trialID) != trialID ||
		trialID == "" || strings.TrimSpace(proposedRunID) != proposedRunID || proposedRunID == "" ||
		ordinal < 0 || occurredAt.IsZero() || occurredAt.Location() != time.UTC {
		return TrialStartDecision{}, fmt.Errorf("%w: canonical experiment/trial/run IDs, ordinal and explicit UTC timestamp are required", ErrInvalidExperimentRecord)
	}

	var lockedTrialID string
	if err := tx.QueryRow(ctx, `SELECT trial_id FROM cip.experiment_trials
		WHERE experiment_id=$1 AND trial_id=$2 AND ordinal=$3 FOR UPDATE`,
		experimentID, trialID, ordinal).Scan(&lockedTrialID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return TrialStartDecision{}, ErrExperimentTrialNotFound
		}
		return TrialStartDecision{}, fmt.Errorf("lock experiment trial: %w", err)
	}

	var current string
	var previousAttempt int
	var previousAt time.Time
	var existingRunID string
	if err := tx.QueryRow(ctx, `SELECT event_type, attempt_number, occurred_at, COALESCE(backtest_run_id,'')
		FROM cip.experiment_trial_events WHERE trial_id=$1 ORDER BY event_id DESC LIMIT 1`,
		trialID).Scan(&current, &previousAttempt, &previousAt, &existingRunID); err != nil {
		return TrialStartDecision{}, fmt.Errorf("read latest experiment trial event: %w", err)
	}
	if occurredAt.Before(previousAt.UTC()) {
		return TrialStartDecision{}, fmt.Errorf("%w: trial event timestamp precedes prior event", ErrInvalidExperimentRecord)
	}

	switch current {
	case "running":
		if existingRunID == "" || previousAttempt <= 0 {
			return TrialStartDecision{}, fmt.Errorf("%w: running trial has no bound M13 run", ErrInvalidExperimentRecord)
		}
		return TrialStartDecision{
			BacktestRunID: existingRunID,
			AttemptNumber: previousAttempt,
			Created:       false,
		}, nil
	case "queued":
		if previousAttempt != 0 {
			return TrialStartDecision{}, fmt.Errorf("%w: queued trial has non-zero attempt history", ErrInvalidExperimentRecord)
		}
		previousAttempt = 0
	case "failed":
		// A retry starts a new auditable trial attempt.
	default:
		return TrialStartDecision{}, fmt.Errorf("%w: trial in state %q cannot start", ErrInvalidExperimentRecord, current)
	}

	nextAttempt := previousAttempt + 1

	return TrialStartDecision{
		BacktestRunID: proposedRunID,
		AttemptNumber: nextAttempt,
		Created:       true,
	}, nil
}


// AssertBacktestRunInputFingerprintInTx verifies that a trial's existing M13
// run is bound to the exact reconstructed input before a retry reuses it.
func (r *BacktestRunRepository) AssertInputFingerprintInTx(
	ctx context.Context,
	tx pgx.Tx,
	runID, expectedFingerprint string,
) error {
	if r == nil || r.db == nil || tx == nil || strings.TrimSpace(runID) != runID ||
		runID == "" || len(expectedFingerprint) != 64 {
		return fmt.Errorf("%w: run ID, fingerprint and transaction are required", ErrInvalidBacktestRun)
	}
	var actual string
	if err := tx.QueryRow(ctx, `SELECT input_fingerprint FROM cip.backtest_runs
		WHERE run_id=$1 FOR UPDATE`, runID).Scan(&actual); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrBacktestRunNotFound
		}
		return fmt.Errorf("read M13 run input fingerprint: %w", err)
	}
	if actual != expectedFingerprint {
		return fmt.Errorf("%w: existing M13 run input fingerprint differs from reconstructed trial input", ErrInvalidBacktestRun)
	}
	return nil
}


// AppendRunningTrialEventInTx records the newly created M13 run after its
// manifest row exists, satisfying the event's foreign-key constraint. The
// trial row lock acquired by ResolveTrialAttemptInTx is held until transaction
// completion, so no competing worker can change the decision in between.
func (r *ExperimentRepository) AppendRunningTrialEventInTx(
	ctx context.Context,
	tx pgx.Tx,
	trialID string,
	attemptNumber int,
	runID string,
	occurredAt time.Time,
) error {
	if r == nil || r.db == nil || tx == nil || strings.TrimSpace(trialID) != trialID ||
		trialID == "" || strings.TrimSpace(runID) != runID || runID == "" ||
		attemptNumber <= 0 || occurredAt.IsZero() || occurredAt.Location() != time.UTC {
		return fmt.Errorf("%w: trial/run IDs, positive attempt and explicit UTC timestamp are required", ErrInvalidExperimentRecord)
	}
	var current string
	var previousAttempt int
	var previousAt time.Time
	if err := tx.QueryRow(ctx, `SELECT event_type, attempt_number, occurred_at
		FROM cip.experiment_trial_events WHERE trial_id=$1 ORDER BY event_id DESC LIMIT 1`,
		trialID).Scan(&current, &previousAttempt, &previousAt); err != nil {
		return fmt.Errorf("read locked trial lifecycle before running append: %w", err)
	}
	if occurredAt.Before(previousAt.UTC()) {
		return fmt.Errorf("%w: trial event timestamp precedes prior event", ErrInvalidExperimentRecord)
	}
	valid := (current == "queued" && previousAttempt == 0 && attemptNumber == 1) ||
		(current == "failed" && attemptNumber == previousAttempt+1)
	if !valid {
		return fmt.Errorf("%w: trial changed before running event append (%s, attempt %d)", ErrInvalidExperimentRecord, current, previousAttempt)
	}
	if _, err := tx.Exec(ctx, `INSERT INTO cip.experiment_trial_events
		(trial_id, attempt_number, event_type, occurred_at, backtest_run_id)
		VALUES ($1,$2,'running',$3,$4)`, trialID, attemptNumber, occurredAt, runID); err != nil {
		return fmt.Errorf("append running experiment trial event: %w", err)
	}
	return nil
}
