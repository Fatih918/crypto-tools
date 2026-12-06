package database

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/Fatih918/crypto-tools/internal/intelligence"
)

func TestRiskAssessmentSnapshotRepositoryPostgresIntegration(t *testing.T) {
	databaseURL := os.Getenv("CIP_TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("CIP_TEST_DATABASE_URL is not set")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	pool, err := Open(ctx, PoolConfig{
		URL: databaseURL, MaxConns: 3, MinConns: 0, HealthTimeout: 5 * time.Second,
	})
	if err != nil {
		t.Fatalf("open integration database: %v", err)
	}
	defer pool.Close()
	if err := ApplyMigrations(ctx, pool); err != nil {
		t.Fatalf("apply migrations: %v", err)
	}

	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatalf("begin test transaction: %v", err)
	}
	defer tx.Rollback(ctx)

	const assetID = "53000000-0000-4000-8000-000000000001"
	const assessmentID = "54000000-0000-4000-8000-000000000001"
	const tamperedID = "54000000-0000-4000-8000-000000000002"
	if _, err := tx.Exec(ctx, `
		INSERT INTO cip.assets (id, asset_kind, name, symbol)
		VALUES ($1, 'token', 'Snapshot Repository Fixture', 'SRF')
	`, assetID); err != nil {
		t.Fatalf("insert fixture asset: %v", err)
	}

	repository, err := NewRiskAssessmentSnapshotRepository(tx)
	if err != nil {
		t.Fatalf("create snapshot repository: %v", err)
	}
	generatedAt := time.Date(2026, 12, 6, 1, 2, 3, 123456789, time.FixedZone("UTC+7", 7*60*60))
	input := RiskAssessmentSnapshotInput{
		ID: assessmentID, AssetID: assetID, GeneratedAt: generatedAt,
		Policy: snapshotTestPolicy(),
		Evidence: []intelligence.Evidence{{
			ID: "evidence-1", Category: string(intelligence.DimensionContract),
			Metric: "metric", Status: intelligence.EvidenceObserved,
			Value: "true", Source: "integration-fixture", ObservedAt: generatedAt,
		}},
		Metrics: []intelligence.MetricAssessment{{
			Dimension: intelligence.DimensionContract, Metric: "metric",
			Status: intelligence.EvidenceObserved, Severity: intelligence.SeverityLow,
			EvidenceIDs: []string{"evidence-1"},
		}},
	}

	created, err := repository.Create(ctx, input)
	if err != nil {
		t.Fatalf("create snapshot: %v", err)
	}
	if created.ID != assessmentID || created.CreatedAt.IsZero() {
		t.Fatalf("unexpected created snapshot metadata: %+v", created)
	}

	loaded, err := repository.Get(ctx, assessmentID)
	if err != nil {
		t.Fatalf("get snapshot: %v", err)
	}
	if loaded.ID != created.ID || loaded.SHA256 != created.SHA256 {
		t.Fatalf("loaded identity/digest differ: created=%+v loaded=%+v", created, loaded)
	}
	if loaded.Snapshot.AssetID != assetID ||
		loaded.Snapshot.Policy.Version != input.Policy.Version ||
		loaded.Snapshot.Evaluation.ScoreBPS == nil ||
		*loaded.Snapshot.Evaluation.ScoreBPS != 2000 {
		t.Fatalf("unexpected loaded snapshot: %+v", loaded.Snapshot)
	}
	if !loaded.Snapshot.GeneratedAt.Equal(generatedAt.UTC().Truncate(time.Microsecond)) {
		t.Fatalf("generated_at precision was not normalized: %s", loaded.Snapshot.GeneratedAt)
	}

	if _, err := repository.Get(ctx, "54000000-0000-4000-8000-000000000099"); !errors.Is(err, ErrRiskAssessmentSnapshotNotFound) {
		t.Fatalf("missing snapshot error = %v, want ErrRiskAssessmentSnapshotNotFound", err)
	}

	tamperedSnapshot, err := buildRiskAssessmentSnapshot(input)
	if err != nil {
		t.Fatalf("build tamper fixture: %v", err)
	}
	tamperedPayload, err := marshalRiskAssessmentSnapshot(tamperedSnapshot)
	if err != nil {
		t.Fatalf("marshal tamper fixture: %v", err)
	}
	digest := make([]byte, 32)
	if _, err := tx.Exec(ctx, `
		INSERT INTO cip.risk_assessments (
			id, asset_id, policy_version, snapshot_schema_version, status,
			generated_at, overall_coverage_bps, score_bps, snapshot, snapshot_sha256
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9::jsonb, $10)
	`,
		tamperedID, assetID, tamperedSnapshot.Policy.Version, tamperedSnapshot.SchemaVersion,
		string(tamperedSnapshot.Evaluation.Status), tamperedSnapshot.GeneratedAt,
		tamperedSnapshot.Evaluation.OverallCoverageBPS, tamperedSnapshot.Evaluation.ScoreBPS,
		string(tamperedPayload), digest,
	); err != nil {
		t.Fatalf("insert invalid-digest fixture: %v", err)
	}
	if _, err := repository.Get(ctx, tamperedID); !errors.Is(err, ErrRiskAssessmentSnapshotIntegrity) {
		t.Fatalf("tampered digest error = %v, want ErrRiskAssessmentSnapshotIntegrity", err)
	}
}
