package database

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Fatih918/crypto-tools/internal/backtest"
	"github.com/Fatih918/crypto-tools/internal/experiment"
)

func TestExecutionStressEvidenceRepositoryPostgresAcceptance(t *testing.T) {
	databaseURL := os.Getenv("CIP_TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("CIP_TEST_DATABASE_URL is not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	pool, err := Open(ctx, PoolConfig{URL: databaseURL, MaxConns: 6, MinConns: 0, HealthTimeout: 5 * time.Second})
	if err != nil {
		t.Fatalf("open integration database: %v", err)
	}
	defer pool.Close()
	if err := ApplyMigrations(ctx, pool); err != nil {
		t.Fatalf("apply migrations: %v", err)
	}

	parentPlan, _, _, _ := selectionRepositoryFixture(t)
	experimentID := integrationExperimentUUID(t)
	now := time.Date(2026, 12, 31, 13, 0, 0, 0, time.UTC)
	plans, err := NewExperimentRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	if err := plans.Create(ctx, experimentID, parentPlan, now); err != nil {
		t.Fatalf("create experiment: %v", err)
	}

	runRepo, err := NewBacktestRunRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	runIDs := []string{integrationExperimentUUID(t), integrationExperimentUUID(t), integrationExperimentUUID(t)}
	for _, runID := range runIDs {
		manifest := integrationBacktestRunManifest(t)
		manifest.RunID = runID
		manifest.CreatedAt = now.Add(time.Minute)
		if err := runRepo.Create(ctx, manifest); err != nil {
			t.Fatalf("create run %s: %v", runID, err)
		}
		if err := runRepo.AppendStatus(ctx, runID, backtest.BacktestRunRunning, now.Add(2*time.Minute)); err != nil {
			t.Fatalf("start run %s: %v", runID, err)
		}
		if err := runRepo.AppendStatus(ctx, runID, backtest.BacktestRunSucceeded, now.Add(3*time.Minute)); err != nil {
			t.Fatalf("succeed run %s: %v", runID, err)
		}
	}
	stressPlan, err := experiment.BuildExecutionStressPlan(runIDs[0], runIDs[1:])
	if err != nil {
		t.Fatal(err)
	}
	scenarios := make([]experiment.ExecutionStressScenario, 0, len(stressPlan.StressRunIDs))
	for i, runID := range stressPlan.StressRunIDs {
		scenarios = append(scenarios, experiment.ExecutionStressScenario{
			ID: runID, RunID: runID,
			InputFingerprint: strings.Repeat("1", 64), ResultFingerprint: strings.Repeat("2", 64),
			NonCostInputFingerprint: strings.Repeat("3", 64), CostPolicyFingerprint: strings.Repeat([]string{"5", "6"}[i], 64),
			NetPnL: []string{"-12", "-20"}[i], Adverse: true, AmbiguousOHLCRule: "stop_first",
		})
	}
	artifact, err := experiment.BuildExecutionStressEvidenceArtifact(experimentID, stressPlan, strings.Repeat("8", 64), strings.Repeat("9", 64), strings.Repeat("3", 64), strings.Repeat("4", 64), "100", scenarios)
	if err != nil {
		t.Fatalf("build artifact: %v", err)
	}
	repository, err := NewExperimentExecutionStressEvidenceRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	if created, err := repository.Store(ctx, artifact, now.Add(4*time.Minute)); err != nil || !created {
		t.Fatalf("first store=(%v,%v)", created, err)
	}
	if created, err := repository.Store(ctx, artifact, now.Add(5*time.Minute)); err != nil || created {
		t.Fatalf("idempotent replay=(%v,%v)", created, err)
	}
	loaded, err := repository.Get(ctx, experimentID, stressPlan.Fingerprint)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if loaded.Fingerprint != artifact.Fingerprint || len(loaded.Scenarios) != 2 {
		t.Fatalf("loaded artifact differs: %+v", loaded)
	}
	byBaseline, err := repository.GetByBaselineRun(ctx, experimentID, stressPlan.BaselineRunID)
	if err != nil || byBaseline.Fingerprint != artifact.Fingerprint {
		t.Fatalf("GetByBaselineRun=(%+v,%v)", byBaseline, err)
	}
	byFingerprint, err := repository.GetByArtifactFingerprint(ctx, experimentID, artifact.Fingerprint)
	if err != nil || byFingerprint.Fingerprint != artifact.Fingerprint {
		t.Fatalf("GetByArtifactFingerprint=(%+v,%v)", byFingerprint, err)
	}
	if _, err := repository.Get(ctx, experimentID, strings.Repeat("a", 64)); !errors.Is(err, ErrExecutionStressEvidenceNotFound) {
		t.Fatalf("missing artifact error=%v", err)
	}
	if _, err := pool.Exec(ctx, `UPDATE cip.experiment_execution_stress_evidence SET created_at=$1
		WHERE experiment_id=$2 AND plan_fingerprint=$3`, now.Add(6*time.Minute), experimentID, stressPlan.Fingerprint); err == nil {
		t.Fatal("immutable evidence update was accepted")
	}
	if _, err := pool.Exec(ctx, `DELETE FROM cip.experiment_execution_stress_evidence_scenarios
		WHERE experiment_id=$1 AND plan_fingerprint=$2`, experimentID, stressPlan.Fingerprint); err == nil {
		t.Fatal("immutable scenario deletion was accepted")
	}
}
