package database

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"time"

	"github.com/Fatih918/crypto-tools/internal/experiment"
	"github.com/jackc/pgx/v5"
)

var (
	ErrExecutionStressEvidenceNotFound = errors.New("execution stress evidence not found")
	ErrExecutionStressEvidenceConflict = errors.New("execution stress evidence conflicts with immutable artifact")
	ErrInvalidExecutionStressEvidence  = errors.New("invalid execution stress evidence")
)

type ExperimentExecutionStressEvidenceRepository struct{ db experimentDB }

func NewExperimentExecutionStressEvidenceRepository(db experimentDB) (*ExperimentExecutionStressEvidenceRepository, error) {
	if db == nil {
		return nil, errors.New("PostgreSQL database is required")
	}
	return &ExperimentExecutionStressEvidenceRepository{db: db}, nil
}

func (r *ExperimentExecutionStressEvidenceRepository) Store(
	ctx context.Context, artifact experiment.ExecutionStressEvidenceArtifact, createdAt time.Time,
) (bool, error) {
	if r == nil || r.db == nil || createdAt.IsZero() || createdAt.Location() != time.UTC ||
		strings.TrimSpace(artifact.ExperimentID) != artifact.ExperimentID || artifact.ExperimentID == "" {
		return false, ErrInvalidExecutionStressEvidence
	}
	if err := artifact.Validate(); err != nil {
		return false, fmt.Errorf("%w: %v", ErrInvalidExecutionStressEvidence, err)
	}
	payload, err := json.Marshal(artifact)
	if err != nil {
		return false, fmt.Errorf("encode execution stress evidence: %w", err)
	}
	tx, err := r.db.Begin(ctx)
	if err != nil {
		return false, fmt.Errorf("begin execution stress evidence store: %w", err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	canonical, err := canonicalValidationJSON(ctx, tx, payload)
	if err != nil {
		return false, err
	}
	digest := validationDigest(canonical)
	tag, err := tx.Exec(ctx, `INSERT INTO cip.experiment_execution_stress_evidence
		(experiment_id,plan_fingerprint,baseline_run_id,artifact_schema_version,artifact_fingerprint,artifact_payload,artifact_sha256,created_at)
		VALUES($1,$2,$3,$4,$5,$6::jsonb,$7,$8) ON CONFLICT DO NOTHING`,
		artifact.ExperimentID, artifact.Plan.Fingerprint, artifact.Plan.BaselineRunID,
		artifact.SchemaVersion, artifact.Fingerprint, canonical, digest, createdAt)
	if err != nil {
		return false, fmt.Errorf("insert immutable execution stress evidence: %w", err)
	}
	if tag.RowsAffected() == 1 {
		for ordinal, scenario := range artifact.Scenarios {
			if _, err := tx.Exec(ctx, `INSERT INTO cip.experiment_execution_stress_evidence_scenarios
				(experiment_id,plan_fingerprint,ordinal,scenario_id,run_id) VALUES($1,$2,$3,$4,$5)`,
				artifact.ExperimentID, artifact.Plan.Fingerprint, ordinal, scenario.ID, scenario.RunID); err != nil {
				return false, fmt.Errorf("insert normalized stress scenario %s: %w", scenario.ID, err)
			}
		}
		if err := tx.Commit(ctx); err != nil {
			return false, fmt.Errorf("commit execution stress evidence: %w", err)
		}
		return true, nil
	}
	var existing, existingDigest, fingerprint string
	var schema int
	err = tx.QueryRow(ctx, `SELECT artifact_payload::text,artifact_sha256,artifact_fingerprint,artifact_schema_version
		FROM cip.experiment_execution_stress_evidence WHERE experiment_id=$1 AND plan_fingerprint=$2 FOR SHARE`,
		artifact.ExperimentID, artifact.Plan.Fingerprint).Scan(&existing, &existingDigest, &fingerprint, &schema)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, ErrExecutionStressEvidenceConflict
	}
	if err != nil {
		return false, fmt.Errorf("read existing stress evidence: %w", err)
	}
	if validationDigest(existing) != existingDigest || existingDigest != digest || existing != canonical ||
		fingerprint != artifact.Fingerprint || schema != artifact.SchemaVersion {
		return false, ErrExecutionStressEvidenceConflict
	}
	if err := tx.Commit(ctx); err != nil {
		return false, fmt.Errorf("commit stress evidence replay: %w", err)
	}
	verified, err := r.Get(ctx, artifact.ExperimentID, artifact.Plan.Fingerprint)
	if err != nil || !reflect.DeepEqual(verified, artifact) {
		return false, ErrExecutionStressEvidenceConflict
	}
	return false, nil
}

// GetByBaselineRun resolves a stress artifact only when the protocol final-test
// baseline has exactly one persisted stress plan. Multiple plans are ambiguous;
// callers must not silently choose whichever artifact was written last.
func (r *ExperimentExecutionStressEvidenceRepository) GetByBaselineRun(
	ctx context.Context, experimentID, baselineRunID string,
) (experiment.ExecutionStressEvidenceArtifact, error) {
	if r == nil || r.db == nil || strings.TrimSpace(experimentID) != experimentID || experimentID == "" ||
		strings.TrimSpace(baselineRunID) != baselineRunID || baselineRunID == "" {
		return experiment.ExecutionStressEvidenceArtifact{}, ErrInvalidExecutionStressEvidence
	}
	var count int
	var planFingerprint string
	if err := r.db.QueryRow(ctx, `SELECT COUNT(*), COALESCE(MIN(plan_fingerprint)::text, '')
		FROM cip.experiment_execution_stress_evidence
		WHERE experiment_id=$1 AND baseline_run_id=$2`, experimentID, baselineRunID).Scan(&count, &planFingerprint); err != nil {
		return experiment.ExecutionStressEvidenceArtifact{}, fmt.Errorf("resolve stress plan for final-test baseline: %w", err)
	}
	if count == 0 {
		return experiment.ExecutionStressEvidenceArtifact{}, ErrExecutionStressEvidenceNotFound
	}
	if count != 1 || planFingerprint == "" {
		return experiment.ExecutionStressEvidenceArtifact{}, fmt.Errorf("%w: multiple stress plans reference the same final-test baseline", ErrInvalidExecutionStressEvidence)
	}
	return r.Get(ctx, experimentID, planFingerprint)
}

// GetByArtifactFingerprint resolves the exact immutable artifact referenced by
// a report; it never chooses a plan based on creation time.
func (r *ExperimentExecutionStressEvidenceRepository) GetByArtifactFingerprint(
	ctx context.Context, experimentID, artifactFingerprint string,
) (experiment.ExecutionStressEvidenceArtifact, error) {
	if r == nil || r.db == nil || strings.TrimSpace(experimentID) != experimentID || experimentID == "" ||
		!validValidationRecordKey(experimentID, artifactFingerprint) {
		return experiment.ExecutionStressEvidenceArtifact{}, ErrInvalidExecutionStressEvidence
	}
	var count int
	var planFingerprint string
	if err := r.db.QueryRow(ctx, `SELECT COUNT(*), COALESCE(MIN(plan_fingerprint)::text, '')
		FROM cip.experiment_execution_stress_evidence
		WHERE experiment_id=$1 AND artifact_fingerprint=$2`, experimentID, artifactFingerprint).Scan(&count, &planFingerprint); err != nil {
		return experiment.ExecutionStressEvidenceArtifact{}, fmt.Errorf("resolve stress artifact fingerprint: %w", err)
	}
	if count == 0 {
		return experiment.ExecutionStressEvidenceArtifact{}, ErrExecutionStressEvidenceNotFound
	}
	if count != 1 || planFingerprint == "" {
		return experiment.ExecutionStressEvidenceArtifact{}, ErrInvalidExecutionStressEvidence
	}
	return r.Get(ctx, experimentID, planFingerprint)
}

func (r *ExperimentExecutionStressEvidenceRepository) Get(
	ctx context.Context, experimentID, planFingerprint string,
) (experiment.ExecutionStressEvidenceArtifact, error) {
	if r == nil || r.db == nil || strings.TrimSpace(experimentID) != experimentID || experimentID == "" ||
		!validValidationRecordKey(experimentID, planFingerprint) {
		return experiment.ExecutionStressEvidenceArtifact{}, ErrInvalidExecutionStressEvidence
	}
	var payload, digest, baselineRunID, fingerprint string
	var schema int
	err := r.db.QueryRow(ctx, `SELECT artifact_payload::text,artifact_sha256,baseline_run_id,artifact_fingerprint,artifact_schema_version
		FROM cip.experiment_execution_stress_evidence WHERE experiment_id=$1 AND plan_fingerprint=$2`,
		experimentID, planFingerprint).Scan(&payload, &digest, &baselineRunID, &fingerprint, &schema)
	if errors.Is(err, pgx.ErrNoRows) {
		return experiment.ExecutionStressEvidenceArtifact{}, ErrExecutionStressEvidenceNotFound
	}
	if err != nil {
		return experiment.ExecutionStressEvidenceArtifact{}, fmt.Errorf("read execution stress evidence: %w", err)
	}
	if validationDigest(payload) != digest {
		return experiment.ExecutionStressEvidenceArtifact{}, fmt.Errorf("%w: JSONB digest mismatch", ErrInvalidExecutionStressEvidence)
	}
	var artifact experiment.ExecutionStressEvidenceArtifact
	if err := strictJSON([]byte(payload), &artifact); err != nil {
		return artifact, fmt.Errorf("%w: decode payload: %v", ErrInvalidExecutionStressEvidence, err)
	}
	if err := artifact.Validate(); err != nil {
		return artifact, fmt.Errorf("%w: %v", ErrInvalidExecutionStressEvidence, err)
	}
	if artifact.ExperimentID != experimentID || artifact.Plan.Fingerprint != planFingerprint ||
		artifact.Plan.BaselineRunID != baselineRunID || artifact.Fingerprint != fingerprint || artifact.SchemaVersion != schema {
		return experiment.ExecutionStressEvidenceArtifact{}, fmt.Errorf("%w: normalized columns differ from payload", ErrInvalidExecutionStressEvidence)
	}
	tx, err := r.db.Begin(ctx)
	if err != nil {
		return experiment.ExecutionStressEvidenceArtifact{}, fmt.Errorf("begin normalized scenario read: %w", err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	rows, err := tx.Query(ctx, `SELECT ordinal,scenario_id,run_id FROM cip.experiment_execution_stress_evidence_scenarios
		WHERE experiment_id=$1 AND plan_fingerprint=$2 ORDER BY ordinal`, experimentID, planFingerprint)
	if err != nil {
		return experiment.ExecutionStressEvidenceArtifact{}, fmt.Errorf("read normalized stress scenarios: %w", err)
	}
	defer rows.Close()
	ordinal := 0
	for rows.Next() {
		var storedOrdinal int
		var scenarioID, runID string
		if err := rows.Scan(&storedOrdinal, &scenarioID, &runID); err != nil {
			return experiment.ExecutionStressEvidenceArtifact{}, fmt.Errorf("scan normalized stress scenario: %w", err)
		}
		if ordinal >= len(artifact.Scenarios) || storedOrdinal != ordinal ||
			scenarioID != artifact.Scenarios[ordinal].ID || runID != artifact.Scenarios[ordinal].RunID {
			return experiment.ExecutionStressEvidenceArtifact{}, fmt.Errorf("%w: normalized scenario rows differ from payload", ErrInvalidExecutionStressEvidence)
		}
		ordinal++
	}
	if err := rows.Err(); err != nil {
		return experiment.ExecutionStressEvidenceArtifact{}, fmt.Errorf("iterate normalized stress scenarios: %w", err)
	}
	rows.Close()
	if ordinal != len(artifact.Scenarios) {
		return experiment.ExecutionStressEvidenceArtifact{}, fmt.Errorf("%w: normalized scenario row count differs from payload", ErrInvalidExecutionStressEvidence)
	}
	if err := tx.Commit(ctx); err != nil {
		return experiment.ExecutionStressEvidenceArtifact{}, fmt.Errorf("commit normalized scenario read: %w", err)
	}
	return artifact, nil
}
