package database

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Fatih918/crypto-tools/internal/experiment"
	"github.com/jackc/pgx/v5"
)

var (
	ErrWalkForwardWindowSelectionNotFound = errors.New("walk-forward window selection not found")
	ErrWalkForwardWindowSelectionConflict = errors.New("walk-forward window already has a different immutable selection")
)

type ExperimentWalkForwardWindowSelectionRepository struct {
	db         experimentDB
	schedules  *ExperimentWalkForwardScheduleRepository
	selections *ExperimentSelectionRepository
}

func NewExperimentWalkForwardWindowSelectionRepository(db experimentDB) (*ExperimentWalkForwardWindowSelectionRepository, error) {
	if db == nil {
		return nil, errors.New("PostgreSQL database is required")
	}
	schedules, err := NewExperimentWalkForwardScheduleRepository(db)
	if err != nil {
		return nil, err
	}
	selections, err := NewExperimentSelectionRepository(db)
	if err != nil {
		return nil, err
	}
	return &ExperimentWalkForwardWindowSelectionRepository{
		db: db, schedules: schedules, selections: selections,
	}, nil
}

// Store persists exactly one verified train/validation selection per canonical
// schedule window. Replays are idempotent; a different selection cannot replace it.
func (r *ExperimentWalkForwardWindowSelectionRepository) Store(
	ctx context.Context,
	experimentID, scheduleFingerprint string,
	artifact experiment.WalkForwardWindowSelection,
	createdAt time.Time,
) (bool, error) {
	if r == nil || r.db == nil {
		return false, errors.New("walk-forward window-selection repository is not initialized")
	}
	if strings.TrimSpace(experimentID) != experimentID || experimentID == "" ||
		!isLowercaseSHA256(scheduleFingerprint) || createdAt.IsZero() || createdAt.Location() != time.UTC {
		return false, fmt.Errorf("%w: canonical experiment ID, schedule SHA-256, and explicit UTC timestamp are required", ErrInvalidExperimentRecord)
	}
	if artifact.ScheduleFingerprint != scheduleFingerprint {
		return false, fmt.Errorf("%w: artifact schedule fingerprint differs from requested schedule", ErrInvalidExperimentRecord)
	}
	schedule, err := r.schedules.Get(ctx, experimentID, scheduleFingerprint)
	if err != nil {
		return false, fmt.Errorf("load persisted canonical walk-forward schedule: %w", err)
	}

	tx, err := r.db.Begin(ctx)
	if err != nil {
		return false, fmt.Errorf("begin walk-forward window-selection persistence: %w", err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()

	var planPayload string
	err = tx.QueryRow(ctx, `SELECT plan_payload::text FROM cip.experiments
		WHERE experiment_id=$1 FOR SHARE`, experimentID).Scan(&planPayload)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, ErrExperimentNotFound
	}
	if err != nil {
		return false, fmt.Errorf("load immutable experiment plan: %w", err)
	}
	var plan experiment.Plan
	if err := json.Unmarshal([]byte(planPayload), &plan); err != nil {
		return false, fmt.Errorf("%w: decode persisted experiment plan: %v", ErrInvalidExperimentRecord, err)
	}
	if err := experiment.ValidatePersistedWalkForwardWindowSelection(artifact, schedule, plan); err != nil {
		return false, fmt.Errorf("%w: validate window selection: %v", ErrInvalidExperimentRecord, err)
	}
	if err := r.selections.validateEvidenceReferences(ctx, tx, artifact.SelectionArtifact); err != nil {
		return false, err
	}

	payload, err := json.Marshal(artifact)
	if err != nil {
		return false, fmt.Errorf("serialize walk-forward window selection: %w", err)
	}
	tag, err := tx.Exec(ctx, `INSERT INTO cip.experiment_walk_forward_window_selections
		(experiment_id, schedule_fingerprint, window_id, window_index,
		 selection_fingerprint, plan_fingerprint, dataset_fingerprint,
		 artifact_schema_version, artifact_payload, created_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9::jsonb,$10)
		ON CONFLICT DO NOTHING`,
		experimentID, scheduleFingerprint, artifact.WindowID, artifact.WindowIndex,
		artifact.Fingerprint, artifact.PlanFingerprint, artifact.Identity.DatasetFingerprint,
		artifact.SchemaVersion, string(payload), createdAt)
	if err != nil {
		return false, fmt.Errorf("insert immutable walk-forward window selection: %w", err)
	}
	if tag.RowsAffected() == 0 {
		var existingPayload, existingSelectionFingerprint, existingPlanFingerprint, existingDatasetFingerprint string
		var existingIndex, existingSchemaVersion int
		err := tx.QueryRow(ctx, `SELECT window_index, selection_fingerprint, plan_fingerprint,
			dataset_fingerprint, artifact_schema_version, artifact_payload::text
			FROM cip.experiment_walk_forward_window_selections
			WHERE experiment_id=$1 AND schedule_fingerprint=$2 AND window_id=$3
			FOR SHARE`, experimentID, scheduleFingerprint, artifact.WindowID).Scan(
			&existingIndex, &existingSelectionFingerprint, &existingPlanFingerprint,
			&existingDatasetFingerprint, &existingSchemaVersion, &existingPayload,
		)
		if errors.Is(err, pgx.ErrNoRows) {
			return false, ErrWalkForwardWindowSelectionConflict
		}
		if err != nil {
			return false, fmt.Errorf("read existing immutable window selection: %w", err)
		}
		var existing experiment.WalkForwardWindowSelection
		if err := json.Unmarshal([]byte(existingPayload), &existing); err != nil {
			return false, fmt.Errorf("%w: decode existing window selection: %v", ErrInvalidExperimentRecord, err)
		}
		if existing.Fingerprint != artifact.Fingerprint {
			return false, ErrWalkForwardWindowSelectionConflict
		}
		if existingIndex != existing.WindowIndex ||
			existingSelectionFingerprint != existing.Fingerprint ||
			existingPlanFingerprint != existing.PlanFingerprint ||
			existingDatasetFingerprint != existing.Identity.DatasetFingerprint ||
			existingSchemaVersion != existing.SchemaVersion {
			return false, fmt.Errorf("%w: normalized window-selection columns differ from immutable payload", ErrInvalidExperimentRecord)
		}
		if err := experiment.ValidatePersistedWalkForwardWindowSelection(existing, schedule, plan); err != nil {
			return false, fmt.Errorf("%w: existing window selection integrity check failed: %v", ErrInvalidExperimentRecord, err)
		}
		if err := r.selections.validateEvidenceReferences(ctx, tx, existing.SelectionArtifact); err != nil {
			return false, err
		}
		if err := tx.Commit(ctx); err != nil {
			return false, fmt.Errorf("commit idempotent window-selection read: %w", err)
		}
		return false, nil
	}
	if err := tx.Commit(ctx); err != nil {
		return false, fmt.Errorf("commit walk-forward window selection: %w", err)
	}
	return true, nil
}

// Get returns a window selection only after revalidating its canonical schedule,
// immutable plan, artifact digest, and referenced successful M13 evidence.
func (r *ExperimentWalkForwardWindowSelectionRepository) Get(
	ctx context.Context,
	experimentID, scheduleFingerprint, windowID string,
) (experiment.WalkForwardWindowSelection, error) {
	if r == nil || r.db == nil {
		return experiment.WalkForwardWindowSelection{}, errors.New("walk-forward window-selection repository is not initialized")
	}
	if strings.TrimSpace(experimentID) != experimentID || experimentID == "" ||
		!isLowercaseSHA256(scheduleFingerprint) || !isLowercaseSHA256(windowID) {
		return experiment.WalkForwardWindowSelection{}, fmt.Errorf("%w: canonical experiment ID and SHA-256 schedule/window identities are required", ErrInvalidExperimentRecord)
	}
	schedule, err := r.schedules.Get(ctx, experimentID, scheduleFingerprint)
	if err != nil {
		return experiment.WalkForwardWindowSelection{}, fmt.Errorf("load persisted canonical walk-forward schedule: %w", err)
	}
	tx, err := r.db.Begin(ctx)
	if err != nil {
		return experiment.WalkForwardWindowSelection{}, fmt.Errorf("begin walk-forward window-selection read: %w", err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()

	var payload, planPayload, storedSelectionFingerprint, storedPlanFingerprint, storedDatasetFingerprint string
	var storedIndex, storedSchemaVersion int
	err = tx.QueryRow(ctx, `SELECT window_index, selection_fingerprint, plan_fingerprint,
		dataset_fingerprint, artifact_schema_version, artifact_payload::text
		FROM cip.experiment_walk_forward_window_selections
		WHERE experiment_id=$1 AND schedule_fingerprint=$2 AND window_id=$3`,
		experimentID, scheduleFingerprint, windowID).Scan(
		&storedIndex, &storedSelectionFingerprint, &storedPlanFingerprint,
		&storedDatasetFingerprint, &storedSchemaVersion, &payload,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return experiment.WalkForwardWindowSelection{}, ErrWalkForwardWindowSelectionNotFound
	}
	if err != nil {
		return experiment.WalkForwardWindowSelection{}, fmt.Errorf("read immutable walk-forward window selection: %w", err)
	}
	if err := tx.QueryRow(ctx, `SELECT plan_payload::text FROM cip.experiments WHERE experiment_id=$1`, experimentID).Scan(&planPayload); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return experiment.WalkForwardWindowSelection{}, ErrExperimentNotFound
		}
		return experiment.WalkForwardWindowSelection{}, fmt.Errorf("read immutable experiment plan: %w", err)
	}
	var artifact experiment.WalkForwardWindowSelection
	if err := json.Unmarshal([]byte(payload), &artifact); err != nil {
		return experiment.WalkForwardWindowSelection{}, fmt.Errorf("%w: decode persisted window selection: %v", ErrInvalidExperimentRecord, err)
	}
	var plan experiment.Plan
	if err := json.Unmarshal([]byte(planPayload), &plan); err != nil {
		return experiment.WalkForwardWindowSelection{}, fmt.Errorf("%w: decode persisted experiment plan: %v", ErrInvalidExperimentRecord, err)
	}
	if artifact.WindowID != windowID || artifact.ScheduleFingerprint != scheduleFingerprint {
		return experiment.WalkForwardWindowSelection{}, fmt.Errorf("%w: persisted window-selection key differs from payload", ErrInvalidExperimentRecord)
	}
	if storedIndex != artifact.WindowIndex ||
		storedSelectionFingerprint != artifact.Fingerprint ||
		storedPlanFingerprint != artifact.PlanFingerprint ||
		storedDatasetFingerprint != artifact.Identity.DatasetFingerprint ||
		storedSchemaVersion != artifact.SchemaVersion {
		return experiment.WalkForwardWindowSelection{}, fmt.Errorf("%w: normalized window-selection columns differ from immutable payload", ErrInvalidExperimentRecord)
	}
	if err := experiment.ValidatePersistedWalkForwardWindowSelection(artifact, schedule, plan); err != nil {
		return experiment.WalkForwardWindowSelection{}, fmt.Errorf("%w: persisted window-selection integrity check failed: %v", ErrInvalidExperimentRecord, err)
	}
	if err := r.selections.validateEvidenceReferences(ctx, tx, artifact.SelectionArtifact); err != nil {
		return experiment.WalkForwardWindowSelection{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return experiment.WalkForwardWindowSelection{}, fmt.Errorf("commit walk-forward window-selection read: %w", err)
	}
	return artifact, nil
}
