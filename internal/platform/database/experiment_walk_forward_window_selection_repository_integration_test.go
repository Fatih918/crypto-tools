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

func TestExperimentWalkForwardWindowSelectionRepositoryPostgresIntegration(t *testing.T) {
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

	plan, _, policy, candidates := selectionRepositoryFixture(t)
	experimentID := integrationExperimentUUID(t)
	createdAt := time.Date(2026, 12, 26, 10, 0, 0, 0, time.UTC)
	plans, err := NewExperimentRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	if err := plans.Create(ctx, experimentID, plan, createdAt); err != nil {
		t.Fatalf("persist parent experiment: %v", err)
	}

	schedule, err := experiment.BuildWalkForwardSchedule(
		experiment.WalkForwardIdentity{
			DatasetFingerprint:       plan.DatasetFingerprint,
			StrategyFingerprint:      strings.Repeat("b", 64),
			EngineVersion:            plan.BaseInput.EngineVersion,
			MetricVersion:            "cip-metrics-v1",
			ExecutionCostFingerprint: strings.Repeat("c", 64),
		},
		plan.BaseInput.Range,
		plan.BaseInput.Scopes,
		experiment.WalkForwardSpec{
			Mode:           experiment.WalkForwardRolling,
			WindowDuration: plan.BaseInput.Range.End.Sub(plan.BaseInput.Range.Start),
			StepDuration:   plan.BaseInput.Range.End.Sub(plan.BaseInput.Range.Start),
			Ratios:         experiment.DefaultSplitRatios(),
			PurgeEmbargo:   experiment.PurgeEmbargoPolicy{PurgeDuration: time.Hour, EmbargoDuration: time.Hour},
		},
	)
	if err != nil {
		t.Fatalf("build canonical schedule: %v", err)
	}
	if len(schedule.Windows) != 1 {
		t.Fatalf("schedule windows = %d, want exactly one", len(schedule.Windows))
	}
	scheduleRepository, err := NewExperimentWalkForwardScheduleRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	if created, err := scheduleRepository.Store(ctx, experimentID, schedule, createdAt.Add(time.Minute)); err != nil || !created {
		t.Fatalf("persist schedule = (%v, %v), want (true, nil)", created, err)
	}

	artifact, err := experiment.BuildWalkForwardWindowSelection(
		schedule, schedule.Windows[0].ID, plan, policy, candidates,
	)
	if err != nil {
		t.Fatalf("build canonical window selection: %v", err)
	}
	repository, err := NewExperimentWalkForwardWindowSelectionRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	if created, err := repository.Store(ctx, experimentID, schedule.Fingerprint, artifact, createdAt.Add(2*time.Minute)); err != nil || !created {
		t.Fatalf("first window-selection store = (%v, %v), want (true, nil)", created, err)
	}
	if created, err := repository.Store(ctx, experimentID, schedule.Fingerprint, artifact, createdAt.Add(3*time.Minute)); err != nil || created {
		t.Fatalf("idempotent window-selection store = (%v, %v), want (false, nil)", created, err)
	}
	loaded, err := repository.Get(ctx, experimentID, schedule.Fingerprint, schedule.Windows[0].ID)
	if err != nil {
		t.Fatalf("integrity-read window selection: %v", err)
	}
	if loaded.Fingerprint != artifact.Fingerprint ||
		loaded.SelectionArtifact.Fingerprint != artifact.SelectionArtifact.Fingerprint ||
		loaded.WindowID != schedule.Windows[0].ID {
		t.Fatalf("loaded artifact differs from persisted canonical selection: %+v", loaded)
	}

	// The schedule read model must preserve the selected-but-not-dispatched state.
	reconciled, err := ReconcilePersistedWalkForwardSchedule(ctx, pool, experimentID, schedule.Fingerprint)
	if err != nil {
		t.Fatalf("reconcile persisted schedule after selection: %v", err)
	}
	if reconciled.ExecutableCount != 1 || reconciled.Counts[experiment.WalkForwardExecutionNotDispatched] != 1 {
		t.Fatalf("selection was not reconciled as execution_not_dispatched: %+v", reconciled)
	}

	otherPolicy := policy
	otherPolicy.ID = "different-window-selection-policy"
	conflicting, err := experiment.BuildWalkForwardWindowSelection(
		schedule, schedule.Windows[0].ID, plan, otherPolicy, candidates,
	)
	if err != nil {
		t.Fatalf("build conflicting selection: %v", err)
	}
	if _, err := repository.Store(ctx, experimentID, schedule.Fingerprint, conflicting, createdAt.Add(4*time.Minute)); !errors.Is(err, ErrWalkForwardWindowSelectionConflict) {
		t.Fatalf("conflicting selection store error = %v, want ErrWalkForwardWindowSelectionConflict", err)
	}
	if _, err := repository.Get(ctx, experimentID, schedule.Fingerprint, strings.Repeat("f", 64)); !errors.Is(err, ErrWalkForwardWindowSelectionNotFound) {
		t.Fatalf("missing selection error = %v, want ErrWalkForwardWindowSelectionNotFound", err)
	}
	if _, err := pool.Exec(ctx, `UPDATE cip.experiment_walk_forward_window_selections
		SET created_at=$1 WHERE experiment_id=$2 AND schedule_fingerprint=$3 AND window_id=$4`,
		createdAt.Add(5*time.Minute), experimentID, schedule.Fingerprint, schedule.Windows[0].ID); err == nil {
		t.Fatal("immutable walk-forward window selection accepted UPDATE")
	}
	if _, err := pool.Exec(ctx, `DELETE FROM cip.experiment_walk_forward_window_selections
		WHERE experiment_id=$1 AND schedule_fingerprint=$2 AND window_id=$3`,
		experimentID, schedule.Fingerprint, schedule.Windows[0].ID); err == nil {
		t.Fatal("immutable walk-forward window selection accepted DELETE")
	}

	// Simulate privileged storage corruption, restoring the append-only trigger
	// before commit. A normal preflight read must fail closed.
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatalf("begin corrupted window-selection fixture: %v", err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	if _, err := tx.Exec(ctx, `ALTER TABLE cip.experiment_walk_forward_window_selections
		DISABLE TRIGGER experiment_walk_forward_window_selections_immutable`); err != nil {
		t.Fatalf("temporarily disable immutable window-selection trigger: %v", err)
	}
	if _, err := tx.Exec(ctx, `UPDATE cip.experiment_walk_forward_window_selections
		SET artifact_payload='{}'::jsonb
		WHERE experiment_id=$1 AND schedule_fingerprint=$2 AND window_id=$3`,
		experimentID, schedule.Fingerprint, schedule.Windows[0].ID); err != nil {
		t.Fatalf("corrupt persisted window-selection payload: %v", err)
	}
	if _, err := tx.Exec(ctx, `ALTER TABLE cip.experiment_walk_forward_window_selections
		ENABLE TRIGGER experiment_walk_forward_window_selections_immutable`); err != nil {
		t.Fatalf("restore immutable window-selection trigger: %v", err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatalf("commit corrupted window-selection fixture: %v", err)
	}
	if _, err := repository.Get(ctx, experimentID, schedule.Fingerprint, schedule.Windows[0].ID); !errors.Is(err, ErrInvalidExperimentRecord) {
		t.Fatalf("corrupted window-selection read error = %v, want ErrInvalidExperimentRecord", err)
	}
	if _, err := ReconcilePersistedWalkForwardSchedule(ctx, pool, experimentID, schedule.Fingerprint); !errors.Is(err, ErrInvalidExperimentRecord) {
		t.Fatalf("reconciliation accepted corrupted selection: %v", err)
	}
}
