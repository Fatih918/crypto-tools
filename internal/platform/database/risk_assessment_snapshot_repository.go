package database

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"
	"time"

	"github.com/Fatih918/crypto-tools/internal/intelligence"
	"github.com/jackc/pgx/v5"
)

const RiskAssessmentSnapshotSchemaVersion = 1

var (
	ErrRiskAssessmentSnapshotNotFound           = errors.New("risk assessment snapshot not found")
	ErrRiskAssessmentSnapshotIntegrity          = errors.New("risk assessment snapshot integrity check failed")
	ErrUnsupportedRiskAssessmentSnapshotVersion = errors.New("unsupported risk assessment snapshot schema version")
	ErrInvalidRiskAssessmentSnapshot            = errors.New("invalid risk assessment snapshot")
)

// RiskAssessmentSnapshotInput contains the immutable domain inputs for one
// assessment. The repository evaluates these inputs before persisting them.
type RiskAssessmentSnapshotInput struct {
	ID          string
	AssetID     string
	GeneratedAt time.Time
	Policy      intelligence.RiskAssessmentPolicy
	Evidence    []intelligence.Evidence
	Metrics     []intelligence.MetricAssessment
}

// RiskAssessmentSnapshot is a self-contained, versioned record. Its JSON
// representation is deterministic for equivalent domain inputs.
type RiskAssessmentSnapshot struct {
	SchemaVersion     int                               `json:"schema_version"`
	AssetID           string                            `json:"asset_id"`
	GeneratedAt       time.Time                         `json:"generated_at"`
	Policy            intelligence.RiskAssessmentPolicy `json:"policy"`
	Evidence          []intelligence.Evidence           `json:"evidence"`
	MetricAssessments []intelligence.MetricAssessment   `json:"metric_assessments"`
	Evaluation        intelligence.RiskEvaluation       `json:"evaluation"`
}

// StoredRiskAssessmentSnapshot is returned only after the stored JSON payload
// has been decoded and its digest and indexed metadata have been verified.
type StoredRiskAssessmentSnapshot struct {
	ID        string
	Snapshot  RiskAssessmentSnapshot
	SHA256    [sha256.Size]byte
	CreatedAt time.Time
}

// RiskAssessmentSnapshotQuerier is implemented by pgx pools and transactions,
// allowing callers to compose snapshot persistence into a larger transaction.
type RiskAssessmentSnapshotQuerier interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}

type RiskAssessmentSnapshotRepository struct {
	db RiskAssessmentSnapshotQuerier
}

func NewRiskAssessmentSnapshotRepository(db RiskAssessmentSnapshotQuerier) (*RiskAssessmentSnapshotRepository, error) {
	if db == nil {
		return nil, errors.New("PostgreSQL query executor is required")
	}
	return &RiskAssessmentSnapshotRepository{db: db}, nil
}

// Create evaluates, deterministically serializes, hashes, and inserts one
// append-only risk assessment snapshot.
func (r *RiskAssessmentSnapshotRepository) Create(ctx context.Context, input RiskAssessmentSnapshotInput) (StoredRiskAssessmentSnapshot, error) {
	if r == nil || r.db == nil {
		return StoredRiskAssessmentSnapshot{}, errors.New("risk assessment snapshot repository is not initialized")
	}
	if strings.TrimSpace(input.ID) == "" || strings.TrimSpace(input.AssetID) == "" || input.GeneratedAt.IsZero() {
		return StoredRiskAssessmentSnapshot{}, fmt.Errorf("%w: id, asset id, and generated_at are required", ErrInvalidRiskAssessmentSnapshot)
	}
	if strings.TrimSpace(input.ID) != input.ID || strings.TrimSpace(input.AssetID) != input.AssetID {
		return StoredRiskAssessmentSnapshot{}, fmt.Errorf("%w: id and asset id must be canonical", ErrInvalidRiskAssessmentSnapshot)
	}

	snapshot, err := buildRiskAssessmentSnapshot(input)
	if err != nil {
		return StoredRiskAssessmentSnapshot{}, err
	}
	serialized, err := marshalRiskAssessmentSnapshot(snapshot)
	if err != nil {
		return StoredRiskAssessmentSnapshot{}, fmt.Errorf("serialize risk assessment snapshot: %w", err)
	}
	digest := sha256.Sum256(serialized)
	evaluation := snapshot.Evaluation

	var createdAt time.Time
	err = r.db.QueryRow(ctx, `
		INSERT INTO cip.risk_assessments (
			id, asset_id, policy_version, snapshot_schema_version, status,
			generated_at, overall_coverage_bps, score_bps, snapshot, snapshot_sha256
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9::jsonb, $10)
		RETURNING created_at
	`,
		input.ID, snapshot.AssetID, snapshot.Policy.Version, snapshot.SchemaVersion,
		string(evaluation.Status), snapshot.GeneratedAt, evaluation.OverallCoverageBPS,
		evaluation.ScoreBPS, string(serialized), digest[:],
	).Scan(&createdAt)
	if err != nil {
		return StoredRiskAssessmentSnapshot{}, fmt.Errorf("insert risk assessment snapshot: %w", err)
	}
	return StoredRiskAssessmentSnapshot{
		ID: input.ID, Snapshot: snapshot, SHA256: digest, CreatedAt: createdAt,
	}, nil
}

// Get loads a snapshot by its immutable identifier and verifies both its
// canonical payload digest and the denormalized database metadata.
func (r *RiskAssessmentSnapshotRepository) Get(ctx context.Context, id string) (StoredRiskAssessmentSnapshot, error) {
	if r == nil || r.db == nil {
		return StoredRiskAssessmentSnapshot{}, errors.New("risk assessment snapshot repository is not initialized")
	}
	var (
		assetID       string
		policyVersion string
		schemaVersion int
		status        string
		generatedAt   time.Time
		coverageBPS   int
		scoreBPS      *int
		payload       []byte
		storedDigest  []byte
		createdAt     time.Time
	)
	err := r.db.QueryRow(ctx, `
		SELECT asset_id::text, policy_version, snapshot_schema_version,
		       status, generated_at, overall_coverage_bps, score_bps,
		       snapshot::text, snapshot_sha256, created_at
		FROM cip.risk_assessments
		WHERE id = $1
	`, id).Scan(
		&assetID, &policyVersion, &schemaVersion, &status,
		&generatedAt, &coverageBPS, &scoreBPS, &payload, &storedDigest, &createdAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return StoredRiskAssessmentSnapshot{}, ErrRiskAssessmentSnapshotNotFound
	}
	if err != nil {
		return StoredRiskAssessmentSnapshot{}, fmt.Errorf("read risk assessment snapshot: %w", err)
	}
	if len(storedDigest) != sha256.Size {
		return StoredRiskAssessmentSnapshot{}, fmt.Errorf("%w: stored digest has invalid length", ErrRiskAssessmentSnapshotIntegrity)
	}

	snapshot, canonical, err := unmarshalRiskAssessmentSnapshot(payload)
	if err != nil {
		return StoredRiskAssessmentSnapshot{}, fmt.Errorf("%w: %v", ErrRiskAssessmentSnapshotIntegrity, err)
	}
	computedDigest := sha256.Sum256(canonical)
	if subtle.ConstantTimeCompare(computedDigest[:], storedDigest) != 1 {
		return StoredRiskAssessmentSnapshot{}, fmt.Errorf("%w: SHA-256 digest mismatch", ErrRiskAssessmentSnapshotIntegrity)
	}
	if err := verifyRiskAssessmentSnapshotMetadata(
		snapshot, assetID, policyVersion, schemaVersion, status,
		generatedAt, coverageBPS, scoreBPS,
	); err != nil {
		return StoredRiskAssessmentSnapshot{}, fmt.Errorf("%w: %v", ErrRiskAssessmentSnapshotIntegrity, err)
	}
	if err := validateRiskAssessmentSnapshot(snapshot); err != nil {
		return StoredRiskAssessmentSnapshot{}, fmt.Errorf("%w: %v", ErrRiskAssessmentSnapshotIntegrity, err)
	}

	var digest [sha256.Size]byte
	copy(digest[:], storedDigest)
	return StoredRiskAssessmentSnapshot{
		ID: id, Snapshot: snapshot, SHA256: digest, CreatedAt: createdAt,
	}, nil
}

func buildRiskAssessmentSnapshot(input RiskAssessmentSnapshotInput) (RiskAssessmentSnapshot, error) {
	policy := cloneSnapshotPolicy(input.Policy)
	evidence := append([]intelligence.Evidence(nil), input.Evidence...)
	sort.Slice(evidence, func(i, j int) bool { return evidence[i].ID < evidence[j].ID })

	metrics := make([]intelligence.MetricAssessment, len(input.Metrics))
	for i, metric := range input.Metrics {
		metrics[i] = metric
		metrics[i].EvidenceIDs = append([]string(nil), metric.EvidenceIDs...)
		sort.Strings(metrics[i].EvidenceIDs)
	}
	sort.Slice(metrics, func(i, j int) bool {
		if metrics[i].Dimension != metrics[j].Dimension {
			return metrics[i].Dimension < metrics[j].Dimension
		}
		return metrics[i].Metric < metrics[j].Metric
	})

	evaluation, err := intelligence.EvaluateRiskAssessment(policy, evidence, metrics)
	if err != nil {
		return RiskAssessmentSnapshot{}, fmt.Errorf("%w: evaluate inputs: %v", ErrInvalidRiskAssessmentSnapshot, err)
	}
	return RiskAssessmentSnapshot{
		SchemaVersion:     RiskAssessmentSnapshotSchemaVersion,
		AssetID:           input.AssetID,
		GeneratedAt:       input.GeneratedAt.UTC().Truncate(time.Microsecond),
		Policy:            policy,
		Evidence:          evidence,
		MetricAssessments: metrics,
		Evaluation:        evaluation,
	}, nil
}

func cloneSnapshotPolicy(policy intelligence.RiskAssessmentPolicy) intelligence.RiskAssessmentPolicy {
	clone := policy
	clone.Dimensions = make([]intelligence.RiskDimensionPolicy, len(policy.Dimensions))
	for i, dimension := range policy.Dimensions {
		clone.Dimensions[i] = dimension
		clone.Dimensions[i].RequiredMetrics = append([]string(nil), dimension.RequiredMetrics...)
		sort.Strings(clone.Dimensions[i].RequiredMetrics)
	}
	sort.Slice(clone.Dimensions, func(i, j int) bool {
		return clone.Dimensions[i].Dimension < clone.Dimensions[j].Dimension
	})
	return clone
}

func marshalRiskAssessmentSnapshot(snapshot RiskAssessmentSnapshot) ([]byte, error) {
	if snapshot.SchemaVersion != RiskAssessmentSnapshotSchemaVersion {
		return nil, fmt.Errorf("%w: got %d, want %d", ErrUnsupportedRiskAssessmentSnapshotVersion, snapshot.SchemaVersion, RiskAssessmentSnapshotSchemaVersion)
	}
	return json.Marshal(snapshot)
}

func unmarshalRiskAssessmentSnapshot(payload []byte) (RiskAssessmentSnapshot, []byte, error) {
	var snapshot RiskAssessmentSnapshot
	decoder := json.NewDecoder(bytes.NewReader(payload))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&snapshot); err != nil {
		return RiskAssessmentSnapshot{}, nil, fmt.Errorf("decode snapshot JSON: %w", err)
	}
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		if err == nil {
			return RiskAssessmentSnapshot{}, nil, errors.New("snapshot JSON contains multiple values")
		}
		return RiskAssessmentSnapshot{}, nil, fmt.Errorf("decode trailing snapshot JSON: %w", err)
	}
	if snapshot.SchemaVersion != RiskAssessmentSnapshotSchemaVersion {
		return RiskAssessmentSnapshot{}, nil, fmt.Errorf("%w: got %d, want %d", ErrUnsupportedRiskAssessmentSnapshotVersion, snapshot.SchemaVersion, RiskAssessmentSnapshotSchemaVersion)
	}
	canonical, err := marshalRiskAssessmentSnapshot(snapshot)
	if err != nil {
		return RiskAssessmentSnapshot{}, nil, err
	}
	return snapshot, canonical, nil
}

func verifyRiskAssessmentSnapshotMetadata(
	snapshot RiskAssessmentSnapshot,
	assetID, policyVersion string,
	schemaVersion int,
	status string,
	generatedAt time.Time,
	coverageBPS int,
	scoreBPS *int,
) error {
	if snapshot.AssetID != assetID ||
		snapshot.Policy.Version != policyVersion ||
		snapshot.SchemaVersion != schemaVersion ||
		string(snapshot.Evaluation.Status) != status ||
		!snapshot.GeneratedAt.Equal(generatedAt) ||
		snapshot.Evaluation.OverallCoverageBPS != coverageBPS {
		return errors.New("snapshot payload does not match indexed metadata")
	}
	if !equalOptionalInt(snapshot.Evaluation.ScoreBPS, scoreBPS) {
		return errors.New("snapshot score does not match indexed score")
	}
	return nil
}

func validateRiskAssessmentSnapshot(snapshot RiskAssessmentSnapshot) error {
	rebuilt, err := buildRiskAssessmentSnapshot(RiskAssessmentSnapshotInput{
		AssetID:     snapshot.AssetID,
		GeneratedAt: snapshot.GeneratedAt,
		Policy:      snapshot.Policy,
		Evidence:    snapshot.Evidence,
		Metrics:     snapshot.MetricAssessments,
	})
	if err != nil {
		return fmt.Errorf("re-evaluate snapshot inputs: %w", err)
	}
	expected, err := marshalRiskAssessmentSnapshot(rebuilt)
	if err != nil {
		return fmt.Errorf("serialize re-evaluated snapshot: %w", err)
	}
	actual, err := marshalRiskAssessmentSnapshot(snapshot)
	if err != nil {
		return fmt.Errorf("serialize stored snapshot: %w", err)
	}
	if !bytes.Equal(expected, actual) {
		return errors.New("stored evaluation or collection ordering does not match its domain inputs")
	}
	return nil
}

func equalOptionalInt(left, right *int) bool {
	if left == nil || right == nil {
		return left == nil && right == nil
	}
	return *left == *right
}
