package database

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/Fatih918/crypto-tools/internal/backtest"
	"github.com/Fatih918/crypto-tools/internal/experiment"
)

func validationReportPersistenceFixture(t *testing.T, experimentID string, parentPlan experiment.Plan) (experiment.ValidationProtocol, experiment.ValidationReportArtifact) {
	t.Helper()
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	end := time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)
	window := func(id string, a, b time.Time) experiment.EvaluationWindow {
		return experiment.EvaluationWindow{ID: id, Range: backtest.EvaluationRange{Start: a, End: b}}
	}
	protocol, err := experiment.BuildValidationProtocol(
		parentPlan.BaseInput,
		window("development", start, start.Add(14*24*time.Hour)),
		window("validation", start.Add(14*24*time.Hour), start.Add(31*24*time.Hour)),
		[]experiment.WalkForwardEvaluationWindow{{
			ID:              "wf-01",
			TrainingRange:   backtest.EvaluationRange{Start: start.Add(31 * 24 * time.Hour), End: start.Add(36 * 24 * time.Hour)},
			ValidationRange: backtest.EvaluationRange{Start: start.Add(36 * 24 * time.Hour), End: start.Add(39 * 24 * time.Hour)},
			TestRange:       backtest.EvaluationRange{Start: start.Add(39 * 24 * time.Hour), End: start.Add(44 * 24 * time.Hour)},
		}},
		window("final_test", start.Add(44*24*time.Hour), end),
	)
	if err != nil {
		t.Fatalf("build validation protocol: %v", err)
	}
	manifests := []experiment.ValidationEvaluationManifest{}
	for _, item := range []struct {
		role experiment.ValidationWindowRole
		id   string
	}{
		{experiment.ValidationRoleDevelopment, "development"},
		{experiment.ValidationRoleValidation, "validation"},
		{experiment.ValidationRoleWalkForwardTrain, "wf-01"},
		{experiment.ValidationRoleWalkForwardValidation, "wf-01"},
		{experiment.ValidationRoleWalkForwardTest, "wf-01"},
		{experiment.ValidationRoleFinalTest, "final_test"},
	} {
		manifest, err := experiment.BuildValidationEvaluationManifest(protocol, item.role, item.id)
		if err != nil {
			t.Fatal(err)
		}
		manifests = append(manifests, manifest)
	}
	evaluations := make([]experiment.ValidationReportEvaluation, 0, len(manifests))
	for _, manifest := range manifests {
		evaluations = append(evaluations, experiment.ValidationReportEvaluation{
			Manifest: manifest, RunStatus: "not_started", ManifestPersisted: false,
		})
	}
	policy := experiment.DefaultValidationPromotionPolicy()
	artifact, err := experiment.BuildValidationReportArtifact(experimentID, protocol, evaluations, nil, experiment.ValidationReportUncertainty{
		Status: "unavailable", Limitations: []string{"No persisted uncertainty artifact."},
	}, policy)
	if err != nil {
		t.Fatalf("build validation report: %v", err)
	}
	return protocol, artifact
}

func TestExperimentValidationReportRepositoryPostgresIntegration(t *testing.T) {
	databaseURL := os.Getenv("CIP_TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("CIP_TEST_DATABASE_URL is not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	pool, err := Open(ctx, PoolConfig{URL: databaseURL, MaxConns: 5, MinConns: 0, HealthTimeout: 5 * time.Second})
	if err != nil {
		t.Fatalf("open integration database: %v", err)
	}
	defer pool.Close()
	if err := ApplyMigrations(ctx, pool); err != nil {
		t.Fatalf("apply migrations: %v", err)
	}
	plan, _, _, _ := selectionRepositoryFixture(t)
	experimentID := integrationExperimentUUID(t)
	createdAt := time.Date(2026, 12, 31, 10, 0, 0, 0, time.UTC)
	plans, err := NewExperimentRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	if err := plans.Create(ctx, experimentID, plan, createdAt); err != nil {
		t.Fatalf("persist parent experiment: %v", err)
	}
	protocol, artifact := validationReportPersistenceFixture(t, experimentID, plan)
	protocols, err := NewExperimentValidationRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	if created, err := protocols.StoreProtocol(ctx, experimentID, protocol, createdAt.Add(time.Minute)); err != nil || !created {
		t.Fatalf("store protocol=(%v,%v)", created, err)
	}
	reports, err := NewExperimentValidationReportRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	if created, err := reports.Store(ctx, experimentID, artifact, createdAt.Add(2*time.Minute)); err != nil || !created {
		t.Fatalf("first report store=(%v,%v)", created, err)
	}
	if created, err := reports.Store(ctx, experimentID, artifact, createdAt.Add(3*time.Minute)); err != nil || created {
		t.Fatalf("idempotent report replay=(%v,%v)", created, err)
	}
	nextUncertainty := artifact.Uncertainty
	nextUncertainty.Limitations = append(append([]string(nil), nextUncertainty.Limitations...), "reassembled after additional evaluation activity")
	nextArtifact, err := experiment.BuildValidationReportArtifact(
		experimentID, protocol, artifact.Evaluations, nil, nextUncertainty, artifact.Policy,
	)
	if err != nil {
		t.Fatalf("build later validation report snapshot: %v", err)
	}
	if created, err := reports.Store(ctx, experimentID, nextArtifact, createdAt.Add(4*time.Minute)); err != nil || !created {
		t.Fatalf("store later report snapshot=(%v,%v)", created, err)
	}
	loaded, err := reports.Get(ctx, experimentID, protocol.Fingerprint)
	if err != nil {
		t.Fatalf("integrity-read latest validation report: %v", err)
	}
	if loaded.Fingerprint != nextArtifact.Fingerprint || loaded.Protocol.Fingerprint != protocol.Fingerprint || loaded.PromotionEligible {
		t.Fatalf("latest report snapshot differs from canonical artifact: %+v", loaded)
	}
	_, err = reports.Get(ctx, experimentID, "ffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffff")
	if err != ErrValidationReportNotFound {
		t.Fatalf("missing report error=%v, want not found", err)
	}
}
