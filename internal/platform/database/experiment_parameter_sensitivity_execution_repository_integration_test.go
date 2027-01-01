package database

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/Fatih918/crypto-tools/internal/backtest"
	"github.com/Fatih918/crypto-tools/internal/experiment"
	"github.com/Fatih918/crypto-tools/internal/strategy"
)

func TestExperimentParameterSensitivityExecutionRepositoryPostgresIntegration(t *testing.T) {
	databaseURL := os.Getenv("CIP_TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("CIP_TEST_DATABASE_URL is not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	pool, err := Open(ctx, PoolConfig{URL: databaseURL, MaxConns: 6, MinConns: 0, HealthTimeout: 5 * time.Second})
	if err != nil {
		t.Fatalf("open integration database: %v", err)
	}
	defer pool.Close()
	if err := ApplyMigrations(ctx, pool); err != nil {
		t.Fatalf("apply migrations: %v", err)
	}

	plan, split, policy, candidates := selectionRepositoryFixture(t)
	definition := sensitivityExecutionRepositoryDefinition()
	experimentID := integrationExperimentUUID(t)
	now := time.Date(2026, 12, 28, 5, 0, 0, 0, time.UTC)
	plans, err := NewExperimentRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	if err := plans.Create(ctx, experimentID, plan, now); err != nil {
		t.Fatalf("persist parent experiment: %v", err)
	}

	// Build a real selected baseline backed by successful immutable M13
	// train/validation evidence; a no-selection artifact is not a valid source.
	trial := plan.Trials[0]
	executionFingerprint := selectionRepositoryExecutionFingerprint(t, plan.BaseInput)
	train := createSelectionRepositoryEvidence(t, ctx, pool, plan, split, trial, experiment.PartitionTrain, executionFingerprint, "a")
	validation := createSelectionRepositoryEvidence(t, ctx, pool, plan, split, trial, experiment.PartitionValidation, executionFingerprint, "b")
	candidates[0] = experiment.TrialSelectionEvidence{
		TrialID: trial.ID, Ordinal: trial.Ordinal, ParameterFingerprint: trial.ParameterFingerprint,
		Status: experiment.TrialSucceeded, Train: &train, Validation: &validation,
	}
	artifact, err := experiment.BuildSelectionArtifact(plan, split, policy, candidates)
	if err != nil {
		t.Fatalf("build selected artifact: %v", err)
	}
	if artifact.Selection.SelectedTrialID != trial.ID {
		t.Fatalf("selected baseline=%q, want %q", artifact.Selection.SelectedTrialID, trial.ID)
	}
	selections, err := NewExperimentSelectionRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	if created, err := selections.Store(ctx, experimentID, artifact, now.Add(time.Minute)); err != nil || !created {
		t.Fatalf("persist selection artifact=(%v,%v), want (true,nil)", created, err)
	}

	sensitivity, err := experiment.BuildParameterSensitivityPlan(plan, artifact, definition,
		[]experiment.ParameterSensitivityDimension{{Name: "window", Step: "1"}})
	if err != nil {
		t.Fatalf("build sensitivity plan: %v", err)
	}
	repository, err := NewExperimentParameterSensitivityRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	created, err := repository.Store(ctx, experimentID, sensitivity, definition, now.Add(2*time.Minute))
	if err != nil || !created {
		t.Fatalf("first sensitivity store=(%v,%v), want (true,nil)", created, err)
	}
	var parentCount, candidateCount int
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM cip.experiment_parameter_sensitivity_plans
		WHERE experiment_id=$1 AND sensitivity_fingerprint=$2`, experimentID, sensitivity.Fingerprint).Scan(&parentCount); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM cip.experiment_parameter_sensitivity_candidates
		WHERE experiment_id=$1 AND sensitivity_fingerprint=$2`, experimentID, sensitivity.Fingerprint).Scan(&candidateCount); err != nil {
		t.Fatal(err)
	}
	if parentCount != 1 || candidateCount != len(sensitivity.Candidates) {
		t.Fatalf("persisted parent/candidates=(%d,%d), want (1,%d)", parentCount, candidateCount, len(sensitivity.Candidates))
	}

	loaded, err := repository.Get(ctx, experimentID, sensitivity.Fingerprint, definition)
	if err != nil {
		t.Fatalf("integrity-read sensitivity plan: %v", err)
	}
	if loaded.Fingerprint != sensitivity.Fingerprint || len(loaded.Candidates) != len(sensitivity.Candidates) {
		t.Fatal("loaded sensitivity plan differs from canonical domain artifact")
	}
	created, err = repository.Store(ctx, experimentID, sensitivity, definition, now.Add(3*time.Minute))
	if err != nil || created {
		t.Fatalf("idempotent sensitivity replay=(%v,%v), want (false,nil)", created, err)
	}

	// Candidate execution manifests are separately immutable and are rebuilt
	// from the canonical parent and sensitivity artifacts on every read.
	executionManifest, err := experiment.BuildSensitivityCandidateExecutionManifest(sensitivity, plan, 0)
	if err != nil {
		t.Fatalf("build candidate execution manifest: %v", err)
	}
	executionRepository, err := NewExperimentParameterSensitivityExecutionRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	created, err = executionRepository.StoreManifest(ctx, experimentID, sensitivity, plan, executionManifest, now.Add(4*time.Minute))
	if err != nil || !created {
		t.Fatalf("persist candidate execution manifest=(%v,%v), want (true,nil)", created, err)
	}
	loadedManifest, err := executionRepository.GetManifest(ctx, experimentID, sensitivity.Fingerprint, executionManifest.CandidateID, sensitivity, plan)
	if err != nil {
		t.Fatalf("integrity-read candidate execution manifest: %v", err)
	}
	if loadedManifest.Fingerprint != executionManifest.Fingerprint || loadedManifest.InputFingerprint != sensitivity.Candidates[0].InputFingerprint {
		t.Fatalf("loaded candidate manifest differs from canonical manifest: %+v", loadedManifest)
	}
	created, err = executionRepository.StoreManifest(ctx, experimentID, sensitivity, plan, executionManifest, now.Add(5*time.Minute))
	if err != nil || created {
		t.Fatalf("idempotent candidate manifest replay=(%v,%v), want (false,nil)", created, err)
	}

	// The lineage resolver must retain the complete immutable candidate family.
	// A persisted manifest without dispatch attempts or lifecycle events is
	// unresolved, not omitted and not classified as failed.
	lineageRepository, err := NewExperimentResearchTrialLineageRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	lineage, err := lineageRepository.ResolveSensitivityTrialLineage(ctx, experimentID, definition)
	if err != nil {
		t.Fatalf("resolve never-dispatched sensitivity lineage: %v", err)
	}
	if lineage.TrialsConsidered != len(sensitivity.Candidates) ||
		lineage.UnresolvedTrials != len(sensitivity.Candidates) || lineage.SuccessfulTrials != 0 ||
		lineage.FailedTrials != 0 || lineage.Complete {
		t.Fatalf("never-dispatched lineage=%+v, want all %d candidates unresolved and incomplete", lineage, len(sensitivity.Candidates))
	}
	if _, err := pool.Exec(ctx, `UPDATE cip.experiment_parameter_sensitivity_execution_manifests
		SET created_at=$1 WHERE experiment_id=$2 AND sensitivity_fingerprint=$3 AND candidate_id=$4`,
		now.Add(6*time.Minute), experimentID, sensitivity.Fingerprint, executionManifest.CandidateID); err == nil {
		t.Fatal("immutable candidate execution manifest accepted UPDATE")
	}

	// Simulate privileged out-of-band child corruption while retaining the
	// parent digest. Both Get and idempotent Store must detect it.
	corruptionTx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatalf("begin candidate corruption fixture: %v", err)
	}
	if _, err := corruptionTx.Exec(ctx, `ALTER TABLE cip.experiment_parameter_sensitivity_candidates
		DISABLE TRIGGER experiment_parameter_sensitivity_candidates_immutable`); err != nil {
		_ = corruptionTx.Rollback(context.Background())
		t.Fatalf("disable candidate immutability trigger: %v", err)
	}
	if _, err := corruptionTx.Exec(ctx, `UPDATE cip.experiment_parameter_sensitivity_candidates
		SET candidate_payload=jsonb_set(candidate_payload,'{parameter_name}','"tampered"')
		WHERE experiment_id=$1 AND sensitivity_fingerprint=$2 AND ordinal=0`,
		experimentID, sensitivity.Fingerprint); err != nil {
		_ = corruptionTx.Rollback(context.Background())
		t.Fatalf("tamper candidate payload: %v", err)
	}
	if _, err := corruptionTx.Exec(ctx, `ALTER TABLE cip.experiment_parameter_sensitivity_candidates
		ENABLE TRIGGER experiment_parameter_sensitivity_candidates_immutable`); err != nil {
		_ = corruptionTx.Rollback(context.Background())
		t.Fatalf("restore candidate immutability trigger: %v", err)
	}
	if err := corruptionTx.Commit(ctx); err != nil {
		t.Fatalf("commit candidate corruption: %v", err)
	}
	if _, err := repository.Get(ctx, experimentID, sensitivity.Fingerprint, definition); !errors.Is(err, ErrInvalidSensitivityRecord) {
		t.Fatalf("tampered candidate read error=%v, want ErrInvalidSensitivityRecord", err)
	}
	if _, err := repository.Store(ctx, experimentID, sensitivity, definition, now.Add(4*time.Minute)); !errors.Is(err, ErrInvalidSensitivityRecord) {
		t.Fatalf("tampered idempotent replay error=%v, want ErrInvalidSensitivityRecord", err)
	}
	if _, err := pool.Exec(ctx, `UPDATE cip.experiment_parameter_sensitivity_plans SET created_at=$1
		WHERE experiment_id=$2 AND sensitivity_fingerprint=$3`, now.Add(5*time.Minute), experimentID, sensitivity.Fingerprint); err == nil {
		t.Fatal("immutable sensitivity plan accepted UPDATE")
	}
	if _, err := pool.Exec(ctx, `DELETE FROM cip.experiment_parameter_sensitivity_candidates
		WHERE experiment_id=$1 AND sensitivity_fingerprint=$2`, experimentID, sensitivity.Fingerprint); err == nil {
		t.Fatal("immutable sensitivity candidates accepted DELETE")
	}
}

func sensitivityExecutionRepositoryDefinition() strategy.Definition {
	minimum, maximum := 1.0, 10.0
	return strategy.Definition{
		Identity: backtest.StrategyIdentity{ID: "cip.test.selection-artifact", Version: 1},
		Name:     "Selection Artifact Test", Hypothesis: "Test-only immutable artifact persistence.",
		MarketTypes: []string{"spot"}, Directions: []string{"long"}, Timeframes: []string{"1h"},
		Parameters: []strategy.ParameterDefinition{
			{Name: "window", Type: strategy.ParameterInteger, Required: true, Minimum: &minimum, Maximum: &maximum},
			{Name: "threshold", Type: strategy.ParameterNumber, Default: json.RawMessage("5"), Minimum: &minimum, Maximum: &maximum},
			{Name: "enabled", Type: strategy.ParameterBoolean, Default: json.RawMessage("true")},
		},
		RequiredData:       []strategy.DataRequirement{{ID: "ohlcv", Description: "Finalized OHLCV", Finality: "finalized", Quality: "trusted"}},
		SignalAvailability: "After confirmation.", EntrySemantics: "Next open.",
		StopSemantics: "Structural.", InvalidationSemantics: "Structure invalidation.",
		ExitSemantics: "Fixed risk multiple.", UnsupportedBehavior: "Reject unsupported inputs.",
		ImplementationID: "cip.test.selection-artifact.v1",
	}
}
