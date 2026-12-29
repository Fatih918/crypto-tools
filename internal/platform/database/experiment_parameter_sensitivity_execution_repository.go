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

// ExperimentParameterSensitivityExecutionRepository persists the canonical
// per-candidate execution contract before any queue job can reference it.
type ExperimentParameterSensitivityExecutionRepository struct {
	db            experimentDB
	sensitivities *ExperimentParameterSensitivityRepository
	plans         *ExperimentRepository
}

func NewExperimentParameterSensitivityExecutionRepository(db experimentDB) (*ExperimentParameterSensitivityExecutionRepository, error) {
	if db == nil {
		return nil, errors.New("PostgreSQL database is required")
	}
	sensitivities, err := NewExperimentParameterSensitivityRepository(db)
	if err != nil {
		return nil, err
	}
	plans, err := NewExperimentRepository(db)
	if err != nil {
		return nil, err
	}
	return &ExperimentParameterSensitivityExecutionRepository{db: db, sensitivities: sensitivities, plans: plans}, nil
}

func (r *ExperimentParameterSensitivityExecutionRepository) StoreManifest(
	ctx context.Context,
	experimentID string,
	sensitivity experiment.ParameterSensitivityPlan,
	parent experiment.Plan,
	manifest experiment.SensitivityCandidateExecutionManifest,
	createdAt time.Time,
) (bool, error) {
	if r == nil || r.db == nil || r.sensitivities == nil || r.plans == nil {
		return false, errors.New("sensitivity execution repository is not initialized")
	}
	if strings.TrimSpace(experimentID) != experimentID || experimentID == "" || createdAt.IsZero() || createdAt.Location() != time.UTC {
		return false, fmt.Errorf("%w: canonical experiment ID and UTC timestamp are required", ErrInvalidSensitivityRecord)
	}
	if err := experiment.ValidateSensitivityCandidateExecutionManifest(manifest, sensitivity, parent); err != nil {
		return false, fmt.Errorf("%w: candidate execution manifest: %v", ErrInvalidSensitivityRecord, err)
	}
	encoded, err := json.Marshal(manifest)
	if err != nil {
		return false, fmt.Errorf("encode sensitivity execution manifest: %w", err)
	}
	canonical, err := canonicalSensitivityJSON(ctx, r.db, encoded)
	if err != nil {
		return false, err
	}
	digest := sensitivityDigest(canonical)
	tx, err := r.db.Begin(ctx)
	if err != nil {
		return false, fmt.Errorf("begin sensitivity execution manifest store: %w", err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	tag, err := tx.Exec(ctx, `INSERT INTO cip.experiment_parameter_sensitivity_execution_manifests
		(experiment_id,sensitivity_fingerprint,candidate_id,execution_id,manifest_fingerprint,input_fingerprint,
		 schema_version,manifest_payload,manifest_sha256,created_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8::jsonb,$9,$10) ON CONFLICT DO NOTHING`,
		experimentID, manifest.SensitivityFingerprint, manifest.CandidateID, manifest.ExecutionID,
		manifest.Fingerprint, manifest.InputFingerprint, manifest.SchemaVersion, canonical, digest, createdAt)
	if err != nil {
		return false, fmt.Errorf("insert immutable candidate execution manifest: %w", err)
	}
	if tag.RowsAffected() == 0 {
		var existing, existingDigest string
		err := tx.QueryRow(ctx, `SELECT manifest_payload::text,manifest_sha256
			FROM cip.experiment_parameter_sensitivity_execution_manifests
			WHERE experiment_id=$1 AND sensitivity_fingerprint=$2 AND candidate_id=$3 FOR SHARE`,
			experimentID, manifest.SensitivityFingerprint, manifest.CandidateID).Scan(&existing, &existingDigest)
		if errors.Is(err, pgx.ErrNoRows) {
			return false, ErrSensitivityPlanConflict
		}
		if err != nil {
			return false, fmt.Errorf("read existing candidate execution manifest: %w", err)
		}
		if sensitivityDigest(existing) != existingDigest || existingDigest != digest || existing != canonical {
			return false, ErrSensitivityPlanConflict
		}
		if err := tx.Commit(ctx); err != nil {
			return false, fmt.Errorf("commit candidate execution manifest replay: %w", err)
		}
		if _, err := r.GetManifest(ctx, experimentID, manifest.SensitivityFingerprint, manifest.CandidateID, sensitivity, parent); err != nil {
			return false, fmt.Errorf("verify candidate execution manifest replay: %w", err)
		}
		return false, nil
	}
	if err := tx.Commit(ctx); err != nil {
		return false, fmt.Errorf("commit candidate execution manifest: %w", err)
	}
	return true, nil
}

// GetManifest verifies both the immutable JSONB envelope and its canonical
// reconstruction from the persisted sensitivity plan and parent experiment.
func (r *ExperimentParameterSensitivityExecutionRepository) GetManifest(
	ctx context.Context,
	experimentID, sensitivityFingerprint, candidateID string,
	sensitivity experiment.ParameterSensitivityPlan,
	parent experiment.Plan,
) (experiment.SensitivityCandidateExecutionManifest, error) {
	if r == nil || r.db == nil || strings.TrimSpace(experimentID) != experimentID || experimentID == "" ||
		len(sensitivityFingerprint) != 64 || strings.TrimSpace(candidateID) != candidateID || candidateID == "" {
		return experiment.SensitivityCandidateExecutionManifest{}, ErrInvalidSensitivityRecord
	}
	var payload, digest, executionID, manifestFingerprint, inputFingerprint string
	var schema int
	err := r.db.QueryRow(ctx, `SELECT manifest_payload::text,manifest_sha256,execution_id,manifest_fingerprint,
		input_fingerprint,schema_version FROM cip.experiment_parameter_sensitivity_execution_manifests
		WHERE experiment_id=$1 AND sensitivity_fingerprint=$2 AND candidate_id=$3`,
		experimentID, sensitivityFingerprint, candidateID).Scan(&payload, &digest, &executionID, &manifestFingerprint, &inputFingerprint, &schema)
	if errors.Is(err, pgx.ErrNoRows) {
		return experiment.SensitivityCandidateExecutionManifest{}, ErrSensitivityPlanNotFound
	}
	if err != nil {
		return experiment.SensitivityCandidateExecutionManifest{}, fmt.Errorf("read candidate execution manifest: %w", err)
	}
	if sensitivityDigest(payload) != digest {
		return experiment.SensitivityCandidateExecutionManifest{}, fmt.Errorf("%w: execution manifest JSONB digest mismatch", ErrInvalidSensitivityRecord)
	}
	var manifest experiment.SensitivityCandidateExecutionManifest
	if err := json.Unmarshal([]byte(payload), &manifest); err != nil {
		return experiment.SensitivityCandidateExecutionManifest{}, fmt.Errorf("%w: decode execution manifest: %v", ErrInvalidSensitivityRecord, err)
	}
	if manifest.ExecutionID != executionID || manifest.Fingerprint != manifestFingerprint ||
		manifest.InputFingerprint != inputFingerprint || manifest.SchemaVersion != schema ||
		manifest.SensitivityFingerprint != sensitivityFingerprint || manifest.CandidateID != candidateID {
		return experiment.SensitivityCandidateExecutionManifest{}, fmt.Errorf("%w: normalized execution manifest columns differ from payload", ErrInvalidSensitivityRecord)
	}
	expected, err := experiment.BuildSensitivityCandidateExecutionManifest(sensitivity, parent, manifest.CandidateOrdinal)
	if err != nil {
		return experiment.SensitivityCandidateExecutionManifest{}, fmt.Errorf("%w: rebuild canonical execution manifest: %v", ErrInvalidSensitivityRecord, err)
	}
	if expected.ExecutionID != executionID || expected.Fingerprint != manifestFingerprint ||
		expected.InputFingerprint != inputFingerprint || expected.SchemaVersion != schema ||
		expected.SensitivityFingerprint != sensitivityFingerprint || expected.CandidateID != candidateID {
		return experiment.SensitivityCandidateExecutionManifest{}, fmt.Errorf("%w: execution manifest columns differ from canonical source", ErrInvalidSensitivityRecord)
	}
	expectedPayload, err := json.Marshal(expected)
	if err != nil {
		return experiment.SensitivityCandidateExecutionManifest{}, fmt.Errorf("%w: encode canonical execution manifest: %v", ErrInvalidSensitivityRecord, err)
	}
	expectedCanonical, err := canonicalSensitivityJSON(ctx, r.db, expectedPayload)
	if err != nil {
		return experiment.SensitivityCandidateExecutionManifest{}, fmt.Errorf("%w: canonicalize rebuilt execution manifest: %v", ErrInvalidSensitivityRecord, err)
	}
	if payload != expectedCanonical {
		return experiment.SensitivityCandidateExecutionManifest{}, fmt.Errorf("%w: stored execution manifest payload differs from canonical source", ErrInvalidSensitivityRecord)
	}
	// Return the source-rebuilt value rather than the JSONB-decoded value.
	// PostgreSQL JSONB normalizes numeric spellings inside embedded raw JSON;
	// the manifest fingerprint was computed over the original canonical M13
	// input and must not be recomputed from that normalized representation.
	return expected, nil
}
