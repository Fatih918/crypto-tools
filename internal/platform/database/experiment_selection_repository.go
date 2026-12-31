package database

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Fatih918/crypto-tools/internal/backtest"
	"github.com/Fatih918/crypto-tools/internal/experiment"
	"github.com/jackc/pgx/v5"
)

var (
	ErrSelectionArtifactNotFound = errors.New("experiment selection artifact not found")
	ErrSelectionArtifactConflict = errors.New("experiment already has a different artifact for this selection fingerprint")
)

type ExperimentSelectionRepository struct{ db experimentDB }

func NewExperimentSelectionRepository(db experimentDB) (*ExperimentSelectionRepository, error) {
	if db == nil {
		return nil, errors.New("PostgreSQL database is required")
	}
	return &ExperimentSelectionRepository{db: db}, nil
}

// Store verifies the artifact against the persisted immutable plan and every
// referenced successful M13 result before inserting it. Repeated identical
// writes are idempotent; different artifacts remain append-only history.
func (r *ExperimentSelectionRepository) Store(ctx context.Context, experimentID string, artifact experiment.SelectionArtifact, createdAt time.Time) (bool, error) {
	if r == nil || r.db == nil {
		return false, errors.New("experiment selection repository is not initialized")
	}
	if strings.TrimSpace(experimentID) != experimentID || experimentID == "" ||
		createdAt.IsZero() || createdAt.Location() != time.UTC {
		return false, fmt.Errorf("%w: canonical experiment ID and explicit UTC timestamp are required", ErrInvalidExperimentRecord)
	}
	tx, err := r.db.Begin(ctx)
	if err != nil {
		return false, fmt.Errorf("begin selection artifact persistence: %w", err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()

	var planPayload string
	if err := tx.QueryRow(ctx, `SELECT plan_payload::text FROM cip.experiments
		WHERE experiment_id=$1 FOR SHARE`, experimentID).Scan(&planPayload); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return false, ErrExperimentNotFound
		}
		return false, fmt.Errorf("load persisted experiment plan: %w", err)
	}
	var plan experiment.Plan
	if err := json.Unmarshal([]byte(planPayload), &plan); err != nil {
		return false, fmt.Errorf("decode persisted experiment plan: %w", err)
	}
	if err := experiment.ValidateSelectionArtifact(artifact, plan); err != nil {
		return false, fmt.Errorf("validate selection artifact against persisted plan: %w", err)
	}
	if err := r.validateEvidenceReferences(ctx, tx, artifact); err != nil {
		return false, err
	}
	payload, err := json.Marshal(artifact)
	if err != nil {
		return false, fmt.Errorf("serialize selection artifact: %w", err)
	}
	var selectedTrialID any
	if artifact.Selection.SelectedTrialID != "" {
		selectedTrialID = artifact.Selection.SelectedTrialID
	}
	tag, err := tx.Exec(ctx, `INSERT INTO cip.experiment_selection_artifacts
		(experiment_id, artifact_fingerprint, selection_fingerprint, plan_fingerprint,
		 dataset_fingerprint, leakage_safe_split_fingerprint, selected_trial_id,
		 candidate_count, artifact_schema_version, artifact_payload, created_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10::jsonb,$11)
		ON CONFLICT DO NOTHING`,
		experimentID, artifact.Fingerprint, artifact.Selection.Fingerprint,
		artifact.PlanFingerprint, artifact.DatasetFingerprint,
		artifact.LeakageSafeSplit.Fingerprint, selectedTrialID,
		len(artifact.Candidates), artifact.SchemaVersion, string(payload), createdAt)
	if err != nil {
		return false, fmt.Errorf("insert immutable selection artifact: %w", err)
	}
	if tag.RowsAffected() == 1 {
		if err := tx.Commit(ctx); err != nil {
			return false, fmt.Errorf("commit selection artifact: %w", err)
		}
		return true, nil
	}

	var existingArtifactFingerprint, existingSelectionFingerprint, existingPayload string
	err = tx.QueryRow(ctx, `SELECT artifact_fingerprint, selection_fingerprint, artifact_payload::text
		FROM cip.experiment_selection_artifacts
		WHERE experiment_id=$1 AND (artifact_fingerprint=$2 OR selection_fingerprint=$3)
		FOR SHARE`, experimentID, artifact.Fingerprint, artifact.Selection.Fingerprint).
		Scan(&existingArtifactFingerprint, &existingSelectionFingerprint, &existingPayload)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return false, fmt.Errorf("%w: conflicting immutable selection artifact", ErrSelectionArtifactConflict)
		}
		return false, fmt.Errorf("read existing selection artifact after idempotent insert: %w", err)
	}
	if existingArtifactFingerprint != artifact.Fingerprint ||
		existingSelectionFingerprint != artifact.Selection.Fingerprint {
		return false, ErrSelectionArtifactConflict
	}
	var existing experiment.SelectionArtifact
	if err := json.Unmarshal([]byte(existingPayload), &existing); err != nil {
		return false, fmt.Errorf("decode existing selection artifact: %w", err)
	}
	if err := experiment.ValidateSelectionArtifact(existing, plan); err != nil {
		return false, fmt.Errorf("existing selection artifact failed integrity validation: %w", err)
	}
	if existing.Fingerprint != artifact.Fingerprint {
		return false, ErrSelectionArtifactConflict
	}
	if err := tx.Commit(ctx); err != nil {
		return false, fmt.Errorf("commit idempotent selection artifact lookup: %w", err)
	}
	return false, nil
}

func (r *ExperimentSelectionRepository) Get(ctx context.Context, experimentID, artifactFingerprint string) (experiment.SelectionArtifact, error) {
	if r == nil || r.db == nil {
		return experiment.SelectionArtifact{}, errors.New("experiment selection repository is not initialized")
	}
	if strings.TrimSpace(experimentID) != experimentID || experimentID == "" ||
		strings.TrimSpace(artifactFingerprint) != artifactFingerprint || len(artifactFingerprint) != 64 {
		return experiment.SelectionArtifact{}, fmt.Errorf("%w: canonical experiment ID and artifact fingerprint are required", ErrInvalidExperimentRecord)
	}
	tx, err := r.db.Begin(ctx)
	if err != nil {
		return experiment.SelectionArtifact{}, fmt.Errorf("begin selection artifact read: %w", err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	var planPayload, artifactPayload string
	err = tx.QueryRow(ctx, `SELECT e.plan_payload::text, a.artifact_payload::text
		FROM cip.experiment_selection_artifacts a
		JOIN cip.experiments e ON e.experiment_id=a.experiment_id
		WHERE a.experiment_id=$1 AND a.artifact_fingerprint=$2`,
		experimentID, artifactFingerprint).Scan(&planPayload, &artifactPayload)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return experiment.SelectionArtifact{}, ErrSelectionArtifactNotFound
		}
		return experiment.SelectionArtifact{}, fmt.Errorf("read immutable selection artifact: %w", err)
	}
	var plan experiment.Plan
	if err := json.Unmarshal([]byte(planPayload), &plan); err != nil {
		return experiment.SelectionArtifact{}, fmt.Errorf("decode persisted experiment plan: %w", err)
	}
	var artifact experiment.SelectionArtifact
	if err := json.Unmarshal([]byte(artifactPayload), &artifact); err != nil {
		return experiment.SelectionArtifact{}, fmt.Errorf("decode selection artifact: %w", err)
	}
	if err := experiment.ValidateSelectionArtifact(artifact, plan); err != nil {
		return experiment.SelectionArtifact{}, fmt.Errorf("validate stored selection artifact: %w", err)
	}
	if err := r.validateEvidenceReferences(ctx, tx, artifact); err != nil {
		return experiment.SelectionArtifact{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return experiment.SelectionArtifact{}, fmt.Errorf("commit selection artifact read: %w", err)
	}
	return artifact, nil
}

func (r *ExperimentSelectionRepository) validateEvidenceReferences(ctx context.Context, tx pgx.Tx, artifact experiment.SelectionArtifact) error {
	seenRuns := make(map[string]struct{}, len(artifact.Candidates)*2)
	for _, candidate := range artifact.Candidates {
		for _, reference := range []*experiment.SelectionPartitionReference{candidate.Train, candidate.Validation} {
			if reference == nil {
				continue
			}
			if _, exists := seenRuns[reference.RunID]; exists {
				return fmt.Errorf("%w: M13 run %q is referenced more than once", ErrInvalidExperimentRecord, reference.RunID)
			}
			seenRuns[reference.RunID] = struct{}{}
			var manifestPayload, inputFingerprint, resultFingerprint, status string
			err := tx.QueryRow(ctx, `SELECT r.manifest::text, r.input_fingerprint, rr.result_fingerprint,
				COALESCE((SELECT event.status FROM cip.backtest_run_events event
					WHERE event.run_id=r.run_id ORDER BY event.event_id DESC LIMIT 1),'')
				FROM cip.backtest_runs r
				JOIN cip.backtest_run_results rr ON rr.run_id=r.run_id
				WHERE r.run_id=$1`, reference.RunID).
				Scan(&manifestPayload, &inputFingerprint, &resultFingerprint, &status)
			if err != nil {
				if errors.Is(err, pgx.ErrNoRows) {
					return fmt.Errorf("%w: M13 run/result %q is missing", ErrInvalidExperimentRecord, reference.RunID)
				}
				return fmt.Errorf("read M13 evidence reference %q: %w", reference.RunID, err)
			}
			if status != "succeeded" || inputFingerprint != reference.InputFingerprint ||
				resultFingerprint != reference.ResultFingerprint {
				return fmt.Errorf("%w: M13 run %q status or persisted fingerprints differ from selection evidence", ErrInvalidExperimentRecord, reference.RunID)
			}
			var manifest backtest.BacktestRunManifest
			if err := json.Unmarshal([]byte(manifestPayload), &manifest); err != nil {
				return fmt.Errorf("decode M13 manifest %q: %w", reference.RunID, err)
			}
			actualInputFingerprint, err := backtest.FingerprintBacktestInput(manifest.Input)
			if err != nil || manifest.RunID != reference.RunID ||
				actualInputFingerprint != reference.InputFingerprint ||
				manifest.Input.Dataset.Fingerprint != artifact.DatasetFingerprint ||
				manifest.Input.Range != artifactPartitionRange(artifact.LeakageSafeSplit, reference.Partition) {
				return fmt.Errorf("%w: M13 manifest %q does not match selection partition identity", ErrInvalidExperimentRecord, reference.RunID)
			}
		}
	}
	return nil
}

func artifactPartitionRange(split experiment.LeakageSafeSplit, partition experiment.PartitionName) backtest.EvaluationRange {
	for _, item := range split.Partitions {
		if item.Name == partition {
			return item.UsableRange
		}
	}
	return backtest.EvaluationRange{}
}


// GetForPlan resolves the sole immutable M14 selection artifact for an
// experiment plan. Multiple artifacts are ambiguous for research-wide trial
// accounting and therefore fail closed.
func (r *ExperimentSelectionRepository) GetForPlan(
	ctx context.Context, experimentID, planFingerprint string,
) (experiment.SelectionArtifact, error) {
	if r == nil || r.db == nil || strings.TrimSpace(experimentID) != experimentID ||
		experimentID == "" || !isLowercaseSHA256(planFingerprint) {
		return experiment.SelectionArtifact{}, ErrInvalidExperimentRecord
	}
	queryDB, ok := r.db.(interface {
		Query(context.Context, string, ...any) (pgx.Rows, error)
	})
	if !ok {
		return experiment.SelectionArtifact{}, errors.New("selection repository database does not support row queries")
	}
	rows, err := queryDB.Query(ctx, `SELECT artifact_fingerprint FROM cip.experiment_selection_artifacts
		WHERE experiment_id=$1 AND plan_fingerprint=$2 ORDER BY artifact_fingerprint`, experimentID, planFingerprint)
	if err != nil {
		return experiment.SelectionArtifact{}, fmt.Errorf("list selection artifacts for plan: %w", err)
	}
	defer rows.Close()
	fingerprints := make([]string, 0, 2)
	for rows.Next() {
		var fingerprint string
		if err := rows.Scan(&fingerprint); err != nil {
			return experiment.SelectionArtifact{}, fmt.Errorf("scan selection artifact fingerprint: %w", err)
		}
		fingerprints = append(fingerprints, fingerprint)
		if len(fingerprints) > 1 {
			return experiment.SelectionArtifact{}, fmt.Errorf("%w: multiple selection artifacts exist for the same experiment plan", ErrInvalidExperimentRecord)
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return experiment.SelectionArtifact{}, fmt.Errorf("iterate selection artifacts for plan: %w", err)
	}
	rows.Close()
	if len(fingerprints) == 0 {
		return experiment.SelectionArtifact{}, ErrSelectionArtifactNotFound
	}
	return r.Get(ctx, experimentID, fingerprints[0])
}
