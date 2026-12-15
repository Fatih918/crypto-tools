package database

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Fatih918/crypto-tools/internal/experiment"
)

func TestExperimentPartitionSampleEvidenceRejectsMismatchedM13Digest(t *testing.T) {
	databaseURL := os.Getenv("CIP_TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("CIP_TEST_DATABASE_URL is not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	pool, err := Open(ctx, PoolConfig{URL: databaseURL, MaxConns: 5, MinConns: 0, HealthTimeout: 5 * time.Second})
	if err != nil {
		t.Fatalf("open integration database: %v", err)
	}
	defer pool.Close()
	if err := ApplyMigrations(ctx, pool); err != nil {
		t.Fatalf("apply migrations: %v", err)
	}

	plan, split, _, _ := selectionRepositoryFixture(t)
	experimentID := integrationExperimentUUID(t)
	now := time.Date(2026, 12, 14, 5, 0, 0, 0, time.UTC)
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
	executions, err := NewExperimentPartitionExecutionRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	if created, err := executions.Store(ctx, experimentID, execution, split, now.Add(time.Minute)); err != nil || !created {
		t.Fatalf("persist partition execution = (%v, %v), want (true, nil)", created, err)
	}

	// The fixture has a succeeded M13 manifest and result envelope, but the
	// partition event deliberately carries a different result digest.
	m13 := createSelectionRepositoryEvidence(
		t, ctx, pool, plan, split, plan.Trials[0], experiment.PartitionTrain,
		selectionRepositoryExecutionFingerprint(t, plan.BaseInput), "e",
	)
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatalf("begin partition event transaction: %v", err)
	}
	if err := executions.AppendEventInTx(ctx, tx, experimentID, execution.ID, experiment.PartitionExecutionEvent{
		AttemptNumber: 1, Type: "running", OccurredAt: now.Add(time.Minute + time.Second),
		BacktestRunID: m13.RunID,
	}); err != nil {
		_ = tx.Rollback(ctx)
		t.Fatalf("append running partition event: %v", err)
	}
	if err := executions.AppendEventInTx(ctx, tx, experimentID, execution.ID, experiment.PartitionExecutionEvent{
		AttemptNumber: 1, Type: "succeeded", OccurredAt: now.Add(time.Minute + 2*time.Second),
		BacktestRunID: m13.RunID, ResultFingerprint: strings.Repeat("f", 64),
	}); err != nil {
		_ = tx.Rollback(ctx)
		t.Fatalf("append succeeded partition event: %v", err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatalf("commit partition events: %v", err)
	}

	repository, err := NewExperimentPartitionSampleEvidenceRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	if _, created, err := repository.Store(ctx, experimentID, execution.ID, now.Add(3*time.Minute)); err == nil || created {
		t.Fatalf("mismatched M13 result digest store = (created=%v, err=%v), want rejection", created, err)
	}
	var count int
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM cip.experiment_partition_sample_evidence
		WHERE experiment_id=$1 AND partition_execution_id=$2`, experimentID, execution.ID).Scan(&count); err != nil {
		t.Fatalf("count persisted evidence: %v", err)
	}
	if count != 0 {
		t.Fatalf("mismatched evidence persisted %d rows, want 0", count)
	}
	if _, err := repository.Get(ctx, experimentID, execution.ID); !errors.Is(err, ErrPartitionSampleEvidenceNotFound) {
		t.Fatalf("missing evidence lookup error = %v, want ErrPartitionSampleEvidenceNotFound", err)
	}
}
