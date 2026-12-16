package database

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/Fatih918/crypto-tools/internal/experiment"
)

func TestExperimentTestPartitionExecutionRepositoryPostgresIntegration(t *testing.T) {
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

	plan, split, policy, candidates := selectionRepositoryFixture(t)
	experimentID := integrationExperimentUUID(t)
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	plans, err := NewExperimentRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	if err := plans.Create(ctx, experimentID, plan, now); err != nil {
		t.Fatalf("persist immutable experiment plan: %v", err)
	}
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
		t.Fatalf("build frozen selection artifact: %v", err)
	}
	selections, err := NewExperimentSelectionRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	if created, err := selections.Store(ctx, experimentID, artifact, now.Add(time.Minute)); err != nil || !created {
		t.Fatalf("persist frozen selection artifact = (%v, %v)", created, err)
	}
	readBack, err := selections.Get(ctx, experimentID, artifact.Fingerprint)
	if err != nil {
		t.Fatalf("integrity-read frozen selection artifact: %v", err)
	}
	execution, _, err := experiment.BuildTestPartitionExecution(plan, readBack)
	if err != nil {
		t.Fatalf("build test execution from read-back artifact: %v", err)
	}
	repository, err := NewExperimentTestPartitionExecutionRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	created, err := repository.Store(ctx, experimentID, execution, now.Add(2*time.Minute))
	if err != nil || !created {
		t.Fatalf("first test execution store = (%v, %v), want (true, nil)", created, err)
	}
	created, err = repository.Store(ctx, experimentID, execution, now.Add(3*time.Minute))
	if err != nil || created {
		t.Fatalf("idempotent test execution store = (%v, %v), want (false, nil)", created, err)
	}
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	initial, err := repository.LatestEventInTx(ctx, tx, experimentID, execution.ID)
	if err != nil {
		t.Fatalf("read initial test lifecycle event: %v", err)
	}
	if initial.Type != "queued" || initial.AttemptNumber != 0 || !initial.OccurredAt.Equal(now.Add(2*time.Minute)) {
		t.Fatalf("unexpected initial test lifecycle event: %+v", initial)
	}
	if err := repository.AppendEventInTx(ctx, tx, experimentID, execution.ID, initial); !errors.Is(err, experiment.ErrInvalidTestPartitionEvent) {
		t.Fatalf("duplicate queued test event error = %v, want ErrInvalidTestPartitionEvent", err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatalf("commit lifecycle read: %v", err)
	}
	var eventCount int
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM cip.experiment_test_partition_execution_events
		WHERE test_partition_execution_id=$1`, execution.ID).Scan(&eventCount); err != nil {
		t.Fatal(err)
	}
	if eventCount != 1 {
		t.Fatalf("test lifecycle event count = %d, want initial queued event only", eventCount)
	}
	if _, err := pool.Exec(ctx, `UPDATE cip.experiment_test_partition_execution_events
		SET occurred_at=$1 WHERE test_partition_execution_id=$2`, now.Add(4*time.Minute), execution.ID); err == nil {
		t.Fatal("append-only test lifecycle event accepted UPDATE")
	}
	if _, err := pool.Exec(ctx, `DELETE FROM cip.experiment_test_partition_execution_events
		WHERE test_partition_execution_id=$1`, execution.ID); err == nil {
		t.Fatal("append-only test lifecycle event accepted DELETE")
	}

	loaded, err := repository.Get(ctx, experimentID, execution.ID)
	if err != nil {
		t.Fatalf("read integrity-checked test execution: %v", err)
	}
	if loaded.ID != execution.ID || loaded.SelectionArtifactFingerprint != artifact.Fingerprint ||
		loaded.SelectedTrialID != trial.ID || loaded.InputFingerprint != execution.InputFingerprint ||
		!loaded.Range.Start.Equal(execution.Range.Start) || !loaded.Range.End.Equal(execution.Range.End) {
		t.Fatalf("loaded test execution differs from frozen identity: got %+v want %+v", loaded, execution)
	}
	if _, err := repository.Get(ctx, experimentID, "missing-test-partition"); !errors.Is(err, ErrTestPartitionExecutionNotFound) {
		t.Fatalf("missing execution error = %v, want ErrTestPartitionExecutionNotFound", err)
	}
	if _, err := pool.Exec(ctx, `UPDATE cip.experiment_test_partition_executions
		SET created_at=$1 WHERE test_partition_execution_id=$2`, now.Add(4*time.Minute), execution.ID); err == nil {
		t.Fatal("immutable test execution update was accepted")
	}
	if _, err := pool.Exec(ctx, `DELETE FROM cip.experiment_test_partition_executions
		WHERE test_partition_execution_id=$1`, execution.ID); err == nil {
		t.Fatal("immutable test execution delete was accepted")
	}
}
