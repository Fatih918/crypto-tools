package database

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/Fatih918/crypto-tools/internal/experiment"
)

func TestValidationUncertaintyRepositoryRequiresPersistedFinalTestSource(t *testing.T) {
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
		t.Fatalf("persist parent plan: %v", err)
	}
	protocol, _ := validationReportPersistenceFixture(t, experimentID, plan)
	protocols, err := NewExperimentValidationRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	if created, err := protocols.StoreProtocol(ctx, experimentID, protocol, createdAt.Add(time.Minute)); err != nil || !created {
		t.Fatalf("store protocol=(%v,%v)", created, err)
	}
	repository, err := NewExperimentValidationUncertaintyRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	policy := experiment.ValidationUncertaintyPolicy{ConfidenceLevel: "0.95", BlockLength: 4, Resamples: 1000, Seed: 42}
	if _, err := repository.Get(ctx, experimentID, protocol.Fingerprint); !errors.Is(err, ErrValidationUncertaintyNotFound) {
		t.Fatalf("missing artifact error=%v, want not found", err)
	}
	if _, _, err := repository.GetOrBuild(ctx, experimentID, protocol.Fingerprint, policy, createdAt.Add(2*time.Minute)); !errors.Is(err, ErrValidationUncertaintyUnavailable) {
		t.Fatalf("without final-test manifest, uncertainty must remain unavailable; got %v", err)
	}
	finalManifest, err := experiment.BuildValidationEvaluationManifest(protocol, experiment.ValidationRoleFinalTest, protocol.FinalTest.ID)
	if err != nil {
		t.Fatal(err)
	}
	if created, err := protocols.StoreManifest(ctx, experimentID, protocol.Fingerprint, finalManifest, createdAt.Add(3*time.Minute)); err != nil || !created {
		t.Fatalf("store final-test manifest=(%v,%v)", created, err)
	}
	if _, _, err := repository.GetOrBuild(ctx, experimentID, protocol.Fingerprint, policy, createdAt.Add(4*time.Minute)); !errors.Is(err, ErrValidationUncertaintyUnavailable) {
		t.Fatalf("without accepted final-test execution, uncertainty must remain unavailable; got %v", err)
	}
}
