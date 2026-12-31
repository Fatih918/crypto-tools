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

	"github.com/Fatih918/crypto-tools/internal/experiment"
	"github.com/jackc/pgx/v5"
)

var (
	ErrMarketRegimeArtifactNotFound = errors.New("market-regime artifact not found")
	ErrMarketRegimeArtifactConflict = errors.New("market-regime artifact conflicts with persisted identity")
	ErrInvalidMarketRegimeArtifact  = errors.New("invalid market-regime artifact")
)

type ExperimentMarketRegimeArtifactRepository struct{ db experimentDB }

func NewExperimentMarketRegimeArtifactRepository(db experimentDB) (*ExperimentMarketRegimeArtifactRepository, error) {
	if db == nil {
		return nil, errors.New("PostgreSQL database is required")
	}
	return &ExperimentMarketRegimeArtifactRepository{db: db}, nil
}

// Store persists a validated immutable classification. Exact replay is
// idempotent; a different dataset for the same evaluation/policy identity conflicts.
func (r *ExperimentMarketRegimeArtifactRepository) Store(ctx context.Context, artifact experiment.MarketRegimeArtifact, createdAt time.Time) (bool, error) {
	if r == nil || r.db == nil {
		return false, errors.New("market-regime artifact repository is not initialized")
	}
	if createdAt.IsZero() || createdAt.Location() != time.UTC {
		return false, fmt.Errorf("%w: explicit UTC creation timestamp is required", ErrInvalidMarketRegimeArtifact)
	}
	if err := artifact.Validate(); err != nil {
		return false, fmt.Errorf("%w: %v", ErrInvalidMarketRegimeArtifact, err)
	}
	payload, err := json.Marshal(artifact)
	if err != nil {
		return false, fmt.Errorf("encode market-regime artifact: %w", err)
	}
	tx, err := r.db.Begin(ctx)
	if err != nil {
		return false, fmt.Errorf("begin market-regime artifact persistence: %w", err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	var canonical string
	if err := tx.QueryRow(ctx, "SELECT $1::jsonb::text", string(payload)).Scan(&canonical); err != nil {
		return false, fmt.Errorf("canonicalize market-regime JSONB: %w", err)
	}
	sum := sha256.Sum256([]byte(canonical))
	digest := hex.EncodeToString(sum[:])
	tag, err := tx.Exec(ctx, `INSERT INTO cip.experiment_market_regime_artifacts
		(provider_id,instrument_id,timeframe,evaluated_at,policy_fingerprint,dataset_fingerprint,
		 artifact_fingerprint,artifact_schema_version,evidence_status,sample_count,artifact_payload,artifact_sha256,created_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11::jsonb,$12,$13)
		ON CONFLICT DO NOTHING`,
		artifact.ProviderID, artifact.InstrumentID, artifact.Timeframe, artifact.EvaluatedAt,
		artifact.PolicyFingerprint, artifact.DatasetFingerprint, artifact.Fingerprint,
		artifact.SchemaVersion, string(artifact.Classification.Status), artifact.Classification.SampleCount,
		canonical, digest, createdAt)
	if err != nil {
		return false, fmt.Errorf("insert immutable market-regime artifact: %w", err)
	}
	if tag.RowsAffected() == 1 {
		if err := tx.Commit(ctx); err != nil {
			return false, fmt.Errorf("commit market-regime artifact: %w", err)
		}
		return true, nil
	}
	var existingPayload, existingDigest string
	err = tx.QueryRow(ctx, `SELECT artifact_payload::text,artifact_sha256
		FROM cip.experiment_market_regime_artifacts
		WHERE provider_id=$1 AND instrument_id=$2 AND timeframe=$3 AND evaluated_at=$4 AND policy_fingerprint=$5
		FOR SHARE`,
		artifact.ProviderID, artifact.InstrumentID, artifact.Timeframe, artifact.EvaluatedAt, artifact.PolicyFingerprint).
		Scan(&existingPayload, &existingDigest)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, ErrMarketRegimeArtifactConflict
	}
	if err != nil {
		return false, fmt.Errorf("read conflicting market-regime artifact: %w", err)
	}
	existingSum := sha256.Sum256([]byte(existingPayload))
	if hex.EncodeToString(existingSum[:]) != existingDigest || existingDigest != digest || existingPayload != canonical {
		return false, ErrMarketRegimeArtifactConflict
	}
	if err := tx.Commit(ctx); err != nil {
		return false, fmt.Errorf("commit market-regime artifact replay: %w", err)
	}
	return false, nil
}

func (r *ExperimentMarketRegimeArtifactRepository) Get(ctx context.Context, providerID, instrumentID, timeframe, fingerprint string) (experiment.MarketRegimeArtifact, error) {
	if r == nil || r.db == nil {
		return experiment.MarketRegimeArtifact{}, errors.New("market-regime artifact repository is not initialized")
	}
	if strings.TrimSpace(providerID) != providerID || providerID == "" ||
		strings.TrimSpace(instrumentID) != instrumentID || instrumentID == "" ||
		strings.TrimSpace(timeframe) != timeframe || timeframe == "" || !validMarketRegimeDigest(fingerprint) {
		return experiment.MarketRegimeArtifact{}, ErrInvalidMarketRegimeArtifact
	}
	var payload, digest, policyFP, datasetFP, artifactFP, status string
	var evaluatedAt time.Time
	var schema, sampleCount int
	err := r.db.QueryRow(ctx, `SELECT artifact_payload::text,artifact_sha256,policy_fingerprint,dataset_fingerprint,
		artifact_fingerprint,evaluated_at,artifact_schema_version,evidence_status,sample_count
		FROM cip.experiment_market_regime_artifacts
		WHERE provider_id=$1 AND instrument_id=$2 AND timeframe=$3 AND artifact_fingerprint=$4`,
		providerID, instrumentID, timeframe, fingerprint).
		Scan(&payload, &digest, &policyFP, &datasetFP, &artifactFP, &evaluatedAt, &schema, &status, &sampleCount)
	if errors.Is(err, pgx.ErrNoRows) {
		return experiment.MarketRegimeArtifact{}, ErrMarketRegimeArtifactNotFound
	}
	if err != nil {
		return experiment.MarketRegimeArtifact{}, fmt.Errorf("read immutable market-regime artifact: %w", err)
	}
	sum := sha256.Sum256([]byte(payload))
	if hex.EncodeToString(sum[:]) != digest {
		return experiment.MarketRegimeArtifact{}, fmt.Errorf("%w: JSONB digest mismatch", ErrInvalidMarketRegimeArtifact)
	}
	var artifact experiment.MarketRegimeArtifact
	if err := strictJSON([]byte(payload), &artifact); err != nil {
		return experiment.MarketRegimeArtifact{}, fmt.Errorf("%w: decode payload: %v", ErrInvalidMarketRegimeArtifact, err)
	}
	if err := artifact.Validate(); err != nil {
		return experiment.MarketRegimeArtifact{}, fmt.Errorf("%w: domain validation: %v", ErrInvalidMarketRegimeArtifact, err)
	}
	if artifact.ProviderID != providerID || artifact.InstrumentID != instrumentID ||
		artifact.Timeframe != timeframe || artifact.PolicyFingerprint != policyFP ||
		artifact.DatasetFingerprint != datasetFP || artifact.Fingerprint != artifactFP ||
		!artifact.EvaluatedAt.Equal(evaluatedAt) || artifact.SchemaVersion != schema ||
		string(artifact.Classification.Status) != status || artifact.Classification.SampleCount != sampleCount {
		return experiment.MarketRegimeArtifact{}, fmt.Errorf("%w: normalized metadata differs from payload", ErrInvalidMarketRegimeArtifact)
	}
	return artifact, nil
}

func validMarketRegimeDigest(value string) bool {
	if len(value) != sha256.Size*2 || strings.ToLower(value) != value {
		return false
	}
	_, err := hex.DecodeString(value)
	return err == nil
}
