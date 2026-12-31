package database

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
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
	ErrValidationProtocolNotFound      = errors.New("validation protocol not found")
	ErrValidationManifestNotFound      = errors.New("validation evaluation manifest not found")
	ErrValidationAttemptNotFound       = errors.New("validation evaluation attempt not found")
	ErrValidationRecordConflict        = errors.New("validation record conflicts with immutable persisted record")
	ErrInvalidValidationRecord         = errors.New("invalid validation record")
	ErrValidationAttemptSequence       = errors.New("validation attempt number is not the next expected attempt")
	ErrValidationEvaluationRunNotFound = errors.New("validation evaluation run binding not found")
)

type ExperimentValidationRepository struct{ db experimentDB }

func NewExperimentValidationRepository(db experimentDB) (*ExperimentValidationRepository, error) {
	if db == nil {
		return nil, errors.New("PostgreSQL database is required")
	}
	return &ExperimentValidationRepository{db: db}, nil
}

// StoreProtocol persists a validated protocol only when its complete M13 input
// is identical to the immutable experiment plan. Replays are idempotent.
func (r *ExperimentValidationRepository) StoreProtocol(ctx context.Context, experimentID string, protocol experiment.ValidationProtocol, createdAt time.Time) (bool, error) {
	if err := r.validateStoreIdentity(experimentID, createdAt); err != nil {
		return false, err
	}
	if err := protocol.Validate(); err != nil {
		return false, fmt.Errorf("%w: protocol: %v", ErrInvalidValidationRecord, err)
	}
	payload, err := json.Marshal(protocol)
	if err != nil {
		return false, fmt.Errorf("encode validation protocol: %w", err)
	}
	tx, err := r.db.Begin(ctx)
	if err != nil {
		return false, fmt.Errorf("begin validation protocol store: %w", err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	var planPayload string
	err = tx.QueryRow(ctx, "SELECT plan_payload::text FROM cip.experiments WHERE experiment_id=$1 FOR SHARE", experimentID).Scan(&planPayload)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, ErrExperimentNotFound
	}
	if err != nil {
		return false, fmt.Errorf("load immutable experiment plan: %w", err)
	}
	var plan experiment.Plan
	if err := json.Unmarshal([]byte(planPayload), &plan); err != nil {
		return false, fmt.Errorf("%w: decode experiment plan: %v", ErrInvalidValidationRecord, err)
	}
	expected, err := backtest.FingerprintBacktestInput(plan.BaseInput)
	if err != nil || expected != protocol.BaseInputFingerprint {
		return false, fmt.Errorf("%w: protocol base input differs from immutable experiment plan", ErrInvalidValidationRecord)
	}
	canonical, err := canonicalValidationJSON(ctx, tx, payload)
	if err != nil {
		return false, err
	}
	digest := validationDigest(canonical)
	tag, err := tx.Exec(ctx, `INSERT INTO cip.experiment_validation_protocols
        (experiment_id, protocol_fingerprint, schema_version, protocol_payload, protocol_sha256, created_at)
        VALUES ($1,$2,$3,$4::jsonb,$5,$6) ON CONFLICT DO NOTHING`,
		experimentID, protocol.Fingerprint, protocol.SchemaVersion, canonical, digest, createdAt)
	if err != nil {
		return false, fmt.Errorf("insert immutable validation protocol: %w", err)
	}
	if tag.RowsAffected() == 0 {
		var existing, existingDigest string
		err := tx.QueryRow(ctx, `SELECT protocol_payload::text, protocol_sha256
            FROM cip.experiment_validation_protocols WHERE experiment_id=$1 AND protocol_fingerprint=$2 FOR SHARE`,
			experimentID, protocol.Fingerprint).Scan(&existing, &existingDigest)
		if errors.Is(err, pgx.ErrNoRows) {
			return false, ErrValidationRecordConflict
		}
		if err != nil {
			return false, fmt.Errorf("read existing validation protocol: %w", err)
		}
		if validationDigest(existing) != existingDigest || existingDigest != digest || existing != canonical {
			return false, ErrValidationRecordConflict
		}
		if err := tx.Commit(ctx); err != nil {
			return false, fmt.Errorf("commit protocol replay: %w", err)
		}
		return false, nil
	}
	if err := tx.Commit(ctx); err != nil {
		return false, fmt.Errorf("commit validation protocol: %w", err)
	}
	return true, nil
}

func (r *ExperimentValidationRepository) GetProtocol(ctx context.Context, experimentID, fingerprint string) (experiment.ValidationProtocol, error) {
	if r == nil || r.db == nil {
		return experiment.ValidationProtocol{}, errors.New("validation repository is not initialized")
	}
	if !validValidationRecordKey(experimentID, fingerprint) {
		return experiment.ValidationProtocol{}, ErrInvalidValidationRecord
	}
	tx, err := r.db.Begin(ctx)
	if err != nil {
		return experiment.ValidationProtocol{}, fmt.Errorf("begin validation protocol read: %w", err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	var payload, digest string
	var schemaVersion int
	err = tx.QueryRow(ctx, `SELECT protocol_payload::text, protocol_sha256, schema_version FROM cip.experiment_validation_protocols
        WHERE experiment_id=$1 AND protocol_fingerprint=$2`, experimentID, fingerprint).Scan(&payload, &digest, &schemaVersion)
	if errors.Is(err, pgx.ErrNoRows) {
		return experiment.ValidationProtocol{}, ErrValidationProtocolNotFound
	}
	if err != nil {
		return experiment.ValidationProtocol{}, fmt.Errorf("read validation protocol: %w", err)
	}
	if validationDigest(payload) != digest {
		return experiment.ValidationProtocol{}, fmt.Errorf("%w: protocol JSONB digest mismatch", ErrInvalidValidationRecord)
	}
	var protocol experiment.ValidationProtocol
	if err := json.Unmarshal([]byte(payload), &protocol); err != nil {
		return experiment.ValidationProtocol{}, fmt.Errorf("%w: decode protocol: %v", ErrInvalidValidationRecord, err)
	}
	if protocol.Fingerprint != fingerprint || protocol.SchemaVersion != schemaVersion {
		return experiment.ValidationProtocol{}, fmt.Errorf("%w: normalized protocol columns differ from payload", ErrInvalidValidationRecord)
	}
	if err := protocol.Validate(); err != nil {
		return experiment.ValidationProtocol{}, fmt.Errorf("%w: protocol integrity validation: %v", ErrInvalidValidationRecord, err)
	}
	var planPayload string
	err = tx.QueryRow(ctx, "SELECT plan_payload::text FROM cip.experiments WHERE experiment_id=$1", experimentID).Scan(&planPayload)
	if errors.Is(err, pgx.ErrNoRows) {
		return experiment.ValidationProtocol{}, ErrExperimentNotFound
	}
	if err != nil {
		return experiment.ValidationProtocol{}, fmt.Errorf("read parent experiment plan: %w", err)
	}
	var plan experiment.Plan
	if err := json.Unmarshal([]byte(planPayload), &plan); err != nil {
		return experiment.ValidationProtocol{}, fmt.Errorf("%w: decode parent plan: %v", ErrInvalidValidationRecord, err)
	}
	expected, err := backtest.FingerprintBacktestInput(plan.BaseInput)
	if err != nil || expected != protocol.BaseInputFingerprint {
		return experiment.ValidationProtocol{}, fmt.Errorf("%w: protocol no longer matches parent experiment plan", ErrInvalidValidationRecord)
	}
	if err := tx.Commit(ctx); err != nil {
		return experiment.ValidationProtocol{}, fmt.Errorf("commit validation protocol read: %w", err)
	}
	return protocol, nil
}

// StoreManifest derives trust from the already-persisted protocol, not from a
// caller-provided protocol payload. Only a protocol-declared manifest is stored.
func (r *ExperimentValidationRepository) StoreManifest(ctx context.Context, experimentID, protocolFingerprint string, manifest experiment.ValidationEvaluationManifest, createdAt time.Time) (bool, error) {
	if err := r.validateStoreIdentity(experimentID, createdAt); err != nil {
		return false, err
	}
	protocol, err := r.GetProtocol(ctx, experimentID, protocolFingerprint)
	if err != nil {
		return false, err
	}
	if err := manifest.Validate(protocol); err != nil {
		return false, fmt.Errorf("%w: manifest: %v", ErrInvalidValidationRecord, err)
	}
	payload, err := json.Marshal(manifest)
	if err != nil {
		return false, fmt.Errorf("encode validation manifest: %w", err)
	}
	tx, err := r.db.Begin(ctx)
	if err != nil {
		return false, fmt.Errorf("begin validation manifest store: %w", err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	canonical, err := canonicalValidationJSON(ctx, tx, payload)
	if err != nil {
		return false, err
	}
	digest := validationDigest(canonical)
	tag, err := tx.Exec(ctx, `INSERT INTO cip.experiment_validation_evaluation_manifests
        (experiment_id,evaluation_id,protocol_fingerprint,window_id,evaluation_role,manifest_fingerprint,
         schema_version,manifest_payload,manifest_sha256,created_at)
        VALUES ($1,$2,$3,$4,$5,$6,$7,$8::jsonb,$9,$10) ON CONFLICT DO NOTHING`,
		experimentID, manifest.EvaluationID, protocolFingerprint, manifest.WindowID, string(manifest.Role),
		manifest.Fingerprint, manifest.SchemaVersion, canonical, digest, createdAt)
	if err != nil {
		return false, fmt.Errorf("insert immutable validation manifest: %w", err)
	}
	if tag.RowsAffected() == 0 {
		var existing, existingDigest string
		err := tx.QueryRow(ctx, `SELECT manifest_payload::text, manifest_sha256
            FROM cip.experiment_validation_evaluation_manifests WHERE experiment_id=$1 AND evaluation_id=$2 FOR SHARE`,
			experimentID, manifest.EvaluationID).Scan(&existing, &existingDigest)
		if errors.Is(err, pgx.ErrNoRows) {
			return false, ErrValidationRecordConflict
		}
		if err != nil {
			return false, fmt.Errorf("read existing validation manifest: %w", err)
		}
		if validationDigest(existing) != existingDigest || existingDigest != digest || existing != canonical {
			return false, ErrValidationRecordConflict
		}
		if err := tx.Commit(ctx); err != nil {
			return false, fmt.Errorf("commit manifest replay: %w", err)
		}
		return false, nil
	}
	if err := tx.Commit(ctx); err != nil {
		return false, fmt.Errorf("commit validation manifest: %w", err)
	}
	return true, nil
}

func (r *ExperimentValidationRepository) GetManifest(ctx context.Context, experimentID, evaluationID string) (experiment.ValidationEvaluationManifest, error) {
	if r == nil || r.db == nil {
		return experiment.ValidationEvaluationManifest{}, errors.New("validation repository is not initialized")
	}
	if strings.TrimSpace(experimentID) != experimentID || experimentID == "" || strings.TrimSpace(evaluationID) != evaluationID || !strings.HasPrefix(evaluationID, "evaluation_") {
		return experiment.ValidationEvaluationManifest{}, ErrInvalidValidationRecord
	}
	var payload, digest, protocolFingerprint, windowID, role, manifestFingerprint string
	var schemaVersion int
	err := r.db.QueryRow(ctx, `SELECT manifest_payload::text,manifest_sha256,protocol_fingerprint,window_id,
        evaluation_role,manifest_fingerprint,schema_version
        FROM cip.experiment_validation_evaluation_manifests WHERE experiment_id=$1 AND evaluation_id=$2`,
		experimentID, evaluationID).Scan(&payload, &digest, &protocolFingerprint, &windowID, &role, &manifestFingerprint, &schemaVersion)
	if errors.Is(err, pgx.ErrNoRows) {
		return experiment.ValidationEvaluationManifest{}, ErrValidationManifestNotFound
	}
	if err != nil {
		return experiment.ValidationEvaluationManifest{}, fmt.Errorf("read validation manifest: %w", err)
	}
	if validationDigest(payload) != digest {
		return experiment.ValidationEvaluationManifest{}, fmt.Errorf("%w: manifest JSONB digest mismatch", ErrInvalidValidationRecord)
	}
	var manifest experiment.ValidationEvaluationManifest
	if err := json.Unmarshal([]byte(payload), &manifest); err != nil {
		return experiment.ValidationEvaluationManifest{}, fmt.Errorf("%w: decode manifest: %v", ErrInvalidValidationRecord, err)
	}
	if manifest.EvaluationID != evaluationID || manifest.ProtocolFingerprint != protocolFingerprint ||
		manifest.WindowID != windowID || string(manifest.Role) != role || manifest.Fingerprint != manifestFingerprint ||
		manifest.SchemaVersion != schemaVersion {
		return experiment.ValidationEvaluationManifest{}, fmt.Errorf("%w: normalized manifest columns differ from payload", ErrInvalidValidationRecord)
	}
	protocol, err := r.GetProtocol(ctx, experimentID, protocolFingerprint)
	if err != nil {
		return experiment.ValidationEvaluationManifest{}, err
	}
	if err := manifest.Validate(protocol); err != nil {
		return experiment.ValidationEvaluationManifest{}, fmt.Errorf("%w: manifest integrity validation: %v", ErrInvalidValidationRecord, err)
	}
	return manifest, nil
}

// RecordAttempt stores one immutable terminal outcome. Attempts must be
// contiguous and are serialized by locking their manifest row.
// RecordAttempt stores one immutable terminal outcome in its own transaction.
func (r *ExperimentValidationRepository) RecordAttempt(ctx context.Context, experimentID, evaluationID string, attempt experiment.ValidationEvaluationAttempt) (bool, error) {
	if r == nil || r.db == nil {
		return false, errors.New("validation repository is not initialized")
	}
	if _, err := r.GetManifest(ctx, experimentID, evaluationID); err != nil {
		return false, err
	}
	tx, err := r.db.Begin(ctx)
	if err != nil {
		return false, fmt.Errorf("begin validation attempt record: %w", err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	created, err := r.RecordAttemptInTx(ctx, tx, experimentID, evaluationID, attempt)
	if err != nil {
		return false, err
	}
	if err := tx.Commit(ctx); err != nil {
		return false, fmt.Errorf("commit validation attempt: %w", err)
	}
	return created, nil
}

// NextAttemptNumberInTx locks the immutable manifest row and reserves the next
// contiguous logical submission number for the caller's transaction.
func (r *ExperimentValidationRepository) NextAttemptNumberInTx(ctx context.Context, tx pgx.Tx, experimentID, evaluationID string) (int, error) {
	if r == nil || r.db == nil || tx == nil ||
		strings.TrimSpace(experimentID) != experimentID || experimentID == "" ||
		strings.TrimSpace(evaluationID) != evaluationID || !strings.HasPrefix(evaluationID, "evaluation_") {
		return 0, ErrInvalidValidationRecord
	}
	var locked string
	err := tx.QueryRow(ctx, `SELECT evaluation_id FROM cip.experiment_validation_evaluation_manifests
		WHERE experiment_id=$1 AND evaluation_id=$2 FOR UPDATE`, experimentID, evaluationID).Scan(&locked)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, ErrValidationManifestNotFound
	}
	if err != nil {
		return 0, fmt.Errorf("lock validation manifest for next attempt: %w", err)
	}
	var next int
	if err := tx.QueryRow(ctx, `SELECT COALESCE(MAX(attempt_number),0)+1
		FROM cip.experiment_validation_evaluation_attempts
		WHERE experiment_id=$1 AND evaluation_id=$2`, experimentID, evaluationID).Scan(&next); err != nil {
		return 0, fmt.Errorf("read next validation attempt number: %w", err)
	}
	if next < 1 || next > 1000 {
		return 0, ErrValidationAttemptSequence
	}
	return next, nil
}

// RecordAttemptInTx appends a verified attempt without committing. It is used
// to make queue admission and the immutable accepted/failed outcome atomic.
func (r *ExperimentValidationRepository) RecordAttemptInTx(ctx context.Context, tx pgx.Tx, experimentID, evaluationID string, attempt experiment.ValidationEvaluationAttempt) (bool, error) {
	if r == nil || r.db == nil || tx == nil ||
		strings.TrimSpace(experimentID) != experimentID || experimentID == "" || attempt.EvaluationID != evaluationID {
		return false, ErrInvalidValidationRecord
	}
	if err := attempt.Validate(); err != nil {
		return false, fmt.Errorf("%w: attempt: %v", ErrInvalidValidationRecord, err)
	}
	var locked string
	err := tx.QueryRow(ctx, `SELECT evaluation_id FROM cip.experiment_validation_evaluation_manifests
		WHERE experiment_id=$1 AND evaluation_id=$2 FOR UPDATE`, experimentID, evaluationID).Scan(&locked)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, ErrValidationManifestNotFound
	}
	if err != nil {
		return false, fmt.Errorf("lock validation manifest: %w", err)
	}
	payload, err := json.Marshal(attempt)
	if err != nil {
		return false, fmt.Errorf("encode validation attempt: %w", err)
	}
	canonical, err := canonicalValidationJSON(ctx, tx, payload)
	if err != nil {
		return false, err
	}
	digest := validationDigest(canonical)
	tag, err := tx.Exec(ctx, `INSERT INTO cip.experiment_validation_evaluation_attempts
		(experiment_id,evaluation_id,attempt_number,outcome,error_code,job_id,occurred_at,attempt_fingerprint,attempt_payload,attempt_sha256)
		VALUES ($1,$2,$3,$4,NULLIF($5,''),NULLIF($6,'')::uuid,$7,$8,$9::jsonb,$10) ON CONFLICT DO NOTHING`,
		experimentID, evaluationID, attempt.AttemptNumber, string(attempt.Outcome), attempt.ErrorCode,
		attempt.JobID, attempt.OccurredAt, attempt.Fingerprint, canonical, digest)
	if err != nil {
		return false, fmt.Errorf("insert immutable validation attempt: %w", err)
	}
	if tag.RowsAffected() == 0 {
		var existing, existingDigest, existingJobID string
		err := tx.QueryRow(ctx, `SELECT attempt_payload::text,attempt_sha256,COALESCE(job_id::text,'')
			FROM cip.experiment_validation_evaluation_attempts
			WHERE experiment_id=$1 AND evaluation_id=$2 AND attempt_number=$3 FOR SHARE`,
			experimentID, evaluationID, attempt.AttemptNumber).Scan(&existing, &existingDigest, &existingJobID)
		if errors.Is(err, pgx.ErrNoRows) {
			return false, ErrValidationRecordConflict
		}
		if err != nil {
			return false, fmt.Errorf("read existing validation attempt: %w", err)
		}
		if validationDigest(existing) != existingDigest || existingDigest != digest ||
			existing != canonical || existingJobID != attempt.JobID {
			return false, ErrValidationRecordConflict
		}
		return false, nil
	}
	var previous int
	if err := tx.QueryRow(ctx, `SELECT COALESCE(MAX(attempt_number),0) FROM cip.experiment_validation_evaluation_attempts
		WHERE experiment_id=$1 AND evaluation_id=$2 AND attempt_number < $3`,
		experimentID, evaluationID, attempt.AttemptNumber).Scan(&previous); err != nil {
		return false, fmt.Errorf("read prior validation attempt: %w", err)
	}
	if attempt.AttemptNumber != previous+1 {
		return false, fmt.Errorf("%w: got %d after %d", ErrValidationAttemptSequence, attempt.AttemptNumber, previous)
	}
	if previous > 0 {
		var previousAt time.Time
		if err := tx.QueryRow(ctx, `SELECT occurred_at FROM cip.experiment_validation_evaluation_attempts
			WHERE experiment_id=$1 AND evaluation_id=$2 AND attempt_number=$3`,
			experimentID, evaluationID, previous).Scan(&previousAt); err != nil {
			return false, fmt.Errorf("read previous validation attempt timestamp: %w", err)
		}
		if attempt.OccurredAt.Before(previousAt) {
			return false, fmt.Errorf("%w: attempt timestamp precedes previous attempt", ErrInvalidValidationRecord)
		}
	}
	var later int
	if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM cip.experiment_validation_evaluation_attempts
		WHERE experiment_id=$1 AND evaluation_id=$2 AND attempt_number > $3`,
		experimentID, evaluationID, attempt.AttemptNumber).Scan(&later); err != nil {
		return false, fmt.Errorf("check later validation attempts: %w", err)
	}
	if later != 0 {
		return false, ErrValidationAttemptSequence
	}
	return true, nil
}

func (r *ExperimentValidationRepository) ListAttempts(ctx context.Context, experimentID, evaluationID string) ([]experiment.ValidationEvaluationAttempt, error) {
	if r == nil || r.db == nil {
		return nil, errors.New("validation repository is not initialized")
	}
	if strings.TrimSpace(experimentID) != experimentID || experimentID == "" || strings.TrimSpace(evaluationID) != evaluationID {
		return nil, ErrInvalidValidationRecord
	}
	if _, err := r.GetManifest(ctx, experimentID, evaluationID); err != nil {
		return nil, err
	}
	queryDB, ok := r.db.(interface {
		Query(context.Context, string, ...any) (pgx.Rows, error)
	})
	if !ok {
		return nil, errors.New("validation repository database does not support row queries")
	}
	rows, err := queryDB.Query(ctx,
		`SELECT attempt_number,attempt_payload::text,attempt_sha256,outcome,COALESCE(error_code, ''),COALESCE(job_id::text,''),occurred_at,attempt_fingerprint
         FROM cip.experiment_validation_evaluation_attempts
         WHERE experiment_id=$1 AND evaluation_id=$2 ORDER BY attempt_number`, experimentID, evaluationID)
	if err != nil {
		return nil, fmt.Errorf("query validation attempt history: %w", err)
	}
	defer rows.Close()
	attempts := make([]experiment.ValidationEvaluationAttempt, 0)
	expected := 1
	var previousAt time.Time
	for rows.Next() {
		var number int
		var payload, digest, outcome, errorCode, jobID, fingerprint string
		var occurredAt time.Time
		if err := rows.Scan(&number, &payload, &digest, &outcome, &errorCode, &jobID, &occurredAt, &fingerprint); err != nil {
			return nil, fmt.Errorf("scan validation attempt: %w", err)
		}
		if validationDigest(payload) != digest {
			return nil, fmt.Errorf("%w: attempt JSONB digest mismatch", ErrInvalidValidationRecord)
		}
		var attempt experiment.ValidationEvaluationAttempt
		if err := json.Unmarshal([]byte(payload), &attempt); err != nil {
			return nil, fmt.Errorf("%w: decode attempt: %v", ErrInvalidValidationRecord, err)
		}
		if number != expected || attempt.AttemptNumber != number || attempt.EvaluationID != evaluationID ||
			string(attempt.Outcome) != outcome || attempt.ErrorCode != errorCode || attempt.JobID != jobID ||
			!attempt.OccurredAt.Equal(occurredAt) || attempt.Fingerprint != fingerprint {
			return nil, fmt.Errorf("%w: normalized attempt columns differ from payload or history contains a gap", ErrInvalidValidationRecord)
		}
		if err := attempt.Validate(); err != nil {
			return nil, fmt.Errorf("%w: attempt integrity validation: %v", ErrInvalidValidationRecord, err)
		}
		if expected > 1 && attempt.OccurredAt.Before(previousAt) {
			return nil, fmt.Errorf("%w: attempt timestamps are not chronological", ErrInvalidValidationRecord)
		}
		attempts = append(attempts, attempt)
		previousAt = attempt.OccurredAt
		expected++
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate validation attempts: %w", err)
	}
	return attempts, nil
}

type ValidationEvaluationRunBinding struct {
	RunID            string
	InputFingerprint string
	JobID            string
	EvaluationRole   string
}

// ListManifests enumerates all manifests for one persisted protocol and
// integrity-reads each immutable payload before returning it.
func (r *ExperimentValidationRepository) ListManifests(ctx context.Context, experimentID, protocolFingerprint string) ([]experiment.ValidationEvaluationManifest, error) {
	if r == nil || r.db == nil || !validValidationRecordKey(experimentID, protocolFingerprint) {
		return nil, ErrInvalidValidationRecord
	}
	queryDB, ok := r.db.(interface {
		Query(context.Context, string, ...any) (pgx.Rows, error)
	})
	if !ok {
		return nil, errors.New("validation repository database does not support row queries")
	}
	rows, err := queryDB.Query(ctx, `SELECT evaluation_id FROM cip.experiment_validation_evaluation_manifests
		WHERE experiment_id=$1 AND protocol_fingerprint=$2 ORDER BY evaluation_id`, experimentID, protocolFingerprint)
	if err != nil {
		return nil, fmt.Errorf("list validation manifests: %w", err)
	}
	defer rows.Close()
	ids := make([]string, 0)
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("scan validation evaluation ID: %w", err)
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate validation manifests: %w", err)
	}
	out := make([]experiment.ValidationEvaluationManifest, 0, len(ids))
	for _, id := range ids {
		manifest, err := r.GetManifest(ctx, experimentID, id)
		if err != nil {
			return nil, fmt.Errorf("integrity-read validation manifest %s: %w", id, err)
		}
		if manifest.ProtocolFingerprint != protocolFingerprint {
			return nil, fmt.Errorf("%w: manifest protocol mismatch", ErrInvalidValidationRecord)
		}
		out = append(out, manifest)
	}
	return out, nil
}

// GetRunBinding returns the immutable M13 run bound to an evaluation. Absence
// means the evaluation has not entered its execution lifecycle yet.
func (r *ExperimentValidationRepository) GetRunBinding(ctx context.Context, experimentID, evaluationID string) (ValidationEvaluationRunBinding, error) {
	if r == nil || r.db == nil || strings.TrimSpace(experimentID) != experimentID || experimentID == "" || strings.TrimSpace(evaluationID) != evaluationID || evaluationID == "" {
		return ValidationEvaluationRunBinding{}, ErrInvalidValidationRecord
	}
	var binding ValidationEvaluationRunBinding
	err := r.db.QueryRow(ctx, `SELECT run_id,input_fingerprint,job_id::text,evaluation_role FROM cip.experiment_validation_evaluation_runs WHERE experiment_id=$1 AND evaluation_id=$2`, experimentID, evaluationID).Scan(&binding.RunID, &binding.InputFingerprint, &binding.JobID, &binding.EvaluationRole)
	if errors.Is(err, pgx.ErrNoRows) {
		return ValidationEvaluationRunBinding{}, ErrValidationEvaluationRunNotFound
	}
	if err != nil {
		return ValidationEvaluationRunBinding{}, fmt.Errorf("read validation evaluation run binding: %w", err)
	}
	if binding.RunID == "" || binding.JobID == "" || binding.EvaluationRole == "" || !isLowercaseSHA256(binding.InputFingerprint) {
		return ValidationEvaluationRunBinding{}, fmt.Errorf("%w: invalid run binding columns", ErrInvalidValidationRecord)
	}
	return binding, nil
}

// GetFinalTestRunBinding resolves only the protocol-declared final-test execution.
// The binding is accepted only when its queue job has a persisted accepted attempt.
func (r *ExperimentValidationRepository) GetFinalTestRunBinding(
	ctx context.Context, experimentID, protocolFingerprint string,
) (string, string, error) {
	protocol, err := r.GetProtocol(ctx, experimentID, protocolFingerprint)
	if err != nil {
		return "", "", err
	}
	expected, err := experiment.BuildValidationEvaluationManifest(
		protocol, experiment.ValidationRoleFinalTest, protocol.FinalTest.ID,
	)
	if err != nil {
		return "", "", fmt.Errorf("%w: derive final-test manifest: %v", ErrInvalidValidationRecord, err)
	}
	manifest, err := r.GetManifest(ctx, experimentID, expected.EvaluationID)
	if err != nil {
		return "", "", err
	}
	if manifest.Role != experiment.ValidationRoleFinalTest ||
		manifest.ProtocolFingerprint != protocolFingerprint ||
		manifest.Fingerprint != expected.Fingerprint {
		return "", "", fmt.Errorf("%w: persisted manifest is not the declared final-test source", ErrInvalidValidationRecord)
	}
	binding, err := r.GetRunBinding(ctx, experimentID, manifest.EvaluationID)
	if err != nil {
		return "", "", err
	}
	if binding.EvaluationRole != string(experiment.ValidationRoleFinalTest) ||
		binding.InputFingerprint != manifest.InputFingerprint {
		return "", "", fmt.Errorf("%w: final-test run binding differs from persisted manifest", ErrInvalidValidationRecord)
	}
	attempts, err := r.ListAttempts(ctx, experimentID, manifest.EvaluationID)
	if err != nil {
		return "", "", err
	}
	accepted := false
	for _, attempt := range attempts {
		if attempt.Outcome == experiment.ValidationAttemptAccepted && attempt.JobID == binding.JobID {
			accepted = true
			break
		}
	}
	if !accepted {
		return "", "", fmt.Errorf("%w: final-test binding has no matching accepted queue attempt", ErrInvalidValidationRecord)
	}
	return binding.RunID, binding.InputFingerprint, nil
}

func (r *ExperimentValidationRepository) validateStoreIdentity(experimentID string, createdAt time.Time) error {
	if r == nil || r.db == nil {
		return errors.New("validation repository is not initialized")
	}
	if strings.TrimSpace(experimentID) != experimentID || experimentID == "" || createdAt.IsZero() || createdAt.Location() != time.UTC {
		return fmt.Errorf("%w: canonical experiment UUID and explicit UTC timestamp are required", ErrInvalidValidationRecord)
	}
	return nil
}

func validValidationRecordKey(experimentID, fingerprint string) bool {
	return strings.TrimSpace(experimentID) == experimentID && experimentID != "" && isLowercaseSHA256(fingerprint)
}

func canonicalValidationJSON(ctx context.Context, tx pgx.Tx, payload []byte) (string, error) {
	var canonical string
	if err := tx.QueryRow(ctx, "SELECT $1::jsonb::text", string(payload)).Scan(&canonical); err != nil {
		return "", fmt.Errorf("canonicalize validation JSONB: %w", err)
	}
	return canonical, nil
}

func validationDigest(payload string) string {
	sum := sha256.Sum256([]byte(payload))
	return hex.EncodeToString(sum[:])
}
