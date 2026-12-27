package database

import (
	"context"
	"errors"
	"fmt"

	"github.com/Fatih918/crypto-tools/internal/experiment"
)

// ReconcilePersistedWalkForwardSchedule builds the read model exclusively from
// integrity-verifying immutable repositories. The execution ID listing is an
// index lookup only; every listed artifact is reloaded through its repository.
func ReconcilePersistedWalkForwardSchedule(
	ctx context.Context,
	db experimentDB,
	experimentID, scheduleFingerprint string,
) (experiment.WalkForwardScheduleReconciliation, error) {
	if db == nil {
		return experiment.WalkForwardScheduleReconciliation{}, errors.New("PostgreSQL database is required")
	}
	schedules, err := NewExperimentWalkForwardScheduleRepository(db)
	if err != nil {
		return experiment.WalkForwardScheduleReconciliation{}, err
	}
	selections, err := NewExperimentWalkForwardWindowSelectionRepository(db)
	if err != nil {
		return experiment.WalkForwardScheduleReconciliation{}, err
	}
	executions, err := NewExperimentWalkForwardWindowTestExecutionRepository(db)
	if err != nil {
		return experiment.WalkForwardScheduleReconciliation{}, err
	}
	evidence, err := NewExperimentWalkForwardWindowTestEvidenceRepository(db)
	if err != nil {
		return experiment.WalkForwardScheduleReconciliation{}, err
	}

	schedule, err := schedules.Get(ctx, experimentID, scheduleFingerprint)
	if err != nil {
		return experiment.WalkForwardScheduleReconciliation{}, fmt.Errorf("integrity-read canonical schedule: %w", err)
	}

	selectionArtifacts := make([]experiment.WalkForwardWindowSelection, 0, len(schedule.Windows))
	for _, window := range schedule.Windows {
		artifact, getErr := selections.Get(ctx, experimentID, scheduleFingerprint, window.ID)
		if errors.Is(getErr, ErrWalkForwardWindowSelectionNotFound) {
			continue
		}
		if getErr != nil {
			return experiment.WalkForwardScheduleReconciliation{}, fmt.Errorf("integrity-read selection for window %s: %w", window.ID, getErr)
		}
		selectionArtifacts = append(selectionArtifacts, artifact)
	}

	tx, err := db.Begin(ctx)
	if err != nil {
		return experiment.WalkForwardScheduleReconciliation{}, fmt.Errorf("begin schedule execution listing: %w", err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	rows, err := tx.Query(ctx, `SELECT execution_id FROM cip.experiment_walk_forward_window_test_executions
		WHERE experiment_id=$1 AND schedule_fingerprint=$2 ORDER BY window_index`, experimentID, scheduleFingerprint)
	if err != nil {
		return experiment.WalkForwardScheduleReconciliation{}, fmt.Errorf("list schedule execution references: %w", err)
	}
	executionIDs := make([]string, 0)
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return experiment.WalkForwardScheduleReconciliation{}, fmt.Errorf("scan schedule execution reference: %w", err)
		}
		executionIDs = append(executionIDs, id)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return experiment.WalkForwardScheduleReconciliation{}, fmt.Errorf("iterate schedule execution references: %w", err)
	}
	rows.Close()
	if err := tx.Commit(ctx); err != nil {
		return experiment.WalkForwardScheduleReconciliation{}, fmt.Errorf("commit schedule execution listing: %w", err)
	}

	executionArtifacts := make([]experiment.WalkForwardWindowTestExecution, 0, len(executionIDs))
	lifecycleRecords := make([]experiment.WalkForwardWindowLifecycleRecord, 0)
	evidenceArtifacts := make([]experiment.WalkForwardWindowEvidenceManifest, 0, len(executionIDs))
	for _, id := range executionIDs {
		execution, getErr := executions.Get(ctx, experimentID, scheduleFingerprint, id)
		if getErr != nil {
			return experiment.WalkForwardScheduleReconciliation{}, fmt.Errorf("integrity-read execution %s: %w", id, getErr)
		}
		executionArtifacts = append(executionArtifacts, execution)

		events, eventErr := executions.ListEvents(ctx, id)
		if eventErr != nil && !errors.Is(eventErr, ErrWalkForwardWindowTestExecutionNotFound) {
			return experiment.WalkForwardScheduleReconciliation{}, fmt.Errorf("integrity-read lifecycle for execution %s: %w", id, eventErr)
		}
		for _, event := range events {
			lifecycleRecords = append(lifecycleRecords, experiment.WalkForwardWindowLifecycleRecord{
				ExecutionID: id,
				Event:       event,
			})
		}

		manifest, evidenceErr := evidence.Get(ctx, id)
		if errors.Is(evidenceErr, ErrWalkForwardWindowTestEvidenceNotFound) {
			continue
		}
		if evidenceErr != nil {
			return experiment.WalkForwardScheduleReconciliation{}, fmt.Errorf("integrity-read evidence for execution %s: %w", id, evidenceErr)
		}
		evidenceArtifacts = append(evidenceArtifacts, experiment.WalkForwardWindowEvidenceManifest{
			ExecutionID:          manifest.ExecutionID,
			ExperimentID:         manifest.ExperimentID,
			ScheduleFingerprint:  manifest.ScheduleFingerprint,
			WindowID:             manifest.WindowID,
			SelectionFingerprint: manifest.SelectionFingerprint,
			BacktestRunID:        manifest.BacktestRunID,
			InputFingerprint:     manifest.InputFingerprint,
			ResultFingerprint:    manifest.ResultFingerprint,
			SchemaVersion:        manifest.SchemaVersion,
			SHA256:               manifest.SHA256,
		})
	}

	return experiment.ReconcileWalkForwardSchedule(
		experimentID, schedule, selectionArtifacts, executionArtifacts, lifecycleRecords, evidenceArtifacts,
	)
}
