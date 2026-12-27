package database

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

var (
	ErrTestPartitionEvidenceNotFound = errors.New("final-test evidence artifact not found")
	ErrTestPartitionEvidenceConflict = errors.New("final-test evidence artifact conflicts with persisted record")
)

type TestPartitionEvidenceArtifact struct {
	ExecutionID         string
	ExperimentID        string
	BacktestRunID       string
	ArtifactFingerprint string
	InputFingerprint    string
	ResultFingerprint   string
	SchemaVersion       int
	Payload             json.RawMessage
	SHA256              string
	CreatedAt           time.Time
}

type ExperimentTestPartitionEvidenceRepository struct{ db experimentDB }

func NewExperimentTestPartitionEvidenceRepository(db experimentDB) (*ExperimentTestPartitionEvidenceRepository, error) {
	if db == nil {
		return nil, errors.New("PostgreSQL database is required")
	}
	return &ExperimentTestPartitionEvidenceRepository{db: db}, nil
}

// StoreInTx persists the immutable final-test evidence manifest in the same
// transaction as the M13 result, lifecycle event, and queue completion.
func (r *ExperimentTestPartitionEvidenceRepository) StoreInTx(
	ctx context.Context,
	tx pgx.Tx,
	artifact TestPartitionEvidenceArtifact,
) error {
	if r == nil || r.db == nil || tx == nil {
		return errors.New("final-test evidence repository and transaction are required")
	}
	if strings.TrimSpace(artifact.ExecutionID) == "" ||
		strings.TrimSpace(artifact.ExperimentID) == "" ||
		strings.TrimSpace(artifact.BacktestRunID) == "" ||
		!isLowercaseSHA256(artifact.ArtifactFingerprint) ||
		!isLowercaseSHA256(artifact.InputFingerprint) ||
		!isLowercaseSHA256(artifact.ResultFingerprint) ||
		artifact.SchemaVersion != 1 || artifact.CreatedAt.IsZero() ||
		artifact.CreatedAt.Location() != time.UTC || !json.Valid(artifact.Payload) {
		return fmt.Errorf("%w: canonical identity, versioned JSON payload and UTC timestamp are required", ErrInvalidExperimentRecord)
	}
	canonicalPayload, err := canonicalEvidenceJSON(artifact.Payload)
	if err != nil {
		return fmt.Errorf("%w: invalid evidence payload: %v", ErrInvalidExperimentRecord, err)
	}
	sum := sha256.Sum256(canonicalPayload)
	if hex.EncodeToString(sum[:]) != artifact.SHA256 {
		return fmt.Errorf("%w: evidence payload SHA-256 mismatch", ErrInvalidExperimentRecord)
	}
	tag, err := tx.Exec(ctx, `INSERT INTO cip.experiment_test_partition_evidence_artifacts
		(test_partition_execution_id, experiment_id, backtest_run_id, artifact_fingerprint,
		 input_fingerprint, result_fingerprint, evidence_schema_version, evidence_payload,
		 evidence_sha256, created_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8::jsonb,$9,$10)
		ON CONFLICT DO NOTHING`,
		artifact.ExecutionID, artifact.ExperimentID, artifact.BacktestRunID,
		artifact.ArtifactFingerprint, artifact.InputFingerprint, artifact.ResultFingerprint,
		artifact.SchemaVersion, string(artifact.Payload), artifact.SHA256, artifact.CreatedAt)
	if err != nil {
		return fmt.Errorf("insert immutable final-test evidence artifact: %w", err)
	}
	if tag.RowsAffected() == 1 {
		return nil
	}
	var existingDigest string
	err = tx.QueryRow(ctx, `SELECT evidence_sha256 FROM cip.experiment_test_partition_evidence_artifacts
		WHERE test_partition_execution_id=$1 OR (experiment_id=$2 AND backtest_run_id=$3)
		FOR SHARE`, artifact.ExecutionID, artifact.ExperimentID, artifact.BacktestRunID).Scan(&existingDigest)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrTestPartitionEvidenceConflict
		}
		return fmt.Errorf("read conflicting final-test evidence artifact: %w", err)
	}
	if existingDigest != artifact.SHA256 {
		return ErrTestPartitionEvidenceConflict
	}
	return nil
}

// Get returns an evidence artifact only after verifying its stored payload digest.
func (r *ExperimentTestPartitionEvidenceRepository) Get(
	ctx context.Context,
	executionID string,
) (TestPartitionEvidenceArtifact, error) {
	if r == nil || r.db == nil {
		return TestPartitionEvidenceArtifact{}, errors.New("final-test evidence repository is not initialized")
	}
	if strings.TrimSpace(executionID) == "" || strings.TrimSpace(executionID) != executionID {
		return TestPartitionEvidenceArtifact{}, fmt.Errorf("%w: canonical execution ID required", ErrInvalidExperimentRecord)
	}
	var artifact TestPartitionEvidenceArtifact
	var payload string
	err := r.db.QueryRow(ctx, `SELECT test_partition_execution_id, experiment_id::text, backtest_run_id,
		artifact_fingerprint, input_fingerprint, result_fingerprint, evidence_schema_version,
		evidence_payload::text, evidence_sha256, created_at
		FROM cip.experiment_test_partition_evidence_artifacts
		WHERE test_partition_execution_id=$1`, executionID).Scan(
		&artifact.ExecutionID, &artifact.ExperimentID, &artifact.BacktestRunID,
		&artifact.ArtifactFingerprint, &artifact.InputFingerprint, &artifact.ResultFingerprint,
		&artifact.SchemaVersion, &payload, &artifact.SHA256, &artifact.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return artifact, ErrTestPartitionEvidenceNotFound
	}
	if err != nil {
		return artifact, fmt.Errorf("read final-test evidence artifact: %w", err)
	}
	artifact.Payload = json.RawMessage(payload)
	canonicalPayload, canonicalErr := canonicalEvidenceJSON(artifact.Payload)
	if canonicalErr != nil {
		return TestPartitionEvidenceArtifact{}, fmt.Errorf("%w: invalid persisted evidence payload: %v", ErrInvalidExperimentRecord, canonicalErr)
	}
	sum := sha256.Sum256(canonicalPayload)
	if hex.EncodeToString(sum[:]) != artifact.SHA256 {
		return TestPartitionEvidenceArtifact{}, fmt.Errorf("%w: persisted evidence digest verification failed", ErrInvalidExperimentRecord)
	}
	var manifest struct {
		SchemaVersion       int    `json:"schema_version"`
		ExperimentID        string `json:"experiment_id"`
		ExecutionID         string `json:"test_partition_execution_id"`
		ArtifactFingerprint string `json:"artifact_fingerprint"`
		InputFingerprint    string `json:"input_fingerprint"`
		BacktestRunID       string `json:"backtest_run_id"`
		ResultFingerprint   string `json:"result_fingerprint"`
	}
	if err := json.Unmarshal(artifact.Payload, &manifest); err != nil {
		return TestPartitionEvidenceArtifact{}, fmt.Errorf("%w: decode persisted evidence manifest: %v", ErrInvalidExperimentRecord, err)
	}
	if manifest.SchemaVersion != artifact.SchemaVersion ||
		manifest.ExperimentID != artifact.ExperimentID ||
		manifest.ExecutionID != artifact.ExecutionID ||
		manifest.ArtifactFingerprint != artifact.ArtifactFingerprint ||
		manifest.InputFingerprint != artifact.InputFingerprint ||
		manifest.BacktestRunID != artifact.BacktestRunID ||
		manifest.ResultFingerprint != artifact.ResultFingerprint {
		return TestPartitionEvidenceArtifact{}, fmt.Errorf("%w: normalized evidence columns differ from manifest", ErrInvalidExperimentRecord)
	}
	artifact.CreatedAt = artifact.CreatedAt.UTC()
	return artifact, nil
}

func canonicalEvidenceJSON(payload []byte) ([]byte, error) {
	decoder := json.NewDecoder(bytes.NewReader(payload))
	decoder.UseNumber()
	var value any
	if err := decoder.Decode(&value); err != nil {
		return nil, err
	}
	return json.Marshal(value)
}
