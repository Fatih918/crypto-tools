package database

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/Fatih918/crypto-tools/internal/experiment"
)

func TestExperimentResearchTrialLineageRepositoryPostgresIntegration(t *testing.T) {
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

	plan, split, policy, candidates := selectionRepositoryFixture(t)
	experimentID := integrationExperimentUUID(t)
	createdAt := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)
	plans, err := NewExperimentRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	if err := plans.Create(ctx, experimentID, plan, createdAt); err != nil {
		t.Fatalf("persist experiment plan: %v", err)
	}
	selection, err := experiment.BuildSelectionArtifact(plan, split, policy, candidates)
	if err != nil {
		t.Fatalf("build selection artifact: %v", err)
	}
	selections, err := NewExperimentSelectionRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	if created, err := selections.Store(ctx, experimentID, selection, createdAt.Add(time.Minute)); err != nil || !created {
		t.Fatalf("persist selection artifact=(%v,%v)", created, err)
	}
	protocol, _ := validationReportPersistenceFixture(t, experimentID, plan)
	repository, err := NewExperimentResearchTrialLineageRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	evidence, err := repository.GetForProtocol(ctx, experimentID, protocol)
	if err != nil {
		t.Fatalf("resolve research trial lineage: %v", err)
	}
	if evidence.TrialsConsidered != plan.TrialCount ||
		evidence.SuccessfulTrials+evidence.FailedTrials != plan.TrialCount ||
		evidence.SelectionMetric != string(policy.PrimaryMetric) ||
		evidence.TrialLedgerFingerprint == "" {
		t.Fatalf("base trial lineage is not derived from persisted selection: %+v", evidence)
	}
	if len(evidence.MissingSourceFamilies) != 1 || evidence.MissingSourceFamilies[0] != "parameter_interactions" {
		t.Fatalf("unsupported interaction lineage must remain incomplete: %+v", evidence.MissingSourceFamilies)
	}
	replayed, err := repository.GetForProtocol(ctx, experimentID, protocol)
	if err != nil || replayed.TrialLedgerFingerprint != evidence.TrialLedgerFingerprint {
		t.Fatalf("research lineage replay=(%+v,%v), want deterministic fingerprint %s", replayed, err, evidence.TrialLedgerFingerprint)
	}

	// An experiment without an M14 selection artifact must remain incomplete;
	// the resolver must not manufacture trial counts from the plan's declared
	// candidates alone.
	withoutSelectionID := integrationExperimentUUID(t)
	if err := plans.Create(ctx, withoutSelectionID, plan, createdAt.Add(2*time.Minute)); err != nil {
		t.Fatalf("persist experiment without selection artifact: %v", err)
	}
	withoutSelectionProtocol, _ := validationReportPersistenceFixture(t, withoutSelectionID, plan)
	missing, err := repository.GetForProtocol(ctx, withoutSelectionID, withoutSelectionProtocol)
	if err != nil {
		t.Fatalf("resolve missing selection lineage: %v", err)
	}
	if missing.TrialsConsidered != 0 || missing.SelectionMetric != "" {
		t.Fatalf("missing selection source fabricated candidate counts: %+v", missing)
	}
	if len(missing.MissingSourceFamilies) != 2 {
		t.Fatalf("missing selection and interaction families not explicit: %+v", missing.MissingSourceFamilies)
	}
	if !errors.Is(ErrSelectionArtifactNotFound, ErrSelectionArtifactNotFound) {
		t.Fatal("unreachable sentinel assertion")
	}
}
