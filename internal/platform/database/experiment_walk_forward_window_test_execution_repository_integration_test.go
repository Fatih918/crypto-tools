package database

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Fatih918/crypto-tools/internal/backtest"
	"github.com/Fatih918/crypto-tools/internal/experiment"
)

func TestExperimentWalkForwardWindowTestExecutionLifecyclePostgresIntegration(t *testing.T) {
	databaseURL := strings.TrimSpace(os.Getenv("CIP_TEST_DATABASE_URL"))
	if databaseURL == "" {
		t.Skip("CIP_TEST_DATABASE_URL is not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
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
	createdAt := time.Date(2026, 12, 27, 8, 0, 0, 0, time.UTC)
	plans, err := NewExperimentRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	if err := plans.Create(ctx, experimentID, plan, createdAt); err != nil {
		t.Fatalf("persist parent experiment: %v", err)
	}
	windowDuration := plan.BaseInput.Range.End.Sub(plan.BaseInput.Range.Start)
	schedule, err := experiment.BuildWalkForwardSchedule(
		experiment.WalkForwardIdentity{
			DatasetFingerprint:       plan.DatasetFingerprint,
			StrategyFingerprint:      strings.Repeat("b", 64),
			EngineVersion:            plan.BaseInput.EngineVersion,
			MetricVersion:            "cip-metrics-v1",
			ExecutionCostFingerprint: strings.Repeat("c", 64),
		},
		plan.BaseInput.Range, plan.BaseInput.Scopes,
		experiment.WalkForwardSpec{
			Mode:           experiment.WalkForwardRolling,
			WindowDuration: windowDuration,
			StepDuration:   windowDuration,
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
	schedules, err := NewExperimentWalkForwardScheduleRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	if created, err := schedules.Store(ctx, experimentID, schedule, createdAt.Add(time.Minute)); err != nil || !created {
		t.Fatalf("persist schedule = (%v, %v), want (true, nil)", created, err)
	}
	trial := plan.Trials[0]
	executionFingerprint := selectionRepositoryExecutionFingerprint(t, plan.BaseInput)
	train := createSelectionRepositoryEvidence(t, ctx, pool, plan, split, trial, experiment.PartitionTrain, executionFingerprint, "a")
	validation := createSelectionRepositoryEvidence(t, ctx, pool, plan, split, trial, experiment.PartitionValidation, executionFingerprint, "b")
	candidates[0] = experiment.TrialSelectionEvidence{
		TrialID: trial.ID, Ordinal: trial.Ordinal, ParameterFingerprint: trial.ParameterFingerprint,
		Status: experiment.TrialSucceeded, Train: &train, Validation: &validation,
	}
	selection, err := experiment.BuildWalkForwardWindowSelection(schedule, schedule.Windows[0].ID, plan, policy, candidates)
	if err != nil {
		t.Fatalf("build canonical window selection: %v", err)
	}
	selections, err := NewExperimentWalkForwardWindowSelectionRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	if created, err := selections.Store(ctx, experimentID, schedule.Fingerprint, selection, createdAt.Add(2*time.Minute)); err != nil || !created {
		t.Fatalf("persist selection = (%v, %v), want (true, nil)", created, err)
	}
	execution, testInput, err := experiment.BuildWalkForwardWindowTestExecution(experimentID, schedule, schedule.Windows[0].ID, plan, selection)
	if err != nil {
		t.Fatalf("build canonical window test execution: %v", err)
	}
	repository, err := NewExperimentWalkForwardWindowTestExecutionRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	dispatchTx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatalf("begin atomic dispatch persistence: %v", err)
	}
	defer func() { _ = dispatchTx.Rollback(context.Background()) }()
	if created, err := repository.StoreInTx(ctx, dispatchTx, execution, createdAt.Add(3*time.Minute)); err != nil || !created {
		t.Fatalf("persist execution in dispatch transaction = (%v, %v), want (true, nil)", created, err)
	}
	var initialQueuedCount int
	if err := dispatchTx.QueryRow(ctx, `SELECT count(*) FROM cip.experiment_walk_forward_window_test_execution_events
		WHERE execution_id=$1 AND event_type='queued'`, execution.ID).Scan(&initialQueuedCount); err != nil || initialQueuedCount != 1 {
		t.Fatalf("StoreInTx queued event count = (%d, %v), want (1, nil)", initialQueuedCount, err)
	}
	if created, err := repository.StoreInTx(ctx, dispatchTx, execution, createdAt.Add(4*time.Minute)); err != nil || created {
		t.Fatalf("idempotent execution replay = (%v, %v), want (false, nil)", created, err)
	}
	if err := dispatchTx.Commit(ctx); err != nil {
		t.Fatalf("commit atomic execution and queue lifecycle admission: %v", err)
	}
	loaded, err := repository.Get(ctx, experimentID, schedule.Fingerprint, execution.ID)
	if err != nil {
		t.Fatalf("integrity-read execution: %v", err)
	}
	if loaded.Fingerprint != execution.Fingerprint || loaded.InputFingerprint != execution.InputFingerprint ||
		loaded.WindowID != execution.WindowID || loaded.SelectionFingerprint != selection.Fingerprint {
		t.Fatalf("loaded execution differs from canonical identity: %+v", loaded)
	}
	runID := "123e4567-e89b-12d3-a456-426614174000"
	runs, err := NewBacktestRunRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	if err := runs.Create(ctx, backtest.BacktestRunManifest{
		SchemaVersion: backtest.BacktestRunManifestSchemaVersion,
		RunID:         runID, Input: testInput, InputFingerprint: execution.InputFingerprint,
		Status: backtest.BacktestRunQueued, CreatedAt: createdAt.Add(4 * time.Minute),
		Warnings: []string{}, MissingData: []backtest.BacktestMissingData{},
	}); err != nil {
		t.Fatalf("persist M13 run required by lifecycle foreign key: %v", err)
	}
	resultFingerprint := strings.Repeat("e", 64)
	evidencePayload, err := json.Marshal(map[string]any{
		"schema_version": 1, "experiment_id": experimentID,
		"schedule_fingerprint": schedule.Fingerprint, "execution_id": execution.ID,
		"window_id": execution.WindowID, "selection_fingerprint": execution.SelectionFingerprint,
		"backtest_run_id": runID, "input_fingerprint": execution.InputFingerprint,
		"result_fingerprint": resultFingerprint,
	})
	if err != nil {
		t.Fatalf("encode evidence manifest: %v", err)
	}
	evidenceRepository, err := NewExperimentWalkForwardWindowTestEvidenceRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	evidenceTx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatalf("begin evidence persistence: %v", err)
	}
	if err := evidenceRepository.StoreInTx(ctx, evidenceTx, WalkForwardWindowTestEvidenceArtifact{
		ExecutionID: execution.ID, ExperimentID: experimentID,
		ScheduleFingerprint: schedule.Fingerprint, WindowID: execution.WindowID,
		SelectionFingerprint: execution.SelectionFingerprint, BacktestRunID: runID,
		InputFingerprint: execution.InputFingerprint, ResultFingerprint: resultFingerprint,
		SchemaVersion: 1, Payload: evidencePayload,
	}, createdAt.Add(5*time.Minute)); err != nil {
		_ = evidenceTx.Rollback(context.Background())
		t.Fatalf("persist immutable evidence manifest: %v", err)
	}
	if err := evidenceTx.Commit(ctx); err != nil {
		t.Fatalf("commit evidence manifest: %v", err)
	}
	loadedEvidence, err := evidenceRepository.Get(ctx, execution.ID)
	if err != nil || loadedEvidence.SHA256 == "" || loadedEvidence.WindowID != execution.WindowID ||
		loadedEvidence.ResultFingerprint != resultFingerprint {
		t.Fatalf("integrity-read evidence manifest = (%+v, %v)", loadedEvidence, err)
	}

	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatalf("begin lifecycle transaction: %v", err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	queued, err := repository.LatestEventInTx(ctx, tx, execution.ID)
	if err != nil || queued.Type != "queued" || queued.AttemptNumber != 0 ||
		!queued.OccurredAt.Equal(createdAt.Add(3*time.Minute)) {
		t.Fatalf("initial queued event = (%+v, %v)", queued, err)
	}
	queuedAt := queued.OccurredAt
	if err := repository.AppendEventInTx(ctx, tx, experimentID, schedule.Fingerprint, execution.ID,
		experiment.WalkForwardWindowTestExecutionEvent{AttemptNumber: 0, Type: "queued", OccurredAt: queuedAt.Add(time.Minute)}); err == nil {
		t.Fatal("duplicate queued lifecycle event was accepted")
	}
	var queuedCount int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM cip.experiment_walk_forward_window_test_execution_events
		WHERE execution_id=$1 AND event_type='queued'`, execution.ID).Scan(&queuedCount); err != nil || queuedCount != 1 {
		t.Fatalf("queued event count = (%d, %v), want (1, nil)", queuedCount, err)
	}
	if err := repository.AppendEventInTx(ctx, tx, experimentID, schedule.Fingerprint, execution.ID,
		experiment.WalkForwardWindowTestExecutionEvent{AttemptNumber: 1, Type: "running", OccurredAt: queuedAt.Add(time.Minute), BacktestRunID: runID}); err != nil {
		t.Fatalf("append running event: %v", err)
	}
	running, err := repository.LatestEventInTx(ctx, tx, execution.ID)
	if err != nil || running.Type != "running" || running.AttemptNumber != 1 || running.BacktestRunID != runID {
		t.Fatalf("latest running event = (%+v, %v)", running, err)
	}
	if err := repository.AppendEventInTx(ctx, tx, experimentID, schedule.Fingerprint, execution.ID,
		experiment.WalkForwardWindowTestExecutionEvent{AttemptNumber: 1, Type: "succeeded", OccurredAt: queuedAt.Add(2 * time.Minute), BacktestRunID: runID, ResultFingerprint: resultFingerprint}); err != nil {
		t.Fatalf("append succeeded event: %v", err)
	}
	if created, err := repository.StoreInTx(ctx, tx, execution, queuedAt.Add(2*time.Minute).UTC()); err != nil || created {
		t.Fatalf("idempotent dispatch identity replay after lifecycle start = (%v, %v), want (false, nil)", created, err)
	}
	afterReplay, err := repository.LatestEventInTx(ctx, tx, execution.ID)
	if err != nil || afterReplay.Type != "succeeded" || afterReplay.BacktestRunID != runID {
		t.Fatalf("dispatch replay changed terminal lifecycle: (%+v, %v)", afterReplay, err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatalf("commit lifecycle events: %v", err)
	}

	verifiedEvents, err := repository.ListEvents(ctx, execution.ID)
	if err != nil || len(verifiedEvents) != 3 || verifiedEvents[1].Type != "running" || verifiedEvents[2].Type != "succeeded" {
		t.Fatalf("integrity-read complete lifecycle history = (%+v, %v)", verifiedEvents, err)
	}

	reconciled, err := ReconcilePersistedWalkForwardSchedule(ctx, pool, experimentID, schedule.Fingerprint)
	if err != nil {
		t.Fatalf("reconcile persisted schedule with successful lifecycle and immutable evidence: %v", err)
	}
	if reconciled.ExecutableCount != 1 || reconciled.Counts[experiment.WalkForwardSucceeded] != 1 ||
		reconciled.Windows[0].State != experiment.WalkForwardSucceeded ||
		reconciled.Windows[0].ResultHash != resultFingerprint {
		t.Fatalf("successful PostgreSQL lifecycle/evidence was not reconciled as succeeded: %+v", reconciled)
	}
	evidenceCorruptionTx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatalf("begin evidence metadata corruption fixture: %v", err)
	}
	if _, err := evidenceCorruptionTx.Exec(ctx, `ALTER TABLE cip.experiment_walk_forward_window_test_evidence
		DISABLE TRIGGER experiment_walk_forward_window_test_evidence_immutable`); err != nil {
		_ = evidenceCorruptionTx.Rollback(context.Background())
		t.Fatalf("disable evidence immutable trigger: %v", err)
	}
	if _, err := evidenceCorruptionTx.Exec(ctx, `UPDATE cip.experiment_walk_forward_window_test_evidence
		SET schema_version=2 WHERE execution_id=$1`, execution.ID); err != nil {
		_ = evidenceCorruptionTx.Rollback(context.Background())
		t.Fatalf("corrupt normalized evidence schema version: %v", err)
	}
	if _, err := evidenceCorruptionTx.Exec(ctx, `ALTER TABLE cip.experiment_walk_forward_window_test_evidence
		ENABLE TRIGGER experiment_walk_forward_window_test_evidence_immutable`); err != nil {
		_ = evidenceCorruptionTx.Rollback(context.Background())
		t.Fatalf("restore evidence immutable trigger: %v", err)
	}
	if err := evidenceCorruptionTx.Commit(ctx); err != nil {
		t.Fatalf("commit evidence metadata corruption fixture: %v", err)
	}
	if _, err := evidenceRepository.Get(ctx, execution.ID); !errors.Is(err, ErrInvalidExperimentRecord) {
		t.Fatalf("corrupted normalized evidence read = %v, want ErrInvalidExperimentRecord", err)
	}

	if _, err := pool.Exec(ctx, `UPDATE cip.experiment_walk_forward_window_test_execution_events
		SET error_code='tampered' WHERE execution_id=$1 AND event_type='running'`, execution.ID); err == nil {
		t.Fatal("append-only lifecycle event ledger accepted UPDATE")
	}
	if _, err := pool.Exec(ctx, `DELETE FROM cip.experiment_walk_forward_window_test_execution_events WHERE execution_id=$1`, execution.ID); err == nil {
		t.Fatal("append-only lifecycle event ledger accepted DELETE")
	}

	// Simulate privileged corruption that preserves row-level SQL constraints
	// but makes the historical transition illegal (queued -> succeeded).
	corruptionTx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatalf("begin lifecycle corruption fixture: %v", err)
	}
	defer func() { _ = corruptionTx.Rollback(context.Background()) }()
	if _, err := corruptionTx.Exec(ctx, `ALTER TABLE cip.experiment_walk_forward_window_test_execution_events
		DISABLE TRIGGER experiment_walk_forward_window_test_execution_events_append_only`); err != nil {
		t.Fatalf("disable lifecycle append-only trigger: %v", err)
	}
	if _, err := corruptionTx.Exec(ctx, `UPDATE cip.experiment_walk_forward_window_test_execution_events
		SET event_type='succeeded', result_fingerprint=$1
		WHERE execution_id=$2 AND event_type='running'`, strings.Repeat("d", 64), execution.ID); err != nil {
		t.Fatalf("corrupt historical lifecycle transition: %v", err)
	}
	if _, err := corruptionTx.Exec(ctx, `ALTER TABLE cip.experiment_walk_forward_window_test_execution_events
		ENABLE TRIGGER experiment_walk_forward_window_test_execution_events_append_only`); err != nil {
		t.Fatalf("restore lifecycle append-only trigger: %v", err)
	}
	if err := corruptionTx.Commit(ctx); err != nil {
		t.Fatalf("commit lifecycle corruption fixture: %v", err)
	}
	readTx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatalf("begin corrupted lifecycle read: %v", err)
	}
	defer func() { _ = readTx.Rollback(context.Background()) }()
	if _, err := repository.LatestEventInTx(ctx, readTx, execution.ID); !errors.Is(err, ErrInvalidExperimentRecord) {
		t.Fatalf("corrupted lifecycle chain read = %v, want ErrInvalidExperimentRecord", err)
	}
}
