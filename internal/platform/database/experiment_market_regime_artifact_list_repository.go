package database

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"time"

	"github.com/Fatih918/crypto-tools/internal/experiment"
	"github.com/jackc/pgx/v5"
)

const MaxMarketRegimeArtifactsPerScopeReport = 10000

// ListForScope returns a bounded, ordered set of artifacts for one exact
// provider/instrument/timeframe/policy identity. Every row is integrity-verified
// before it is returned to the report assembler.
func (r *ExperimentMarketRegimeArtifactRepository) ListForScope(
	ctx context.Context,
	providerID, instrumentID, timeframe, policyFingerprint string,
	from, to time.Time,
	limit int,
) ([]experiment.MarketRegimeArtifact, error) {
	if r == nil || r.db == nil {
		return nil, errors.New("market-regime artifact repository is not initialized")
	}
	if providerID == "" || instrumentID == "" || timeframe == "" ||
		!validMarketRegimeDigest(policyFingerprint) ||
		from.IsZero() || to.IsZero() || from.Location() != time.UTC || to.Location() != time.UTC ||
		!from.Before(to) || limit < 1 || limit > MaxMarketRegimeArtifactsPerScopeReport {
		return nil, ErrInvalidMarketRegimeArtifact
	}
	queryDB, ok := r.db.(interface {
		Query(context.Context, string, ...any) (pgx.Rows, error)
	})
	if !ok {
		return nil, errors.New("market-regime artifact repository database does not support row queries")
	}
	rows, err := queryDB.Query(ctx, "SELECT artifact_payload::text,artifact_sha256,policy_fingerprint,dataset_fingerprint,artifact_fingerprint,evaluated_at,artifact_schema_version,evidence_status,sample_count FROM cip.experiment_market_regime_artifacts WHERE provider_id=$1 AND instrument_id=$2 AND timeframe=$3 AND policy_fingerprint=$4 AND evaluated_at >= $5 AND evaluated_at <= $6 ORDER BY evaluated_at ASC LIMIT $7", providerID, instrumentID, timeframe, policyFingerprint, from, to, limit+1)
	if err != nil {
		return nil, fmt.Errorf("query market-regime artifacts for report: %w", err)
	}
	defer rows.Close()
	artifacts := make([]experiment.MarketRegimeArtifact, 0)
	for rows.Next() {
		var payload, digest, policyFP, datasetFP, artifactFP, status string
		var evaluatedAt time.Time
		var schemaVersion, sampleCount int
		if err := rows.Scan(&payload, &digest, &policyFP, &datasetFP, &artifactFP, &evaluatedAt, &schemaVersion, &status, &sampleCount); err != nil {
			return nil, fmt.Errorf("scan market-regime report artifact: %w", err)
		}
		if len(artifacts) == limit {
			return nil, fmt.Errorf("%w: market-regime report artifact limit exceeded", ErrInvalidMarketRegimeArtifact)
		}
		sum := sha256.Sum256([]byte(payload))
		if hex.EncodeToString(sum[:]) != digest {
			return nil, fmt.Errorf("%w: JSONB digest mismatch", ErrInvalidMarketRegimeArtifact)
		}
		var artifact experiment.MarketRegimeArtifact
		if err := strictJSON([]byte(payload), &artifact); err != nil {
			return nil, fmt.Errorf("%w: decode payload: %v", ErrInvalidMarketRegimeArtifact, err)
		}
		if err := artifact.Validate(); err != nil {
			return nil, fmt.Errorf("%w: domain validation: %v", ErrInvalidMarketRegimeArtifact, err)
		}
		if artifact.ProviderID != providerID || artifact.InstrumentID != instrumentID ||
			artifact.Timeframe != timeframe || artifact.PolicyFingerprint != policyFP ||
			artifact.PolicyFingerprint != policyFingerprint || artifact.DatasetFingerprint != datasetFP ||
			artifact.Fingerprint != artifactFP || !artifact.EvaluatedAt.Equal(evaluatedAt) ||
			artifact.SchemaVersion != schemaVersion ||
			string(artifact.Classification.Status) != status || artifact.Classification.SampleCount != sampleCount {
			return nil, fmt.Errorf("%w: normalized metadata differs from payload", ErrInvalidMarketRegimeArtifact)
		}
		artifacts = append(artifacts, artifact)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate market-regime report artifacts: %w", err)
	}
	return artifacts, nil
}

var _ interface {
	ListForScope(context.Context, string, string, string, string, time.Time, time.Time, int) ([]experiment.MarketRegimeArtifact, error)
} = (*ExperimentMarketRegimeArtifactRepository)(nil)
