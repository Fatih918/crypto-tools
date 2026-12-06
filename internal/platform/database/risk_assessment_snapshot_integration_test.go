package database_test

import (
    "context"
    "os"
    "testing"
    "time"

    "github.com/Fatih918/crypto-tools/internal/platform/database"
)

func TestRiskAssessmentSnapshotSchemaPostgresIntegration(t *testing.T) {
    databaseURL := os.Getenv("CIP_TEST_DATABASE_URL")
    if databaseURL == "" {
        t.Skip("CIP_TEST_DATABASE_URL is not set")
    }

    ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
    defer cancel()
    pool, err := database.Open(ctx, database.PoolConfig{
        URL: databaseURL, MaxConns: 3, MinConns: 0, HealthTimeout: 5*time.Second,
    })
    if err != nil {
        t.Fatalf("open integration database: %v", err)
    }
    defer pool.Close()
    if err := database.ApplyMigrations(ctx, pool); err != nil {
        t.Fatalf("apply migrations: %v", err)
    }

    tx, err := pool.Begin(ctx)
    if err != nil {
        t.Fatalf("begin test transaction: %v", err)
    }
    defer tx.Rollback(ctx)

    const assetID = "51000000-0000-4000-8000-000000000001"
    const assessmentID = "52000000-0000-4000-8000-000000000001"
    if _, err := tx.Exec(ctx, `
        INSERT INTO cip.assets (id, asset_kind, name, symbol)
        VALUES ($1, 'token', 'Risk Snapshot Fixture', 'RSF')
    `, assetID); err != nil {
        t.Fatalf("insert fixture asset: %v", err)
    }

    snapshot := []byte(`{"policy":{"version":"risk-v1"},"evaluation":{"status":"partial"}}`)
    digest := make([]byte, 32)
    generatedAt := time.Date(2026, 12, 6, 0, 0, 0, 0, time.UTC)
    if _, err := tx.Exec(ctx, `
        INSERT INTO cip.risk_assessments (
            id, asset_id, policy_version, snapshot_schema_version, status,
            generated_at, overall_coverage_bps, score_bps, snapshot, snapshot_sha256
        ) VALUES ($1, $2, 'risk-v1', 1, 'partial', $3, 7500, NULL, $4, $5)
    `, assessmentID, assetID, generatedAt, snapshot, digest); err != nil {
        t.Fatalf("insert risk assessment snapshot: %v", err)
    }

    var storedPolicy, snapshotPolicy string
    var storedScore *int
    if err := tx.QueryRow(ctx, `
        SELECT policy_version, score_bps, snapshot->'policy'->>'version'
        FROM cip.risk_assessments WHERE id = $1
    `, assessmentID).Scan(&storedPolicy, &storedScore, &snapshotPolicy); err != nil {
        t.Fatalf("read risk assessment snapshot: %v", err)
    }
    if storedPolicy != "risk-v1" || snapshotPolicy != "risk-v1" || storedScore != nil {
        t.Fatalf("unexpected stored assessment metadata: policy=%q snapshot_policy=%q score=%v", storedPolicy, snapshotPolicy, storedScore)
    }

    if _, err := tx.Exec(ctx, "SAVEPOINT before_snapshot_update"); err != nil {
        t.Fatalf("create update savepoint: %v", err)
    }
    if _, err := tx.Exec(ctx, `
        UPDATE cip.risk_assessments SET status = 'complete' WHERE id = $1
    `, assessmentID); err == nil {
        t.Fatal("risk assessment UPDATE succeeded, want append-only enforcement")
    }
    if _, err := tx.Exec(ctx, "ROLLBACK TO SAVEPOINT before_snapshot_update"); err != nil {
        t.Fatalf("rollback failed update: %v", err)
    }
    if _, err := tx.Exec(ctx, "RELEASE SAVEPOINT before_snapshot_update"); err != nil {
        t.Fatalf("release update savepoint: %v", err)
    }

    if _, err := tx.Exec(ctx, "SAVEPOINT before_snapshot_delete"); err != nil {
        t.Fatalf("create delete savepoint: %v", err)
    }
    if _, err := tx.Exec(ctx, `
        DELETE FROM cip.risk_assessments WHERE id = $1
    `, assessmentID); err == nil {
        t.Fatal("risk assessment DELETE succeeded, want append-only enforcement")
    }
    if _, err := tx.Exec(ctx, "ROLLBACK TO SAVEPOINT before_snapshot_delete"); err != nil {
        t.Fatalf("rollback failed delete: %v", err)
    }
    if _, err := tx.Exec(ctx, "RELEASE SAVEPOINT before_snapshot_delete"); err != nil {
        t.Fatalf("release delete savepoint: %v", err)
    }

    if _, err := tx.Exec(ctx, "SAVEPOINT before_invalid_asset"); err != nil {
        t.Fatalf("create foreign-key savepoint: %v", err)
    }
    if _, err := tx.Exec(ctx, `
        INSERT INTO cip.risk_assessments (
            id, asset_id, policy_version, snapshot_schema_version, status,
            generated_at, overall_coverage_bps, score_bps, snapshot, snapshot_sha256
        ) VALUES (
            '52000000-0000-4000-8000-000000000002',
            '51000000-0000-4000-8000-000000000099',
            'risk-v1', 1, 'complete', $1, 10000, 5000, '{}'::jsonb, $2
        )
    `, generatedAt, digest); err == nil {
        t.Fatal("snapshot with unknown asset reference succeeded, want foreign-key rejection")
    }
    if _, err := tx.Exec(ctx, "ROLLBACK TO SAVEPOINT before_invalid_asset"); err != nil {
        t.Fatalf("rollback failed foreign-key insert: %v", err)
    }
}
