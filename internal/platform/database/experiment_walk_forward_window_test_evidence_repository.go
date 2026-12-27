package database

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

var ErrWalkForwardWindowTestEvidenceNotFound = errors.New("walk-forward window test evidence not found")

type WalkForwardWindowTestEvidenceArtifact struct {
	ExecutionID          string
	ExperimentID         string
	ScheduleFingerprint  string
	WindowID             string
	SelectionFingerprint string
	BacktestRunID        string
	InputFingerprint     string
	ResultFingerprint    string
	SchemaVersion        int
	Payload              json.RawMessage
	SHA256               string
}

type ExperimentWalkForwardWindowTestEvidenceRepository struct{ db experimentDB }

func NewExperimentWalkForwardWindowTestEvidenceRepository(db experimentDB) (*ExperimentWalkForwardWindowTestEvidenceRepository, error) {
	if db == nil {
		return nil, errors.New("PostgreSQL database is required")
	}
	return &ExperimentWalkForwardWindowTestEvidenceRepository{db: db}, nil
}

// StoreInTx hashes PostgreSQL's canonical JSONB text representation so the
// digest remains stable across JSON object key ordering and whitespace.
func (r *ExperimentWalkForwardWindowTestEvidenceRepository) StoreInTx(
	ctx context.Context, tx pgx.Tx, artifact WalkForwardWindowTestEvidenceArtifact, createdAt time.Time,
) error {
	if r == nil || tx == nil || artifact.ExecutionID == "" || artifact.ExperimentID == "" ||
		!isLowercaseSHA256(artifact.ScheduleFingerprint) || !isLowercaseSHA256(artifact.WindowID) ||
		!isLowercaseSHA256(artifact.SelectionFingerprint) || !isLowercaseSHA256(artifact.InputFingerprint) ||
		!isLowercaseSHA256(artifact.ResultFingerprint) || artifact.BacktestRunID == "" ||
		artifact.SchemaVersion <= 0 || !json.Valid(artifact.Payload) || createdAt.IsZero() || createdAt.Location() != time.UTC {
		return fmt.Errorf("%w: complete immutable walk-forward evidence identity is required", ErrInvalidExperimentRecord)
	}
	var canonical string
	if err := tx.QueryRow(ctx, "SELECT $1::jsonb::text", string(artifact.Payload)).Scan(&canonical); err != nil {
		return fmt.Errorf("canonicalize walk-forward evidence JSONB: %w", err)
	}
	sum := sha256.Sum256([]byte(canonical))
	digest := hex.EncodeToString(sum[:])
	if artifact.SHA256 != "" && artifact.SHA256 != digest {
		return fmt.Errorf("%w: supplied evidence digest differs from canonical JSONB", ErrInvalidExperimentRecord)
	}
	tag, err := tx.Exec(ctx, `INSERT INTO cip.experiment_walk_forward_window_test_evidence
		(execution_id, experiment_id, schedule_fingerprint, window_id, selection_fingerprint,
		 backtest_run_id, input_fingerprint, result_fingerprint, schema_version,
		 evidence_payload, evidence_sha256, created_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10::jsonb,$11,$12)
		ON CONFLICT DO NOTHING`,
		artifact.ExecutionID, artifact.ExperimentID, artifact.ScheduleFingerprint, artifact.WindowID,
		artifact.SelectionFingerprint, artifact.BacktestRunID, artifact.InputFingerprint,
		artifact.ResultFingerprint, artifact.SchemaVersion, canonical, digest, createdAt)
	if err != nil {
		return fmt.Errorf("insert immutable walk-forward evidence: %w", err)
	}
	if tag.RowsAffected() == 1 {
		return nil
	}
	var existingPayload, existingDigest, existingRun, existingInput, existingResult string
	err = tx.QueryRow(ctx, `SELECT evidence_payload::text, evidence_sha256, backtest_run_id,
		input_fingerprint, result_fingerprint FROM cip.experiment_walk_forward_window_test_evidence
		WHERE execution_id=$1 FOR SHARE`, artifact.ExecutionID).Scan(
		&existingPayload, &existingDigest, &existingRun, &existingInput, &existingResult)
	if errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("%w: conflicting evidence identity", ErrInvalidExperimentRecord)
	}
	if err != nil {
		return fmt.Errorf("read existing walk-forward evidence: %w", err)
	}
	existingSum := sha256.Sum256([]byte(existingPayload))
	if hex.EncodeToString(existingSum[:]) != existingDigest || existingDigest != digest ||
		existingRun != artifact.BacktestRunID || existingInput != artifact.InputFingerprint ||
		existingResult != artifact.ResultFingerprint || existingPayload != canonical {
		return fmt.Errorf("%w: conflicting or corrupted immutable walk-forward evidence", ErrInvalidExperimentRecord)
	}
	return nil
}

func (r *ExperimentWalkForwardWindowTestEvidenceRepository) Get(ctx context.Context, executionID string) (WalkForwardWindowTestEvidenceArtifact, error) {
	if r == nil || r.db == nil {
		return WalkForwardWindowTestEvidenceArtifact{}, errors.New("walk-forward evidence repository is not initialized")
	}
	var artifact WalkForwardWindowTestEvidenceArtifact
	var payload, digest string
	err := r.db.QueryRow(ctx, `SELECT execution_id, experiment_id::text, schedule_fingerprint, window_id,
		selection_fingerprint, backtest_run_id, input_fingerprint, result_fingerprint,
		schema_version, evidence_payload::text, evidence_sha256
		FROM cip.experiment_walk_forward_window_test_evidence WHERE execution_id=$1`, executionID).Scan(
		&artifact.ExecutionID, &artifact.ExperimentID, &artifact.ScheduleFingerprint, &artifact.WindowID,
		&artifact.SelectionFingerprint, &artifact.BacktestRunID, &artifact.InputFingerprint,
		&artifact.ResultFingerprint, &artifact.SchemaVersion, &payload, &digest)
	if errors.Is(err, pgx.ErrNoRows) {
		return WalkForwardWindowTestEvidenceArtifact{}, ErrWalkForwardWindowTestEvidenceNotFound
	}
	if err != nil {
		return WalkForwardWindowTestEvidenceArtifact{}, fmt.Errorf("read immutable walk-forward evidence: %w", err)
	}
	sum := sha256.Sum256([]byte(payload))
	if hex.EncodeToString(sum[:]) != digest {
		return WalkForwardWindowTestEvidenceArtifact{}, fmt.Errorf("%w: walk-forward evidence digest mismatch", ErrInvalidExperimentRecord)
	}
	var manifest struct {
		SchemaVersion        int    `json:"schema_version"`
		ExperimentID         string `json:"experiment_id"`
		ScheduleFingerprint  string `json:"schedule_fingerprint"`
		ExecutionID          string `json:"execution_id"`
		WindowID             string `json:"window_id"`
		SelectionFingerprint string `json:"selection_fingerprint"`
		BacktestRunID        string `json:"backtest_run_id"`
		InputFingerprint     string `json:"input_fingerprint"`
		ResultFingerprint    string `json:"result_fingerprint"`
	}
	if err := json.Unmarshal([]byte(payload), &manifest); err != nil {
		return WalkForwardWindowTestEvidenceArtifact{}, fmt.Errorf("%w: decode walk-forward evidence manifest: %v", ErrInvalidExperimentRecord, err)
	}
	if manifest.SchemaVersion != artifact.SchemaVersion || manifest.ExperimentID != artifact.ExperimentID ||
		manifest.ScheduleFingerprint != artifact.ScheduleFingerprint || manifest.ExecutionID != artifact.ExecutionID ||
		manifest.WindowID != artifact.WindowID || manifest.SelectionFingerprint != artifact.SelectionFingerprint ||
		manifest.BacktestRunID != artifact.BacktestRunID || manifest.InputFingerprint != artifact.InputFingerprint ||
		manifest.ResultFingerprint != artifact.ResultFingerprint {
		return WalkForwardWindowTestEvidenceArtifact{}, fmt.Errorf("%w: normalized walk-forward evidence columns differ from manifest", ErrInvalidExperimentRecord)
	}
	artifact.Payload = json.RawMessage(payload)
	artifact.SHA256 = digest
	return artifact, nil
}
