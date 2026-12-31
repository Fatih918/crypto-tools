package database

import (
	"context"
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
	for index, candidate := range selection.Candidates {
		eventType, errorCode, resultFingerprint, runID := "", "", "", ""
		if candidate.Validation != nil {
			runID = candidate.Validation.RunID
			if candidate.Status == experiment.TrialSucceeded {
				resultFingerprint = candidate.Validation.ResultFingerprint
			}
		}
		switch candidate.Status {
		case experiment.TrialSucceeded:
			eventType = "succeeded"
		case experiment.TrialFailed:
			eventType, errorCode = "failed", "fixture_failed"
		case experiment.TrialCancelled:
			eventType = "cancelled"
		default:
			t.Fatalf("unexpected non-terminal fixture candidate status %q", candidate.Status)
		}
		if eventType == "succeeded" && (runID == "" || resultFingerprint == "") {
			t.Fatalf("successful fixture candidate %s has no M13 validation reference", candidate.TrialID)
		}
		if _, err := pool.Exec(ctx, `INSERT INTO cip.experiment_trial_events
			(trial_id,attempt_number,event_type,occurred_at,error_code,backtest_run_id,result_fingerprint)
			VALUES ($1,1,$2,$3,NULLIF($4,''),NULLIF($5,''),NULLIF($6,''))`,
			candidate.TrialID, eventType, createdAt.Add(time.Duration(index+2)*time.Minute),
			errorCode, runID, resultFingerprint); err != nil {
			t.Fatalf("persist terminal fixture event for %s: %v", candidate.TrialID, err)
		}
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
	if len(selection.Candidates) == 0 {
		t.Fatal("selection fixture has no candidates")
	}
	if _, err := pool.Exec(ctx, `INSERT INTO cip.experiment_trial_events
		(trial_id,attempt_number,event_type,occurred_at)
		VALUES ($1,2,'running',$2)`, selection.Candidates[0].TrialID, createdAt.Add(30*time.Minute)); err != nil {
		t.Fatalf("persist pending retry event: %v", err)
	}
	if _, err := repository.GetForProtocol(ctx, experimentID, protocol); err == nil {
		t.Fatal("research lineage accepted a candidate with a non-terminal latest attempt")
	}

	// An experiment without an M14 selection artifact must remain incomplete;
	// the resolver must not manufacture trial counts from the plan's declared
	// candidates alone.
	withoutSelectionPlan, _, _, _ := selectionRepositoryFixture(t)
	withoutSelectionID := integrationExperimentUUID(t)
	if err := plans.Create(ctx, withoutSelectionID, withoutSelectionPlan, createdAt.Add(2*time.Minute)); err != nil {
		t.Fatalf("persist experiment without selection artifact: %v", err)
	}
	withoutSelectionProtocol, _ := validationReportPersistenceFixture(t, withoutSelectionID, withoutSelectionPlan)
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
}
