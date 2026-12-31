package database

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"time"

	"github.com/Fatih918/crypto-tools/internal/backtest"
	"github.com/Fatih918/crypto-tools/internal/experiment"
	"github.com/jackc/pgx/v5"
)

var (
	ErrValidationUncertaintyNotFound    = errors.New("validation uncertainty artifact not found")
	ErrValidationUncertaintyUnavailable = errors.New("verified final-test uncertainty source is not available")
	ErrValidationUncertaintyConflict    = errors.New("validation uncertainty artifact conflicts with immutable persisted evidence")
	ErrInvalidValidationUncertainty     = errors.New("invalid validation uncertainty artifact")
)

type ExperimentValidationUncertaintyRepository struct {
	db        backtestRunDB
	protocols *ExperimentValidationRepository
	runs      *BacktestRunRepository
	results   *BacktestResultRepository
}

func NewExperimentValidationUncertaintyRepository(db backtestRunDB) (*ExperimentValidationUncertaintyRepository, error) {
	if db == nil {
		return nil, errors.New("PostgreSQL database is required")
	}
	protocols, err := NewExperimentValidationRepository(db)
	if err != nil {
		return nil, err
	}
	runs, err := NewBacktestRunRepository(db)
	if err != nil {
		return nil, err
	}
	results, err := NewBacktestResultRepository(db)
	if err != nil {
		return nil, err
	}
	return &ExperimentValidationUncertaintyRepository{db: db, protocols: protocols, runs: runs, results: results}, nil
}

// GetOrBuild derives uncertainty only from the protocol-declared final-test
// evaluation, its immutable run binding, a succeeded run, and an integrity-
// verified M13 result. No client-supplied trades or fingerprints are accepted.
func (r *ExperimentValidationUncertaintyRepository) GetOrBuild(
	ctx context.Context, experimentID, protocolFingerprint string,
	policy experiment.ValidationUncertaintyPolicy, createdAt time.Time,
) (experiment.ValidationUncertaintyArtifact, bool, error) {
	if r == nil || r.db == nil || strings.TrimSpace(experimentID) != experimentID || experimentID == "" ||
		!validValidationRecordKey(experimentID, protocolFingerprint) || createdAt.IsZero() || createdAt.Location() != time.UTC {
		return experiment.ValidationUncertaintyArtifact{}, false, ErrInvalidValidationUncertainty
	}
	artifact, evaluationID, err := r.rebuild(ctx, experimentID, protocolFingerprint, policy)
	if err != nil {
		return experiment.ValidationUncertaintyArtifact{}, false, err
	}
	payload, err := json.Marshal(artifact)
	if err != nil {
		return experiment.ValidationUncertaintyArtifact{}, false, err
	}
	tx, err := r.db.Begin(ctx)
	if err != nil {
		return experiment.ValidationUncertaintyArtifact{}, false, fmt.Errorf("begin uncertainty artifact store: %w", err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	canonical, err := canonicalValidationJSON(ctx, tx, payload)
	if err != nil {
		return experiment.ValidationUncertaintyArtifact{}, false, err
	}
	digest := validationDigest(canonical)
	tag, err := tx.Exec(ctx, `INSERT INTO cip.experiment_validation_uncertainty_artifacts
		(experiment_id,protocol_fingerprint,evaluation_id,run_id,result_fingerprint,dataset_fingerprint,
		 artifact_schema_version,artifact_fingerprint,artifact_payload,artifact_sha256,created_at)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9::jsonb,$10,$11) ON CONFLICT DO NOTHING`,
		experimentID, protocolFingerprint, evaluationID, artifact.RunID, artifact.ResultFingerprint,
		artifact.DatasetFingerprint, artifact.SchemaVersion, artifact.Fingerprint, canonical, digest, createdAt)
	if err != nil {
		return experiment.ValidationUncertaintyArtifact{}, false, fmt.Errorf("insert immutable uncertainty artifact: %w", err)
	}
	if tag.RowsAffected() == 1 {
		if err := tx.Commit(ctx); err != nil {
			return experiment.ValidationUncertaintyArtifact{}, false, fmt.Errorf("commit uncertainty artifact: %w", err)
		}
		return artifact, true, nil
	}
	if err := tx.Commit(ctx); err != nil {
		return experiment.ValidationUncertaintyArtifact{}, false, fmt.Errorf("commit uncertainty replay: %w", err)
	}
	existing, err := r.Get(ctx, experimentID, protocolFingerprint)
	if err != nil {
		return experiment.ValidationUncertaintyArtifact{}, false, err
	}
	if !reflect.DeepEqual(existing, artifact) {
		return experiment.ValidationUncertaintyArtifact{}, false, ErrValidationUncertaintyConflict
	}
	return existing, false, nil
}

// Get verifies the JSONB digest, normalized columns, final-test provenance,
// and exact bootstrap reconstruction before returning an artifact.
func (r *ExperimentValidationUncertaintyRepository) Get(ctx context.Context, experimentID, protocolFingerprint string) (experiment.ValidationUncertaintyArtifact, error) {
	if r == nil || r.db == nil || !validValidationRecordKey(experimentID, protocolFingerprint) {
		return experiment.ValidationUncertaintyArtifact{}, ErrInvalidValidationUncertainty
	}
	var payload, digest, evaluationID, runID, resultFP, datasetFP, artifactFP string
	var schema int
	err := r.db.QueryRow(ctx, `SELECT artifact_payload::text,artifact_sha256,evaluation_id,run_id,result_fingerprint,
		dataset_fingerprint,artifact_schema_version,artifact_fingerprint
		FROM cip.experiment_validation_uncertainty_artifacts
		WHERE experiment_id=$1 AND protocol_fingerprint=$2`, experimentID, protocolFingerprint).
		Scan(&payload, &digest, &evaluationID, &runID, &resultFP, &datasetFP, &schema, &artifactFP)
	if errors.Is(err, pgx.ErrNoRows) {
		return experiment.ValidationUncertaintyArtifact{}, ErrValidationUncertaintyNotFound
	}
	if err != nil {
		return experiment.ValidationUncertaintyArtifact{}, fmt.Errorf("read uncertainty artifact: %w", err)
	}
	if validationDigest(payload) != digest {
		return experiment.ValidationUncertaintyArtifact{}, fmt.Errorf("%w: JSONB digest mismatch", ErrInvalidValidationUncertainty)
	}
	var stored experiment.ValidationUncertaintyArtifact
	if err := strictJSON([]byte(payload), &stored); err != nil {
		return stored, fmt.Errorf("%w: decode payload: %v", ErrInvalidValidationUncertainty, err)
	}
	policy := experiment.ValidationUncertaintyPolicy{
		ConfidenceLevel: stored.ConfidenceLevel, BlockLength: stored.BlockLength,
		Resamples: stored.Resamples, Seed: stored.Seed,
	}
	expected, expectedEvaluationID, err := r.rebuild(ctx, experimentID, protocolFingerprint, policy)
	if err != nil {
		return experiment.ValidationUncertaintyArtifact{}, err
	}
	if evaluationID != expectedEvaluationID || runID != stored.RunID || resultFP != stored.ResultFingerprint ||
		datasetFP != stored.DatasetFingerprint || schema != stored.SchemaVersion || artifactFP != stored.Fingerprint ||
		!reflect.DeepEqual(stored, expected) {
		return experiment.ValidationUncertaintyArtifact{}, fmt.Errorf("%w: normalized columns or payload differ from authoritative reconstruction", ErrInvalidValidationUncertainty)
	}
	return stored, nil
}

func (r *ExperimentValidationUncertaintyRepository) rebuild(
	ctx context.Context, experimentID, protocolFingerprint string, policy experiment.ValidationUncertaintyPolicy,
) (experiment.ValidationUncertaintyArtifact, string, error) {
	protocol, err := r.protocols.GetProtocol(ctx, experimentID, protocolFingerprint)
	if err != nil {
		return experiment.ValidationUncertaintyArtifact{}, "", err
	}
	expected, err := experiment.BuildValidationEvaluationManifest(protocol, experiment.ValidationRoleFinalTest, protocol.FinalTest.ID)
	if err != nil {
		return experiment.ValidationUncertaintyArtifact{}, "", fmt.Errorf("%w: derive final-test manifest: %v", ErrInvalidValidationUncertainty, err)
	}
	manifest, err := r.protocols.GetManifest(ctx, experimentID, expected.EvaluationID)
	if err != nil {
		if errors.Is(err, ErrValidationManifestNotFound) {
			return experiment.ValidationUncertaintyArtifact{}, "", ErrValidationUncertaintyUnavailable
		}
		return experiment.ValidationUncertaintyArtifact{}, "", err
	}
	if manifest.Role != experiment.ValidationRoleFinalTest || manifest.Fingerprint != expected.Fingerprint ||
		manifest.ProtocolFingerprint != protocolFingerprint {
		return experiment.ValidationUncertaintyArtifact{}, "", fmt.Errorf("%w: persisted evaluation is not the declared final-test manifest", ErrInvalidValidationUncertainty)
	}
	attempts, err := r.protocols.ListAttempts(ctx, experimentID, manifest.EvaluationID)
	if err != nil {
		return experiment.ValidationUncertaintyArtifact{}, "", err
	}
	binding, err := r.protocols.GetRunBinding(ctx, experimentID, manifest.EvaluationID)
	if err != nil {
		if errors.Is(err, ErrValidationEvaluationRunNotFound) {
			return experiment.ValidationUncertaintyArtifact{}, "", ErrValidationUncertaintyUnavailable
		}
		return experiment.ValidationUncertaintyArtifact{}, "", err
	}
	if binding.EvaluationRole != string(experiment.ValidationRoleFinalTest) {
		return experiment.ValidationUncertaintyArtifact{}, "", fmt.Errorf("%w: run binding is not final-test scoped", ErrInvalidValidationUncertainty)
	}
	accepted := false
	for _, attempt := range attempts {
		if attempt.Outcome == experiment.ValidationAttemptAccepted && attempt.JobID == binding.JobID {
			accepted = true
		}
	}
	if !accepted {
		return experiment.ValidationUncertaintyArtifact{}, "", ErrValidationUncertaintyUnavailable
	}
	if binding.InputFingerprint != manifest.InputFingerprint {
		return experiment.ValidationUncertaintyArtifact{}, "", fmt.Errorf("%w: final-test run binding input differs from manifest", ErrInvalidValidationUncertainty)
	}
	run, err := r.runs.Get(ctx, binding.RunID)
	if err != nil {
		return experiment.ValidationUncertaintyArtifact{}, "", err
	}
	if run.Status != backtest.BacktestRunSucceeded || run.RunID != binding.RunID || run.InputFingerprint != manifest.InputFingerprint {
		return experiment.ValidationUncertaintyArtifact{}, "", ErrValidationUncertaintyUnavailable
	}
	simulation, _, resultFingerprint, err := r.results.GetWithFingerprint(ctx, run.RunID)
	if err != nil {
		return experiment.ValidationUncertaintyArtifact{}, "", err
	}
	if simulation.RunID != run.RunID || simulation.DatasetFingerprint != manifest.Input.Dataset.Fingerprint {
		return experiment.ValidationUncertaintyArtifact{}, "", fmt.Errorf("%w: final-test result identity differs from manifest", ErrInvalidValidationUncertainty)
	}
	artifact, err := experiment.BuildValidationUncertaintyArtifact(
		run.RunID, resultFingerprint, manifest.Input.Dataset.Fingerprint, simulation.Trades, policy,
	)
	if err != nil {
		if len(simulation.Trades) < 30 {
			return experiment.ValidationUncertaintyArtifact{}, "", ErrValidationUncertaintyUnavailable
		}
		return experiment.ValidationUncertaintyArtifact{}, "", fmt.Errorf("%w: build uncertainty from verified final-test result: %v", ErrInvalidValidationUncertainty, err)
	}
	return artifact, manifest.EvaluationID, nil
}
