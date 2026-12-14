package database

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/Fatih918/crypto-tools/internal/experiment"
)

func TestPartitionExecutionLifecycleLedgerPostgresIntegration(t *testing.T) {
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
	createdAt := time.Date(2026, 12, 14, 6, 0, 0, 0, time.UTC)
	plans, err := NewExperimentRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	if err := plans.Create(ctx, experimentID, plan, createdAt); err != nil {
		t.Fatalf("persist experiment: %v", err)
	}

	execution, _, err := experiment.BuildPartitionExecution(plan, plan.Trials[0].ID, split, experiment.PartitionTrain)
	if err != nil {
		t.Fatalf("build train execution: %v", err)
	}
	repository, err := NewExperimentPartitionExecutionRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	created, err := repository.Store(ctx, experimentID, execution, split, createdAt.Add(time.Minute))
	if err != nil || !created {
		t.Fatalf("store partition execution = (%v, %v)", created, err)
	}

	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	event, err := repository.LatestEventInTx(ctx, tx, experimentID, execution.ID)
	if err != nil {
		t.Fatalf("read initial lifecycle event: %v", err)
	}
	if event.Type != "queued" || event.AttemptNumber != 0 || !event.OccurredAt.Equal(createdAt.Add(time.Minute)) {
		t.Fatalf("unexpected initial partition event: %+v", event)
	}
	if err := repository.AppendEventInTx(ctx, tx, experimentID, execution.ID, event); !errors.Is(err, experiment.ErrInvalidPartitionEvent) {
		t.Fatalf("duplicate queued event error = %v, want ErrInvalidPartitionEvent", err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatalf("commit lifecycle read: %v", err)
	}

	var eventCount int
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM cip.experiment_partition_execution_events WHERE partition_execution_id=$1`, execution.ID).Scan(&eventCount); err != nil {
		t.Fatal(err)
	}
	if eventCount != 1 {
		t.Fatalf("partition lifecycle event count = %d, want initial event only", eventCount)
	}
	if _, err := pool.Exec(ctx, `UPDATE cip.experiment_partition_execution_events SET occurred_at=$1 WHERE partition_execution_id=$2`, createdAt.Add(2*time.Minute), execution.ID); err == nil {
		t.Fatal("append-only partition lifecycle event accepted UPDATE")
	}
	if _, err := pool.Exec(ctx, `DELETE FROM cip.experiment_partition_execution_events WHERE partition_execution_id=$1`, execution.ID); err == nil {
		t.Fatal("append-only partition lifecycle event accepted DELETE")
	}
}
