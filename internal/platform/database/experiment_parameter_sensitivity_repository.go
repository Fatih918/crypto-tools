package database

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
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
	ErrSensitivityPlanNotFound  = errors.New("parameter sensitivity plan not found")
	ErrSensitivityPlanConflict  = errors.New("parameter sensitivity plan conflicts with immutable persisted plan")
	ErrInvalidSensitivityRecord = errors.New("invalid parameter sensitivity record")
)

type ExperimentParameterSensitivityRepository struct {
	db         experimentDB
	selections *ExperimentSelectionRepository
}

func NewExperimentParameterSensitivityRepository(db experimentDB) (*ExperimentParameterSensitivityRepository, error) {
	if db == nil {
		return nil, errors.New("PostgreSQL database is required")
	}
	selections, err := NewExperimentSelectionRepository(db)
	if err != nil {
		return nil, err
	}
	return &ExperimentParameterSensitivityRepository{db: db, selections: selections}, nil
}

// Store persists the immutable sensitivity envelope and its bounded candidate
// rows atomically. Parent plan and selection evidence are always loaded from
// their canonical stores; callers cannot substitute source artifacts.
func (r *ExperimentParameterSensitivityRepository) Store(ctx context.Context, experimentID string, sensitivity experiment.ParameterSensitivityPlan, definition strategy.Definition, createdAt time.Time) (bool, error) {
	if r == nil || r.db == nil || r.selections == nil {
		return false, errors.New("sensitivity repository is not initialized")
	}
	if strings.TrimSpace(experimentID) != experimentID || experimentID == "" || createdAt.IsZero() || createdAt.Location() != time.UTC {
		return false, fmt.Errorf("%w: canonical experiment ID and explicit UTC timestamp are required", ErrInvalidSensitivityRecord)
	}
	var planPayload string
	if err := r.db.QueryRow(ctx, "SELECT plan_payload::text FROM cip.experiments WHERE experiment_id=$1", experimentID).Scan(&planPayload); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return false, ErrExperimentNotFound
		}
		return false, fmt.Errorf("read immutable experiment plan: %w", err)
	}
	var parent experiment.Plan
	if err := json.Unmarshal([]byte(planPayload), &parent); err != nil {
		return false, fmt.Errorf("%w: decode parent plan: %v", ErrInvalidSensitivityRecord, err)
	}
	artifact, err := r.selections.Get(ctx, experimentID, sensitivity.SelectionArtifactFingerprint)
	if err != nil {
		return false, fmt.Errorf("read immutable selection artifact: %w", err)
	}
	if err := experiment.ValidateParameterSensitivityPlan(sensitivity, parent, artifact, definition); err != nil {
		return false, fmt.Errorf("%w: validate sensitivity plan: %v", ErrInvalidSensitivityRecord, err)
	}
	payload, err := json.Marshal(sensitivity)
	if err != nil {
		return false, fmt.Errorf("encode sensitivity plan: %w", err)
	}
	canonical, err := canonicalSensitivityJSON(ctx, r.db, payload)
	if err != nil {
		return false, err
	}
	digest := sensitivityDigest(canonical)

	tx, err := r.db.Begin(ctx)
	if err != nil {
		return false, fmt.Errorf("begin sensitivity persistence: %w", err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	tag, err := tx.Exec(ctx, `INSERT INTO cip.experiment_parameter_sensitivity_plans
        (experiment_id,sensitivity_fingerprint,source_plan_fingerprint,selection_artifact_fingerprint,
         dataset_fingerprint,baseline_trial_id,candidate_count,schema_version,plan_payload,plan_sha256,created_at)
        VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9::jsonb,$10,$11) ON CONFLICT DO NOTHING`,
		experimentID, sensitivity.Fingerprint, sensitivity.SourcePlanFingerprint, sensitivity.SelectionArtifactFingerprint,
		sensitivity.DatasetFingerprint, sensitivity.Baseline.TrialID, len(sensitivity.Candidates),
		sensitivity.SchemaVersion, canonical, digest, createdAt)
	if err != nil {
		return false, fmt.Errorf("insert immutable sensitivity plan: %w", err)
	}
	if tag.RowsAffected() == 0 {
		var existing, existingDigest string
		err := tx.QueryRow(ctx, `SELECT plan_payload::text,plan_sha256 FROM cip.experiment_parameter_sensitivity_plans
            WHERE experiment_id=$1 AND sensitivity_fingerprint=$2 FOR SHARE`, experimentID, sensitivity.Fingerprint).Scan(&existing, &existingDigest)
		if errors.Is(err, pgx.ErrNoRows) {
			return false, ErrSensitivityPlanConflict
		}
		if err != nil {
			return false, fmt.Errorf("read existing sensitivity plan: %w", err)
		}
		if sensitivityDigest(existing) != existingDigest || existingDigest != digest || existing != canonical {
			return false, ErrSensitivityPlanConflict
		}
		if err := tx.Commit(ctx); err != nil {
			return false, fmt.Errorf("commit sensitivity replay: %w", err)
		}
		// A matching parent payload is not sufficient for idempotency: child
		// candidate rows are part of the immutable artifact and may have been
		// corrupted or incompletely written by an out-of-band actor. Re-read
		// through the full integrity boundary before accepting a replay.
		if _, err := r.Get(ctx, experimentID, sensitivity.Fingerprint, definition); err != nil {
			return false, fmt.Errorf("verify existing sensitivity replay: %w", err)
		}
		return false, nil
	}
	for _, candidate := range sensitivity.Candidates {
		candidatePayload, err := json.Marshal(candidate)
		if err != nil {
			return false, fmt.Errorf("encode sensitivity candidate: %w", err)
		}
		if _, err := tx.Exec(ctx, `INSERT INTO cip.experiment_parameter_sensitivity_candidates
            (experiment_id,sensitivity_fingerprint,candidate_id,ordinal,parameter_name,direction,
             parameter_fingerprint,input_fingerprint,parameters,candidate_payload)
            VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9::jsonb,$10::jsonb)`,
			experimentID, sensitivity.Fingerprint, candidate.ID, candidate.Ordinal, candidate.ParameterName,
			string(candidate.Direction), candidate.ParameterFingerprint, candidate.InputFingerprint,
			string(candidate.Parameters), string(candidatePayload)); err != nil {
			return false, fmt.Errorf("insert immutable sensitivity candidate %q: %w", candidate.ID, err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return false, fmt.Errorf("commit sensitivity plan and candidates: %w", err)
	}
	return true, nil
}

// Get verifies the JSONB digest, normalized columns, exact candidate rows,
// parent plan, selection artifact, and reconstructed domain plan before return.
func (r *ExperimentParameterSensitivityRepository) Get(ctx context.Context, experimentID, fingerprint string, definition strategy.Definition) (experiment.ParameterSensitivityPlan, error) {
	if r == nil || r.db == nil || r.selections == nil {
		return experiment.ParameterSensitivityPlan{}, errors.New("sensitivity repository is not initialized")
	}
	if strings.TrimSpace(experimentID) != experimentID || experimentID == "" || len(fingerprint) != 64 {
		return experiment.ParameterSensitivityPlan{}, ErrInvalidSensitivityRecord
	}
	tx, err := r.db.Begin(ctx)
	if err != nil {
		return experiment.ParameterSensitivityPlan{}, fmt.Errorf("begin sensitivity read: %w", err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	var payload, digest, sourcePlan, selectionFingerprint, dataset, baseline string
	var count, schema int
	err = tx.QueryRow(ctx, `SELECT plan_payload::text,plan_sha256,source_plan_fingerprint,selection_artifact_fingerprint,
        dataset_fingerprint,baseline_trial_id,candidate_count,schema_version
        FROM cip.experiment_parameter_sensitivity_plans WHERE experiment_id=$1 AND sensitivity_fingerprint=$2`,
		experimentID, fingerprint).Scan(&payload, &digest, &sourcePlan, &selectionFingerprint, &dataset, &baseline, &count, &schema)
	if errors.Is(err, pgx.ErrNoRows) {
		return experiment.ParameterSensitivityPlan{}, ErrSensitivityPlanNotFound
	}
	if err != nil {
		return experiment.ParameterSensitivityPlan{}, fmt.Errorf("read sensitivity plan: %w", err)
	}
	if sensitivityDigest(payload) != digest {
		return experiment.ParameterSensitivityPlan{}, fmt.Errorf("%w: JSONB digest mismatch", ErrInvalidSensitivityRecord)
	}
	var stored experiment.ParameterSensitivityPlan
	if err := json.Unmarshal([]byte(payload), &stored); err != nil {
		return experiment.ParameterSensitivityPlan{}, fmt.Errorf("%w: decode plan: %v", ErrInvalidSensitivityRecord, err)
	}
	if stored.Fingerprint != fingerprint || stored.SourcePlanFingerprint != sourcePlan ||
		stored.SelectionArtifactFingerprint != selectionFingerprint || stored.DatasetFingerprint != dataset ||
		stored.Baseline.TrialID != baseline || len(stored.Candidates) != count || stored.SchemaVersion != schema {
		return experiment.ParameterSensitivityPlan{}, fmt.Errorf("%w: normalized columns differ from payload", ErrInvalidSensitivityRecord)
	}
	rows, err := tx.Query(ctx, `SELECT candidate_id,ordinal,parameter_name,direction,parameter_fingerprint,input_fingerprint,
        parameters::text,candidate_payload::text FROM cip.experiment_parameter_sensitivity_candidates
        WHERE experiment_id=$1 AND sensitivity_fingerprint=$2 ORDER BY ordinal`, experimentID, fingerprint)
	if err != nil {
		return experiment.ParameterSensitivityPlan{}, fmt.Errorf("read sensitivity candidate rows: %w", err)
	}
	candidates := make([]experiment.ParameterSensitivityCandidate, 0, count)
	for rows.Next() {
		var id, name, direction, paramFP, inputFP, params, candidateJSON string
		var ordinal int
		if err := rows.Scan(&id, &ordinal, &name, &direction, &paramFP, &inputFP, &params, &candidateJSON); err != nil {
			rows.Close()
			return experiment.ParameterSensitivityPlan{}, fmt.Errorf("scan sensitivity candidate: %w", err)
		}
		var candidate experiment.ParameterSensitivityCandidate
		if err := json.Unmarshal([]byte(candidateJSON), &candidate); err != nil {
			rows.Close()
			return experiment.ParameterSensitivityPlan{}, fmt.Errorf("%w: decode candidate: %v", ErrInvalidSensitivityRecord, err)
		}
		canonicalCandidateParams, canonicalErr := canonicalSensitivityRawJSON(candidate.Parameters)
		canonicalRowParams, rowErr := canonicalSensitivityRawJSON(json.RawMessage(params))
		if canonicalErr != nil || rowErr != nil || candidate.ID != id || candidate.Ordinal != ordinal || candidate.ParameterName != name ||
			string(candidate.Direction) != direction || candidate.ParameterFingerprint != paramFP ||
			candidate.InputFingerprint != inputFP || string(canonicalCandidateParams) != string(canonicalRowParams) {
			rows.Close()
			return experiment.ParameterSensitivityPlan{}, fmt.Errorf("%w: candidate normalized columns differ from payload", ErrInvalidSensitivityRecord)
		}
		candidate.Parameters = canonicalCandidateParams
		candidates = append(candidates, candidate)
	}
	rowsErr := rows.Err()
	rows.Close()
	if rowsErr != nil {
		return experiment.ParameterSensitivityPlan{}, fmt.Errorf("iterate sensitivity candidates: %w", rowsErr)
	}
	if len(candidates) != count {
		return experiment.ParameterSensitivityPlan{}, fmt.Errorf("%w: candidate row count mismatch", ErrInvalidSensitivityRecord)
	}
	// JSONB canonicalizes nested parameter objects and numbers. Normalize
	// the copy embedded in the parent payload before comparing it with the
	// independently persisted candidate rows; otherwise semantically equal
	// JSON values can differ only because one side passed through JSONB.
	for i := range stored.Candidates {
		normalized, normalizeErr := canonicalSensitivityRawJSON(stored.Candidates[i].Parameters)
		if normalizeErr != nil {
			return experiment.ParameterSensitivityPlan{}, fmt.Errorf("%w: canonicalize plan candidate parameters: %v", ErrInvalidSensitivityRecord, normalizeErr)
		}
		stored.Candidates[i].Parameters = normalized
	}
	for i := range candidates {
		if !reflect.DeepEqual(candidates[i], stored.Candidates[i]) {
			return experiment.ParameterSensitivityPlan{}, fmt.Errorf("%w: candidate row order or content mismatch", ErrInvalidSensitivityRecord)
		}
	}
	stored.Candidates = candidates
	var parentPayload string
	if err := tx.QueryRow(ctx, "SELECT plan_payload::text FROM cip.experiments WHERE experiment_id=$1", experimentID).Scan(&parentPayload); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return experiment.ParameterSensitivityPlan{}, ErrExperimentNotFound
		}
		return experiment.ParameterSensitivityPlan{}, fmt.Errorf("read parent plan: %w", err)
	}
	var parent experiment.Plan
	if err := json.Unmarshal([]byte(parentPayload), &parent); err != nil {
		return experiment.ParameterSensitivityPlan{}, fmt.Errorf("%w: decode parent plan: %v", ErrInvalidSensitivityRecord, err)
	}
	if parent.Fingerprint != stored.SourcePlanFingerprint {
		return experiment.ParameterSensitivityPlan{}, fmt.Errorf("%w: parent plan fingerprint mismatch", ErrInvalidSensitivityRecord)
	}
	if err := tx.Commit(ctx); err != nil {
		return experiment.ParameterSensitivityPlan{}, fmt.Errorf("commit sensitivity read: %w", err)
	}
	artifact, err := r.selections.Get(ctx, experimentID, stored.SelectionArtifactFingerprint)
	if err != nil {
		return experiment.ParameterSensitivityPlan{}, fmt.Errorf("read selection source: %w", err)
	}
	if err := experiment.ValidateParameterSensitivityPlan(stored, parent, artifact, definition); err != nil {
		return experiment.ParameterSensitivityPlan{}, fmt.Errorf("%w: domain reconstruction failed: %v", ErrInvalidSensitivityRecord, err)
	}
	return stored, nil
}

func canonicalSensitivityJSON(ctx context.Context, db interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}, payload []byte) (string, error) {
	var canonical string
	if err := db.QueryRow(ctx, "SELECT ($1::jsonb)::text", string(payload)).Scan(&canonical); err != nil {
		return "", fmt.Errorf("canonicalize sensitivity JSONB: %w", err)
	}
	return canonical, nil
}
func sensitivityDigest(payload string) string {
	sum := sha256.Sum256([]byte(payload))
	return hex.EncodeToString(sum[:])
}

func canonicalSensitivityRawJSON(raw json.RawMessage) ([]byte, error) {
	var value any
	decoder := json.NewDecoder(strings.NewReader(string(raw)))
	decoder.UseNumber()
	if err := decoder.Decode(&value); err != nil {
		return nil, err
	}
	return json.Marshal(value)
}
