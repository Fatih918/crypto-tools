package database

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/Fatih918/crypto-tools/internal/experiment"
)

func TestExperimentPartitionExecutionRepositoryPostgresIntegration(t *testing.T) {
	databaseURL := os.Getenv("CIP_TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("CIP_TEST_DATABASE_URL is not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	pool, err := Open(ctx, PoolConfig{URL: databaseURL, MaxConns: 4, MinConns: 0, HealthTimeout: 5 * time.Second})
	if err != nil {
		t.Fatalf("open integration database: %v", err)
	}
	defer pool.Close()
	if err := ApplyMigrations(ctx, pool); err != nil {
		t.Fatalf("apply migrations: %v", err)
	}

	plan, split, _, _ := selectionRepositoryFixture(t)
	experimentID := integrationExperimentUUID(t)
	now := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	plans, err := NewExperimentRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	if err := plans.Create(ctx, experimentID, plan, now); err != nil {
		t.Fatalf("persist experiment plan: %v", err)
	}

	execution, _, err := experiment.BuildPartitionExecution(plan, plan.Trials[0].ID, split, experiment.PartitionTrain)
	if err != nil {
		t.Fatalf("build train partition execution: %v", err)
	}
	repository, err := NewExperimentPartitionExecutionRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	created, err := repository.Store(ctx, experimentID, execution, split, now.Add(time.Minute))
	if err != nil || !created {
		t.Fatalf("first partition execution store = (%v, %v), want (true, nil)", created, err)
	}
	created, err = repository.Store(ctx, experimentID, execution, split, now.Add(2*time.Minute))
	if err != nil || created {
		t.Fatalf("idempotent partition execution store = (%v, %v), want (false, nil)", created, err)
	}
	loaded, loadedSplit, err := repository.Get(ctx, experimentID, execution.ID)
	if err != nil {
		t.Fatalf("get partition execution: %v", err)
	}
	if loaded.ID != execution.ID || loaded.InputFingerprint != execution.InputFingerprint ||
		loadedSplit.Fingerprint != split.Fingerprint || loaded.Partition != experiment.PartitionTrain {
		t.Fatalf("loaded partition execution differs: execution=%+v split=%+v", loaded, loadedSplit)
	}

	// A caller-owned transaction can atomically compose partition persistence
	// with queue admission. Rolling it back must leave no partition record.
	validation, _, err := experiment.BuildPartitionExecution(plan, plan.Trials[0].ID, split, experiment.PartitionValidation)
	if err != nil {
		t.Fatal(err)
	}
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatalf("begin caller-owned partition transaction: %v", err)
	}
	if created, err := repository.StoreInTx(ctx, tx, experimentID, validation, split, now.Add(3*time.Minute)); err != nil || !created {
		_ = tx.Rollback(ctx)
		t.Fatalf("transactional partition store = (%v, %v), want (true, nil)", created, err)
	}
	if err := tx.Rollback(ctx); err != nil {
		t.Fatalf("rollback caller-owned partition transaction: %v", err)
	}
	if _, _, err := repository.Get(ctx, experimentID, validation.ID); !errors.Is(err, ErrPartitionExecutionNotFound) {
		t.Fatalf("rolled-back partition execution lookup error = %v, want ErrPartitionExecutionNotFound", err)
	}

	// GetInTx participates in a caller-owned read transaction without committing it.
	readTx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatalf("begin caller-owned partition read: %v", err)
	}
	readExecution, readSplit, err := repository.GetInTx(ctx, readTx, experimentID, execution.ID)
	if err != nil {
		_ = readTx.Rollback(ctx)
		t.Fatalf("get partition execution in transaction: %v", err)
	}
	if readExecution.ID != execution.ID || readSplit.Fingerprint != split.Fingerprint {
		_ = readTx.Rollback(ctx)
		t.Fatalf("transactional partition read differs: %+v", readExecution)
	}
	if err := readTx.Commit(ctx); err != nil {
		t.Fatalf("commit caller-owned partition read: %v", err)
	}

	tampered := execution
	tampered.Range.End = tampered.Range.End.Add(time.Hour)
	if _, err := repository.Store(ctx, experimentID, tampered, split, now.Add(3*time.Minute)); !errors.Is(err, ErrInvalidExperimentRecord) {
		t.Fatalf("tampered execution store error = %v, want ErrInvalidExperimentRecord", err)
	}
	if _, err := repository.Store(ctx, integrationExperimentUUID(t), validation, split, now.Add(4*time.Minute)); !errors.Is(err, ErrExperimentNotFound) {
		t.Fatalf("unknown experiment store error = %v, want ErrExperimentNotFound", err)
	}
	if _, _, err := repository.Get(ctx, experimentID, "missing-partition-execution"); !errors.Is(err, ErrPartitionExecutionNotFound) {
		t.Fatalf("missing execution error = %v, want ErrPartitionExecutionNotFound", err)
	}
	if _, err := pool.Exec(ctx, `UPDATE cip.experiment_partition_executions
		SET created_at=$1 WHERE partition_execution_id=$2`, now.Add(6*time.Minute), execution.ID); err == nil {
		t.Fatal("immutable partition execution update was accepted")
	}
	if _, err := pool.Exec(ctx, `DELETE FROM cip.experiment_partition_executions
		WHERE partition_execution_id=$1`, execution.ID); err == nil {
		t.Fatal("immutable partition execution delete was accepted")
	}
}
