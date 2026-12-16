package database

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/Fatih918/crypto-tools/internal/experiment"
	"github.com/jackc/pgx/v5"
)

// LockRunningInTx locks the immutable final-test identity and verifies that
// the active lifecycle attempt is bound to the exact frozen selection, trial,
// input fingerprint, and M13 run being finalized.
func (r *ExperimentTestPartitionExecutionRepository) LockRunningInTx(
	ctx context.Context,
	tx pgx.Tx,
	experimentID, executionID string,
	attempt int,
	runID, artifactFingerprint, selectedTrialID, inputFingerprint string,
) error {
	if r == nil || r.db == nil || tx == nil ||
		strings.TrimSpace(experimentID) != experimentID || experimentID == "" ||
		strings.TrimSpace(executionID) != executionID || executionID == "" ||
		attempt <= 0 || strings.TrimSpace(runID) != runID || runID == "" ||
		!isLowercaseSHA256(artifactFingerprint) ||
		strings.TrimSpace(selectedTrialID) != selectedTrialID || selectedTrialID == "" ||
		!isLowercaseSHA256(inputFingerprint) {
		return fmt.Errorf("%w: canonical final-test identity and positive attempt are required", ErrInvalidExperimentRecord)
	}

	var persistedArtifact, persistedTrial, persistedInput string
	err := tx.QueryRow(ctx, `SELECT artifact_fingerprint, selected_trial_id, input_fingerprint
		FROM cip.experiment_test_partition_executions
		WHERE experiment_id=$1 AND test_partition_execution_id=$2
		FOR UPDATE`, experimentID, executionID).Scan(
		&persistedArtifact, &persistedTrial, &persistedInput,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrTestPartitionExecutionNotFound
		}
		return fmt.Errorf("lock immutable final-test execution identity: %w", err)
	}
	if persistedArtifact != artifactFingerprint || persistedTrial != selectedTrialID ||
		persistedInput != inputFingerprint {
		return fmt.Errorf("%w: final-test identity differs from frozen selection or M13 input binding", ErrInvalidExperimentRecord)
	}

	latest, err := r.LatestEventInTx(ctx, tx, experimentID, executionID)
	if err != nil {
		return fmt.Errorf("read latest final-test lifecycle event: %w", err)
	}
	if latest.Type != "running" || latest.AttemptNumber != attempt ||
		latest.BacktestRunID != runID || latest.ErrorCode != "" || latest.ResultFingerprint != "" {
		return fmt.Errorf("%w: latest final-test event is %s attempt %d bound to %q; expected running attempt %d bound to %q",
			ErrInvalidExperimentRecord, latest.Type, latest.AttemptNumber, latest.BacktestRunID, attempt, runID)
	}
	return nil
}

func isLowercaseSHA256(value string) bool {
	return len(value) == 64 && strings.Trim(value, "0123456789abcdef") == ""
}

var _ = experiment.TestPartitionExecutionEvent{}
