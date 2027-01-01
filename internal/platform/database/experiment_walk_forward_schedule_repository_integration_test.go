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

func buildWalkForwardPersistenceFixture(t *testing.T, plan experiment.Plan) experiment.WalkForwardSchedule {
	t.Helper()
	schedule, err := experiment.BuildWalkForwardSchedule(
		experiment.WalkForwardIdentity{
			DatasetFingerprint:       plan.DatasetFingerprint,
			StrategyFingerprint:      plan.Fingerprint,
			EngineVersion:            plan.BaseInput.EngineVersion,
			MetricVersion:            "cip-metrics-v1",
			ExecutionCostFingerprint: strings.Repeat("c", 64),
		},
		plan.BaseInput.Range,
		plan.BaseInput.Scopes,
		experiment.WalkForwardSpec{
			Mode:           experiment.WalkForwardRolling,
			WindowDuration: 480 * time.Hour,
			StepDuration:   240 * time.Hour,
			Ratios:         experiment.DefaultSplitRatios(),
			PurgeEmbargo:   experiment.PurgeEmbargoPolicy{PurgeDuration: time.Hour, EmbargoDuration: time.Hour},
		},
	)
	if err != nil {
		t.Fatalf("build walk-forward persistence fixture: %v", err)
	}
	return schedule
}

func TestExperimentWalkForwardScheduleRepositoryPostgresIntegration(t *testing.T) {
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
	createdAt := time.Date(2026, 12, 26, 10, 0, 0, 0, time.UTC)
	plans, err := NewExperimentRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	if err := plans.Create(ctx, experimentID, plan, createdAt); err != nil {
		t.Fatalf("persist parent experiment: %v", err)
	}
	schedule := buildWalkForwardPersistenceFixture(t, plan)
	repository, err := NewExperimentWalkForwardScheduleRepository(pool)
	if err != nil {
		t.Fatal(err)
	}

	created, err := repository.Store(ctx, experimentID, schedule, createdAt.Add(time.Minute))
	if err != nil || !created {
		t.Fatalf("first schedule store = (%v, %v), want (true, nil)", created, err)
	}
	created, err = repository.Store(ctx, experimentID, schedule, createdAt.Add(2*time.Minute))
	if err != nil || created {
		t.Fatalf("idempotent schedule store = (%v, %v), want (false, nil)", created, err)
	}
	loaded, err := repository.Get(ctx, experimentID, schedule.Fingerprint)
	if err != nil {
		t.Fatalf("integrity-read persisted schedule: %v", err)
	}
	if loaded.Fingerprint != schedule.Fingerprint || len(loaded.Windows) != len(schedule.Windows) ||
		len(loaded.Skipped) != len(schedule.Skipped) {
		t.Fatalf("loaded schedule identity/counts differ: got fingerprint=%s windows=%d skipped=%d",
			loaded.Fingerprint, len(loaded.Windows), len(loaded.Skipped))
	}
	for i := range schedule.Windows {
		if loaded.Windows[i].ID != schedule.Windows[i].ID ||
			loaded.Windows[i].Split.Fingerprint != schedule.Windows[i].Split.Fingerprint ||
			loaded.Windows[i].LeakageSafeSplit.Fingerprint != schedule.Windows[i].LeakageSafeSplit.Fingerprint {
			t.Fatalf("loaded window %d differs from persisted canonical schedule", i)
		}
	}

	lineageRepository, err := NewExperimentResearchTrialLineageRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	lineage, err := lineageRepository.ResolveWalkForwardTrialLineage(ctx, experimentID)
	if err != nil {
		t.Fatalf("resolve persisted walk-forward lineage: %v", err)
	}
	if lineage.ExpectedCount != len(schedule.Windows) || lineage.ObservedCount != len(schedule.Windows) ||
		lineage.UnresolvedCount != len(schedule.Windows) || lineage.Complete {
		t.Fatalf("unselected windows were not retained as unresolved lineage candidates: %+v", lineage)
	}
	if err := experiment.ValidateWalkForwardTrialLineage(lineage); err != nil {
		t.Fatalf("validate persisted walk-forward lineage: %v", err)
	}

	tampered := schedule
	tampered.Windows = append([]experiment.WalkForwardWindow(nil), schedule.Windows...)
	tampered.Windows[0].Range.End = tampered.Windows[0].Range.End.Add(time.Hour)
	if _, err := repository.Store(ctx, experimentID, tampered, createdAt.Add(3*time.Minute)); !errors.Is(err, ErrInvalidExperimentRecord) {
		t.Fatalf("tampered schedule store error = %v, want ErrInvalidExperimentRecord", err)
	}

	otherPlan, _, _, _ := selectionRepositoryFixture(t)
	otherPlan.DatasetFingerprint = strings.Repeat("d", 64)
	otherSchedule := buildWalkForwardPersistenceFixture(t, otherPlan)
	if _, err := repository.Store(ctx, experimentID, otherSchedule, createdAt.Add(4*time.Minute)); !errors.Is(err, ErrInvalidExperimentRecord) {
		t.Fatalf("different parent dataset store error = %v, want ErrInvalidExperimentRecord", err)
	}

	if _, err := repository.Get(ctx, experimentID, strings.Repeat("f", 64)); !errors.Is(err, ErrWalkForwardScheduleNotFound) {
		t.Fatalf("missing schedule error = %v, want ErrWalkForwardScheduleNotFound", err)
	}
	if _, err := pool.Exec(ctx, `UPDATE cip.experiment_walk_forward_schedules
		SET created_at=$1 WHERE experiment_id=$2 AND schedule_fingerprint=$3`,
		createdAt.Add(5*time.Minute), experimentID, schedule.Fingerprint); err == nil {
		t.Fatal("immutable walk-forward schedule accepted UPDATE")
	}
	if _, err := pool.Exec(ctx, `DELETE FROM cip.experiment_walk_forward_windows
		WHERE experiment_id=$1 AND schedule_fingerprint=$2`, experimentID, schedule.Fingerprint); err == nil {
		t.Fatal("immutable walk-forward windows accepted DELETE")
	}
}
