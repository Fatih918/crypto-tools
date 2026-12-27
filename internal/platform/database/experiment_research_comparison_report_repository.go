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
	"github.com/jackc/pgx/v5"
)

var (
	ErrResearchComparisonReportNotFound = errors.New("research comparison report not found")
	ErrResearchComparisonReportConflict = errors.New("research comparison report conflicts with persisted artifact")
	ErrInvalidResearchComparisonReport  = errors.New("invalid research comparison report")
)

type ExperimentResearchComparisonReportRepository struct{ db experimentDB }

func NewExperimentResearchComparisonReportRepository(db experimentDB) (*ExperimentResearchComparisonReportRepository, error) {
	if db == nil {
		return nil, errors.New("PostgreSQL database is required")
	}
	return &ExperimentResearchComparisonReportRepository{db: db}, nil
}

// Store persists a validated immutable comparison artifact. The caller must
// build it from M13 result/evidence data loaded through integrity-verifying
// repositories; this repository does not trust client-provided source metrics.
func (r *ExperimentResearchComparisonReportRepository) Store(
	ctx context.Context,
	experimentID string,
	artifact experiment.ResearchComparisonReportArtifact,
	createdAt time.Time,
) (bool, error) {
	if r == nil || r.db == nil {
		return false, errors.New("research comparison report repository is not initialized")
	}
	if strings.TrimSpace(experimentID) != experimentID || experimentID == "" ||
		createdAt.IsZero() || createdAt.Location() != time.UTC {
		return false, fmt.Errorf("%w: canonical experiment UUID and explicit UTC timestamp are required", ErrInvalidResearchComparisonReport)
	}
	if err := artifact.Validate(); err != nil {
		return false, fmt.Errorf("%w: %v", ErrInvalidResearchComparisonReport, err)
	}
	payload, err := json.Marshal(artifact)
	if err != nil {
		return false, fmt.Errorf("encode research comparison report artifact: %w", err)
	}

	tx, err := r.db.Begin(ctx)
	if err != nil {
		return false, fmt.Errorf("begin research comparison report persistence: %w", err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()

	var datasetFingerprint string
	err = tx.QueryRow(ctx, `SELECT dataset_fingerprint FROM cip.experiments
		WHERE experiment_id=$1 FOR SHARE`, experimentID).Scan(&datasetFingerprint)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, ErrExperimentNotFound
	}
	if err != nil {
		return false, fmt.Errorf("load parent experiment for comparison report: %w", err)
	}
	if datasetFingerprint != artifact.Identity.DatasetFingerprint {
		return false, fmt.Errorf("%w: comparison dataset differs from parent experiment", ErrInvalidResearchComparisonReport)
	}

	var canonicalPayload string
	if err := tx.QueryRow(ctx, "SELECT $1::jsonb::text", string(payload)).Scan(&canonicalPayload); err != nil {
		return false, fmt.Errorf("canonicalize comparison report JSONB: %w", err)
	}
	sum := sha256.Sum256([]byte(canonicalPayload))
	digest := hex.EncodeToString(sum[:])

	tag, err := tx.Exec(ctx, `INSERT INTO cip.experiment_research_comparison_reports
		(experiment_id, cohort_fingerprint, identity_fingerprint, artifact_schema_version,
		 metrics_policy_version, source_count, artifact_fingerprint, artifact_payload,
		 artifact_sha256, created_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8::jsonb,$9,$10)
		ON CONFLICT DO NOTHING`,
		experimentID, artifact.Cohort.Fingerprint, artifact.Cohort.IdentityFingerprint,
		artifact.SchemaVersion, artifact.Report.PolicyVersion, artifact.Report.SourceCount,
		artifact.Fingerprint, canonicalPayload, digest, createdAt)
	if err != nil {
		return false, fmt.Errorf("insert immutable research comparison report: %w", err)
	}
	if tag.RowsAffected() == 1 {
		if err := tx.Commit(ctx); err != nil {
			return false, fmt.Errorf("commit research comparison report: %w", err)
		}
		return true, nil
	}

	var existingPayload, existingDigest string
	err = tx.QueryRow(ctx, `SELECT artifact_payload::text, artifact_sha256
		FROM cip.experiment_research_comparison_reports
		WHERE experiment_id=$1 AND cohort_fingerprint=$2
		FOR SHARE`, experimentID, artifact.Cohort.Fingerprint).Scan(&existingPayload, &existingDigest)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, ErrResearchComparisonReportConflict
	}
	if err != nil {
		return false, fmt.Errorf("read existing research comparison report: %w", err)
	}
	existingSum := sha256.Sum256([]byte(existingPayload))
	if hex.EncodeToString(existingSum[:]) != existingDigest || existingDigest != digest || existingPayload != canonicalPayload {
		return false, ErrResearchComparisonReportConflict
	}
	if err := tx.Commit(ctx); err != nil {
		return false, fmt.Errorf("commit idempotent comparison report lookup: %w", err)
	}
	return false, nil
}

// Get verifies the JSONB digest, normalized metadata, and every derived metric
// before returning an immutable comparison artifact.
func (r *ExperimentResearchComparisonReportRepository) Get(
	ctx context.Context,
	experimentID, cohortFingerprint string,
) (experiment.ResearchComparisonReportArtifact, error) {
	if r == nil || r.db == nil {
		return experiment.ResearchComparisonReportArtifact{}, errors.New("research comparison report repository is not initialized")
	}
	if strings.TrimSpace(experimentID) != experimentID || experimentID == "" || !isLowercaseSHA256(cohortFingerprint) {
		return experiment.ResearchComparisonReportArtifact{}, fmt.Errorf("%w: canonical experiment UUID and cohort fingerprint are required", ErrInvalidResearchComparisonReport)
	}

	var payload, storedDigest, storedIdentity, storedArtifactFingerprint string
	var schemaVersion, policyVersion, sourceCount int
	err := r.db.QueryRow(ctx, `SELECT artifact_payload::text, artifact_sha256, identity_fingerprint,
		artifact_fingerprint, artifact_schema_version, metrics_policy_version, source_count
		FROM cip.experiment_research_comparison_reports
		WHERE experiment_id=$1 AND cohort_fingerprint=$2`, experimentID, cohortFingerprint).Scan(
		&payload, &storedDigest, &storedIdentity, &storedArtifactFingerprint,
		&schemaVersion, &policyVersion, &sourceCount)
	if errors.Is(err, pgx.ErrNoRows) {
		return experiment.ResearchComparisonReportArtifact{}, ErrResearchComparisonReportNotFound
	}
	if err != nil {
		return experiment.ResearchComparisonReportArtifact{}, fmt.Errorf("read immutable research comparison report: %w", err)
	}
	sum := sha256.Sum256([]byte(payload))
	if hex.EncodeToString(sum[:]) != storedDigest {
		return experiment.ResearchComparisonReportArtifact{}, fmt.Errorf("%w: persisted JSONB digest mismatch", ErrInvalidResearchComparisonReport)
	}

	var artifact experiment.ResearchComparisonReportArtifact
	if err := json.Unmarshal([]byte(payload), &artifact); err != nil {
		return experiment.ResearchComparisonReportArtifact{}, fmt.Errorf("%w: decode persisted artifact: %v", ErrInvalidResearchComparisonReport, err)
	}
	if err := artifact.Validate(); err != nil {
		return experiment.ResearchComparisonReportArtifact{}, fmt.Errorf("%w: persisted artifact validation failed: %v", ErrInvalidResearchComparisonReport, err)
	}
	if artifact.Cohort.Fingerprint != cohortFingerprint ||
		artifact.Cohort.IdentityFingerprint != storedIdentity ||
		artifact.Fingerprint != storedArtifactFingerprint ||
		artifact.SchemaVersion != schemaVersion ||
		artifact.Report.PolicyVersion != policyVersion ||
		artifact.Report.SourceCount != sourceCount ||
		len(artifact.Sources) != sourceCount ||
		!reflect.DeepEqual(artifact.Cohort.Sources, researchComparisonSourceReferences(artifact.Sources)) {
		return experiment.ResearchComparisonReportArtifact{}, fmt.Errorf("%w: normalized metadata differs from artifact payload", ErrInvalidResearchComparisonReport)
	}
	return artifact, nil
}

func researchComparisonSourceReferences(sources []experiment.ResearchComparisonMetricsSource) []experiment.ResearchComparisonSource {
	references := make([]experiment.ResearchComparisonSource, 0, len(sources))
	for _, source := range sources {
		references = append(references, source.Source)
	}
	return references
}
