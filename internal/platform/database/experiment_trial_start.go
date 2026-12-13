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

// BeginTrialAttemptInTx appends a running trial event and binds it to one M13
// run in the caller's transaction. A worker retry that finds an existing
// running event reuses its run ID rather than creating a second logical run.
func (r *ExperimentRepository) BeginTrialAttemptInTx(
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
	if _, err := tx.Exec(ctx, `INSERT INTO cip.experiment_trial_events
		(trial_id, attempt_number, event_type, occurred_at, backtest_run_id)
		VALUES ($1,$2,'running',$3,$4)`, trialID, nextAttempt, occurredAt, proposedRunID); err != nil {
		return TrialStartDecision{}, fmt.Errorf("append running experiment trial event: %w", err)
	}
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
