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
	ErrValidationReportNotFound = errors.New("validation report not found")
	ErrValidationReportConflict = errors.New("validation report conflicts with immutable persisted artifact")
	ErrInvalidValidationReport  = errors.New("invalid validation report artifact")
)

type ExperimentValidationReportRepository struct {
	db             experimentDB
	uncertainties  *ExperimentValidationUncertaintyRepository
	stressEvidence *ExperimentExecutionStressEvidenceRepository
}

func NewExperimentValidationReportRepository(db backtestRunDB) (*ExperimentValidationReportRepository, error) {
	if db == nil {
		return nil, errors.New("PostgreSQL database is required")
	}
	uncertainties, err := NewExperimentValidationUncertaintyRepository(db)
	if err != nil {
		return nil, err
	}
	stressEvidence, err := NewExperimentExecutionStressEvidenceRepository(db)
	if err != nil {
		return nil, err
	}
	return &ExperimentValidationReportRepository{db: db, uncertainties: uncertainties, stressEvidence: stressEvidence}, nil
}

// Store persists a report only when its protocol exactly matches the
// integrity-verified immutable protocol record. Identical replays are idempotent.
func (r *ExperimentValidationReportRepository) Store(ctx context.Context, experimentID string, artifact experiment.ValidationReportArtifact, createdAt time.Time) (bool, error) {
	if r == nil || r.db == nil || r.uncertainties == nil || r.stressEvidence == nil || strings.TrimSpace(experimentID) != experimentID || experimentID == "" || createdAt.IsZero() || createdAt.Location() != time.UTC {
		return false, fmt.Errorf("%w: canonical experiment ID and UTC timestamp are required", ErrInvalidValidationReport)
	}
	if artifact.ExperimentID != experimentID {
		return false, fmt.Errorf("%w: artifact experiment identity mismatch", ErrInvalidValidationReport)
	}
	if artifact.Uncertainty.Status == "available" {
		verified, err := r.uncertainties.Get(ctx, experimentID, artifact.Protocol.Fingerprint)
		if err != nil {
			return false, fmt.Errorf("%w: resolve persisted uncertainty evidence: %v", ErrInvalidValidationReport, err)
		}
		if artifact.Uncertainty.SourceID != verified.RunID || artifact.Uncertainty.SourceFingerprint != verified.SourceFingerprint ||
			artifact.Uncertainty.Method != verified.Method || artifact.Uncertainty.LowerBound != verified.LowerBound ||
			artifact.Uncertainty.UpperBound != verified.UpperBound {
			return false, fmt.Errorf("%w: report uncertainty differs from verified final-test artifact", ErrInvalidValidationReport)
		}
	}
	if err := r.verifyRobustnessSource(ctx, experimentID, artifact.Robustness); err != nil {
		return false, err
	}
	if err := artifact.Validate(); err != nil {
		return false, fmt.Errorf("%w: %v", ErrInvalidValidationReport, err)
	}
	tx, err := r.db.Begin(ctx)
	if err != nil {
		return false, fmt.Errorf("begin validation report persistence: %w", err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	var protocolPayload, protocolDigest string
	err = tx.QueryRow(ctx, `SELECT protocol_payload::text,protocol_sha256 FROM cip.experiment_validation_protocols
		WHERE experiment_id=$1 AND protocol_fingerprint=$2 FOR SHARE`, experimentID, artifact.Protocol.Fingerprint).Scan(&protocolPayload, &protocolDigest)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, ErrValidationProtocolNotFound
	}
	if err != nil {
		return false, fmt.Errorf("read parent validation protocol: %w", err)
	}
	if validationDigest(protocolPayload) != protocolDigest {
		return false, fmt.Errorf("%w: parent protocol digest mismatch", ErrInvalidValidationReport)
	}
	var protocol experiment.ValidationProtocol
	if err := json.Unmarshal([]byte(protocolPayload), &protocol); err != nil {
		return false, fmt.Errorf("%w: decode parent protocol: %v", ErrInvalidValidationReport, err)
	}
	if err := protocol.Validate(); err != nil || !reflect.DeepEqual(protocol, artifact.Protocol) {
		return false, fmt.Errorf("%w: report protocol differs from persisted protocol", ErrInvalidValidationReport)
	}
	payload, err := json.Marshal(artifact)
	if err != nil {
		return false, fmt.Errorf("encode validation report: %w", err)
	}
	canonical, err := canonicalValidationJSON(ctx, tx, payload)
	if err != nil {
		return false, err
	}
	digest := validationDigest(canonical)
	tag, err := tx.Exec(ctx, `INSERT INTO cip.experiment_validation_reports
		(experiment_id,protocol_fingerprint,artifact_schema_version,artifact_fingerprint,promotion_eligible,artifact_payload,artifact_sha256,created_at)
		VALUES($1,$2,$3,$4,$5,$6::jsonb,$7,$8) ON CONFLICT DO NOTHING`,
		experimentID, artifact.Protocol.Fingerprint, artifact.SchemaVersion, artifact.Fingerprint, artifact.PromotionEligible, canonical, digest, createdAt)
	if err != nil {
		return false, fmt.Errorf("insert immutable validation report: %w", err)
	}
	if tag.RowsAffected() == 0 {
		var existing, existingDigest, existingFingerprint string
		var schema int
		var eligible bool
		err := tx.QueryRow(ctx, `SELECT artifact_payload::text,artifact_sha256,artifact_fingerprint,artifact_schema_version,promotion_eligible
			FROM cip.experiment_validation_reports WHERE experiment_id=$1 AND protocol_fingerprint=$2 AND artifact_fingerprint=$3 FOR SHARE`, experimentID, artifact.Protocol.Fingerprint, artifact.Fingerprint).
			Scan(&existing, &existingDigest, &existingFingerprint, &schema, &eligible)
		if errors.Is(err, pgx.ErrNoRows) {
			return false, ErrValidationReportConflict
		}
		if err != nil {
			return false, fmt.Errorf("read existing validation report: %w", err)
		}
		if validationDigest(existing) != existingDigest || existingDigest != digest || existing != canonical ||
			existingFingerprint != artifact.Fingerprint || schema != artifact.SchemaVersion || eligible != artifact.PromotionEligible {
			return false, ErrValidationReportConflict
		}
		if err := tx.Commit(ctx); err != nil {
			return false, fmt.Errorf("commit validation report replay: %w", err)
		}
		return false, nil
	}
	if err := tx.Commit(ctx); err != nil {
		return false, fmt.Errorf("commit validation report: %w", err)
	}
	return true, nil
}

// Get verifies the JSONB digest, normalized columns, embedded protocol and
// every derived promotion decision before returning the report.
func (r *ExperimentValidationReportRepository) Get(ctx context.Context, experimentID, protocolFingerprint string) (experiment.ValidationReportArtifact, error) {
	if r == nil || r.db == nil || r.uncertainties == nil || strings.TrimSpace(experimentID) != experimentID || experimentID == "" || !validValidationRecordKey(experimentID, protocolFingerprint) {
		return experiment.ValidationReportArtifact{}, ErrInvalidValidationReport
	}
	var payload, digest, fingerprint string
	var schema int
	var eligible bool
	err := r.db.QueryRow(ctx, `SELECT artifact_payload::text,artifact_sha256,artifact_fingerprint,artifact_schema_version,promotion_eligible
		FROM cip.experiment_validation_reports WHERE experiment_id=$1 AND protocol_fingerprint=$2
		ORDER BY created_at DESC, artifact_fingerprint DESC LIMIT 1`, experimentID, protocolFingerprint).
		Scan(&payload, &digest, &fingerprint, &schema, &eligible)
	if errors.Is(err, pgx.ErrNoRows) {
		return experiment.ValidationReportArtifact{}, ErrValidationReportNotFound
	}
	if err != nil {
		return experiment.ValidationReportArtifact{}, fmt.Errorf("read validation report: %w", err)
	}
	if validationDigest(payload) != digest {
		return experiment.ValidationReportArtifact{}, fmt.Errorf("%w: JSONB digest mismatch", ErrInvalidValidationReport)
	}
	var artifact experiment.ValidationReportArtifact
	if err := json.Unmarshal([]byte(payload), &artifact); err != nil {
		return experiment.ValidationReportArtifact{}, fmt.Errorf("%w: decode payload: %v", ErrInvalidValidationReport, err)
	}
	if artifact.ExperimentID != experimentID || artifact.Protocol.Fingerprint != protocolFingerprint ||
		artifact.Fingerprint != fingerprint || artifact.SchemaVersion != schema || artifact.PromotionEligible != eligible {
		return experiment.ValidationReportArtifact{}, fmt.Errorf("%w: normalized columns differ from payload", ErrInvalidValidationReport)
	}
	if err := artifact.Validate(); err != nil {
		return experiment.ValidationReportArtifact{}, fmt.Errorf("%w: artifact validation: %v", ErrInvalidValidationReport, err)
	}
	if err := r.verifyRobustnessSource(ctx, experimentID, artifact.Robustness); err != nil {
		return experiment.ValidationReportArtifact{}, err
	}
	if artifact.Uncertainty.Status == "available" {
		verified, err := r.uncertainties.Get(ctx, experimentID, protocolFingerprint)
		if err != nil {
			return experiment.ValidationReportArtifact{}, fmt.Errorf("%w: integrity-read uncertainty source: %v", ErrInvalidValidationReport, err)
		}
		if artifact.Uncertainty.SourceID != verified.RunID || artifact.Uncertainty.SourceFingerprint != verified.SourceFingerprint ||
			artifact.Uncertainty.Method != verified.Method || artifact.Uncertainty.LowerBound != verified.LowerBound ||
			artifact.Uncertainty.UpperBound != verified.UpperBound {
			return experiment.ValidationReportArtifact{}, fmt.Errorf("%w: report uncertainty differs from verified final-test artifact", ErrInvalidValidationReport)
		}
	}
	var protocolPayload, protocolDigest string
	err = r.db.QueryRow(ctx, `SELECT protocol_payload::text,protocol_sha256 FROM cip.experiment_validation_protocols
		WHERE experiment_id=$1 AND protocol_fingerprint=$2`, experimentID, protocolFingerprint).Scan(&protocolPayload, &protocolDigest)
	if errors.Is(err, pgx.ErrNoRows) {
		return experiment.ValidationReportArtifact{}, ErrValidationProtocolNotFound
	}
	if err != nil {
		return experiment.ValidationReportArtifact{}, fmt.Errorf("read report parent protocol: %w", err)
	}
	if validationDigest(protocolPayload) != protocolDigest {
		return experiment.ValidationReportArtifact{}, fmt.Errorf("%w: parent protocol digest mismatch", ErrInvalidValidationReport)
	}
	var protocol experiment.ValidationProtocol
	if err := json.Unmarshal([]byte(protocolPayload), &protocol); err != nil {
		return experiment.ValidationReportArtifact{}, fmt.Errorf("%w: decode parent protocol: %v", ErrInvalidValidationReport, err)
	}
	if err := protocol.Validate(); err != nil || !reflect.DeepEqual(protocol, artifact.Protocol) {
		return experiment.ValidationReportArtifact{}, fmt.Errorf("%w: embedded protocol differs from persisted source", ErrInvalidValidationReport)
	}
	return artifact, nil
}

func (r *ExperimentValidationReportRepository) verifyRobustnessSource(
	ctx context.Context, experimentID string, report *experiment.BiasRobustnessReport,
) error {
	if report == nil {
		return nil
	}
	if report.StressEvidenceFingerprint == "" {
		if len(report.StressScenarios) != 0 {
			return fmt.Errorf("%w: robustness report has scenarios without a persisted stress source fingerprint", ErrInvalidValidationReport)
		}
		return nil
	}
	verified, err := r.stressEvidence.GetByArtifactFingerprint(ctx, experimentID, report.StressEvidenceFingerprint)
	if err != nil {
		return fmt.Errorf("%w: resolve immutable stress evidence source: %v", ErrInvalidValidationReport, err)
	}
	if verified.Plan.BaselineRunID != report.RunID ||
		verified.BaselineInputFingerprint != report.InputFingerprint ||
		verified.BaselineResultFingerprint != report.ResultFingerprint ||
		verified.BaselineNetPnL != report.BaselineNetPnL ||
		!reflect.DeepEqual(verified.Scenarios, report.StressScenarios) {
		return fmt.Errorf("%w: robustness report differs from persisted execution-stress evidence", ErrInvalidValidationReport)
	}
	return nil
}
