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
	"github.com/Fatih918/crypto-tools/internal/strategy"
	"github.com/jackc/pgx/v5"
)

var (
	ErrSensitivitySampleEvidenceNotFound = errors.New("sensitivity candidate sample evidence not found")
	ErrSensitivitySampleEvidenceConflict = errors.New("sensitivity candidate already has different sample evidence")
	ErrInvalidSensitivitySampleEvidence  = errors.New("invalid sensitivity candidate sample evidence")
)

// ExperimentParameterSensitivitySampleEvidenceRepository persists evidence
// reconstructed from the immutable candidate execution, terminal lifecycle,
// and integrity-verified M13 result. The caller cannot supply sample counts.
type ExperimentParameterSensitivitySampleEvidenceRepository struct {
	db            backtestRunDB
	plans         *ExperimentRepository
	sensitivities *ExperimentParameterSensitivityRepository
	selections    *ExperimentSelectionRepository
	executions    *ExperimentParameterSensitivityExecutionRepository
	results       *BacktestResultRepository
}

func NewExperimentParameterSensitivitySampleEvidenceRepository(db backtestRunDB) (*ExperimentParameterSensitivitySampleEvidenceRepository, error) {
	if db == nil {
		return nil, errors.New("PostgreSQL database is required")
	}
	plans, err := NewExperimentRepository(db)
	if err != nil {
		return nil, err
	}
	sensitivities, err := NewExperimentParameterSensitivityRepository(db)
	if err != nil {
		return nil, err
	}
	selections, err := NewExperimentSelectionRepository(db)
	if err != nil {
		return nil, err
	}
	executions, err := NewExperimentParameterSensitivityExecutionRepository(db)
	if err != nil {
		return nil, err
	}
	results, err := NewBacktestResultRepository(db)
	if err != nil {
		return nil, err
	}
	return &ExperimentParameterSensitivitySampleEvidenceRepository{
		db: db, plans: plans, sensitivities: sensitivities, selections: selections,
		executions: executions, results: results,
	}, nil
}

// Store derives evidence exclusively from persisted source records and stores
// it as an immutable, idempotent artifact.
func (r *ExperimentParameterSensitivitySampleEvidenceRepository) Store(
	ctx context.Context, experimentID, sensitivityFingerprint, candidateID string,
	definition strategy.Definition, createdAt time.Time,
) (experiment.SensitivityCandidateSampleEvidence, bool, error) {
	if r == nil || r.db == nil || strings.TrimSpace(experimentID) != experimentID || experimentID == "" ||
		len(sensitivityFingerprint) != 64 || strings.TrimSpace(candidateID) != candidateID || candidateID == "" ||
		createdAt.IsZero() || createdAt.Location() != time.UTC {
		return experiment.SensitivityCandidateSampleEvidence{}, false, ErrInvalidSensitivitySampleEvidence
	}
	artifact, err := r.rebuild(ctx, experimentID, sensitivityFingerprint, candidateID, definition)
	if err != nil {
		return experiment.SensitivityCandidateSampleEvidence{}, false, err
	}
	payload, err := json.Marshal(artifact)
	if err != nil {
		return experiment.SensitivityCandidateSampleEvidence{}, false, err
	}
	canonical, err := canonicalSensitivityJSON(ctx, r.db, payload)
	if err != nil {
		return experiment.SensitivityCandidateSampleEvidence{}, false, err
	}
	digest := sensitivityDigest(canonical)
	tx, err := r.db.Begin(ctx)
	if err != nil {
		return experiment.SensitivityCandidateSampleEvidence{}, false, fmt.Errorf("begin immutable sensitivity sample evidence store: %w", err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	tag, err := tx.Exec(ctx, `INSERT INTO cip.experiment_parameter_sensitivity_sample_evidence
		(experiment_id,sensitivity_fingerprint,candidate_id,execution_id,backtest_run_id,input_fingerprint,
		 result_fingerprint,evidence_fingerprint,evidence_schema_version,sample_count,evidence_payload,evidence_sha256,created_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11::jsonb,$12,$13) ON CONFLICT DO NOTHING`,
		experimentID, sensitivityFingerprint, candidateID, artifact.ExecutionID, artifact.RunID,
		artifact.InputFingerprint, artifact.ResultFingerprint, artifact.Fingerprint,
		artifact.SchemaVersion, len(artifact.Windows), canonical, digest, createdAt)
	if err != nil {
		return experiment.SensitivityCandidateSampleEvidence{}, false, fmt.Errorf("insert immutable sensitivity sample evidence: %w", err)
	}
	if tag.RowsAffected() == 1 {
		if err := tx.Commit(ctx); err != nil {
			return experiment.SensitivityCandidateSampleEvidence{}, false, fmt.Errorf("commit immutable sensitivity sample evidence: %w", err)
		}
		return artifact, true, nil
	}
	if err := tx.Commit(ctx); err != nil {
		return experiment.SensitivityCandidateSampleEvidence{}, false, fmt.Errorf("commit sensitivity sample evidence replay: %w", err)
	}
	existing, err := r.Get(ctx, experimentID, sensitivityFingerprint, candidateID, definition)
	if err != nil {
		return experiment.SensitivityCandidateSampleEvidence{}, false, err
	}
	if existing.Fingerprint != artifact.Fingerprint || !reflect.DeepEqual(existing, artifact) {
		return experiment.SensitivityCandidateSampleEvidence{}, false, ErrSensitivitySampleEvidenceConflict
	}
	return existing, false, nil
}

// Get verifies the stored digest, normalized columns, and complete provenance
// by rebuilding evidence from the canonical source repositories.
func (r *ExperimentParameterSensitivitySampleEvidenceRepository) Get(
	ctx context.Context, experimentID, sensitivityFingerprint, candidateID string,
	definition strategy.Definition,
) (experiment.SensitivityCandidateSampleEvidence, error) {
	if r == nil || r.db == nil {
		return experiment.SensitivityCandidateSampleEvidence{}, errors.New("sensitivity sample evidence repository is not initialized")
	}
	var payload, digest, executionID, runID, inputFP, resultFP, evidenceFP string
	var schema, sampleCount int
	err := r.db.QueryRow(ctx, `SELECT evidence_payload::text,evidence_sha256,execution_id,backtest_run_id,
		input_fingerprint,result_fingerprint,evidence_fingerprint,evidence_schema_version,sample_count
		FROM cip.experiment_parameter_sensitivity_sample_evidence
		WHERE experiment_id=$1 AND sensitivity_fingerprint=$2 AND candidate_id=$3`,
		experimentID, sensitivityFingerprint, candidateID).Scan(
		&payload, &digest, &executionID, &runID, &inputFP, &resultFP, &evidenceFP, &schema, &sampleCount)
	if errors.Is(err, pgx.ErrNoRows) {
		return experiment.SensitivityCandidateSampleEvidence{}, ErrSensitivitySampleEvidenceNotFound
	}
	if err != nil {
		return experiment.SensitivityCandidateSampleEvidence{}, fmt.Errorf("read sensitivity sample evidence: %w", err)
	}
	if sensitivityDigest(payload) != digest {
		return experiment.SensitivityCandidateSampleEvidence{}, fmt.Errorf("%w: JSONB digest mismatch", ErrInvalidSensitivitySampleEvidence)
	}
	var stored experiment.SensitivityCandidateSampleEvidence
	if err := strictJSON([]byte(payload), &stored); err != nil {
		return stored, fmt.Errorf("%w: decode payload: %v", ErrInvalidSensitivitySampleEvidence, err)
	}
	expected, err := r.rebuild(ctx, experimentID, sensitivityFingerprint, candidateID, definition)
	if err != nil {
		return stored, err
	}
	if stored.ExecutionID != executionID || stored.RunID != runID || stored.InputFingerprint != inputFP ||
		stored.ResultFingerprint != resultFP || stored.Fingerprint != evidenceFP || stored.SchemaVersion != schema ||
		len(stored.Windows) != sampleCount || !reflect.DeepEqual(stored, expected) {
		return experiment.SensitivityCandidateSampleEvidence{}, fmt.Errorf("%w: stored columns or payload differ from authoritative reconstruction", ErrInvalidSensitivitySampleEvidence)
	}
	return stored, nil
}

func (r *ExperimentParameterSensitivitySampleEvidenceRepository) rebuild(
	ctx context.Context, experimentID, sensitivityFingerprint, candidateID string,
	definition strategy.Definition,
) (experiment.SensitivityCandidateSampleEvidence, error) {
	parent, err := r.plans.Get(ctx, experimentID)
	if err != nil {
		return experiment.SensitivityCandidateSampleEvidence{}, err
	}
	sensitivity, err := r.sensitivities.Get(ctx, experimentID, sensitivityFingerprint, definition)
	if err != nil {
		return experiment.SensitivityCandidateSampleEvidence{}, err
	}
	selection, err := r.selections.Get(ctx, experimentID, sensitivity.SelectionArtifactFingerprint)
	if err != nil {
		return experiment.SensitivityCandidateSampleEvidence{}, err
	}
	manifest, err := r.executions.GetManifest(ctx, experimentID, sensitivityFingerprint, candidateID, sensitivity, parent)
	if err != nil {
		return experiment.SensitivityCandidateSampleEvidence{}, err
	}
	var runID, eventType, eventExecutionID, eventInputFP string
	err = r.db.QueryRow(ctx, `SELECT binding.run_id,event.event_type,event.execution_id,binding.input_fingerprint
		FROM cip.experiment_parameter_sensitivity_execution_runs binding
		JOIN LATERAL (
			SELECT event_type,execution_id,run_id FROM cip.experiment_parameter_sensitivity_execution_events
			WHERE experiment_id=binding.experiment_id AND sensitivity_fingerprint=binding.sensitivity_fingerprint
			  AND candidate_id=binding.candidate_id ORDER BY event_id DESC LIMIT 1
		) event ON true
		WHERE binding.experiment_id=$1 AND binding.sensitivity_fingerprint=$2 AND binding.candidate_id=$3`,
		experimentID, sensitivityFingerprint, candidateID).Scan(&runID, &eventType, &eventExecutionID, &eventInputFP)
	if errors.Is(err, pgx.ErrNoRows) {
		return experiment.SensitivityCandidateSampleEvidence{}, ErrSensitivitySampleEvidenceNotFound
	}
	if err != nil {
		return experiment.SensitivityCandidateSampleEvidence{}, fmt.Errorf("resolve candidate run binding: %w", err)
	}
	if eventType != "succeeded" || eventExecutionID != manifest.ExecutionID || eventInputFP != manifest.InputFingerprint {
		return experiment.SensitivityCandidateSampleEvidence{}, fmt.Errorf("%w: candidate lifecycle is not successfully bound to its manifest", ErrInvalidSensitivitySampleEvidence)
	}
	simulation, _, resultFingerprint, err := r.results.GetWithFingerprint(ctx, runID)
	if err != nil {
		return experiment.SensitivityCandidateSampleEvidence{}, fmt.Errorf("%w: verify M13 result: %v", ErrInvalidSensitivitySampleEvidence, err)
	}
	if simulation.RunID != runID || simulation.DatasetFingerprint != sensitivity.DatasetFingerprint {
		return experiment.SensitivityCandidateSampleEvidence{}, fmt.Errorf("%w: M13 result identity mismatch", ErrInvalidSensitivitySampleEvidence)
	}
	artifact, err := experiment.BuildSensitivityCandidateSampleEvidence(
		experimentID, sensitivity, manifest, selection.LeakageSafeSplit, simulation, resultFingerprint)
	if err != nil {
		return experiment.SensitivityCandidateSampleEvidence{}, fmt.Errorf("%w: derive domain evidence: %v", ErrInvalidSensitivitySampleEvidence, err)
	}
	return artifact, nil
}
