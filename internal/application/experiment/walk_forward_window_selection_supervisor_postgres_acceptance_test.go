package experiment

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	domainExperiment "github.com/Fatih918/crypto-tools/internal/experiment"
	"github.com/Fatih918/crypto-tools/internal/jobs"
	"github.com/Fatih918/crypto-tools/internal/platform/database"
	"github.com/Fatih918/crypto-tools/internal/workersupervisor"
)

func TestWalkForwardSelectionSupervisorPostgresRejectsCrossScheduleWindow(t *testing.T) {
	runWalkForwardSelectionSupervisorPostgresAcceptance(t, "cross-window")
}

func TestWalkForwardSelectionSupervisorPostgresRejectsUnselectedFutureWindow(t *testing.T) {
	runWalkForwardSelectionSupervisorPostgresAcceptance(t, "future-window")
}

func TestWalkForwardSelectionSupervisorPostgresRejectsPersistedTestPartitionEvidence(t *testing.T) {
	runWalkForwardSelectionSupervisorPostgresAcceptance(t, "test-evidence")
}

func runWalkForwardSelectionSupervisorPostgresAcceptance(t *testing.T, scenario string) {
	t.Helper()
	if scenario != "cross-window" && scenario != "future-window" && scenario != "test-evidence" {
		t.Fatalf("unsupported walk-forward supervisor acceptance scenario %q", scenario)
	}

	pool := openExperimentSubmissionDatabase(t)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	experimentID := submissionUUID(t)
	input := trialStartTestInput()
	input.Dataset.ID = "m14-walk-forward-supervisor-" + experimentID
	plan, err := domainExperiment.BuildPlan(trialStartTestDefinition(), input, []domainExperiment.ParameterGridDimension{
		{Name: "window", Values: []json.RawMessage{json.RawMessage("3")}},
		{Name: "threshold", Values: []json.RawMessage{json.RawMessage("1.0")}},
	}, 100, domainExperiment.DefaultResourceLimits())
	if err != nil {
		t.Fatalf("build immutable experiment plan: %v", err)
	}

	now := time.Now().UTC().Truncate(time.Microsecond)
	plans, err := database.NewExperimentRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	if err := plans.Create(ctx, experimentID, plan, now); err != nil {
		t.Fatalf("persist immutable experiment plan: %v", err)
	}

	identity := domainExperiment.WalkForwardIdentity{
		DatasetFingerprint:       plan.DatasetFingerprint,
		StrategyFingerprint:      strings.Repeat("b", 64),
		EngineVersion:            plan.BaseInput.EngineVersion,
		MetricVersion:            "cip-metrics-v1",
		ExecutionCostFingerprint: strings.Repeat("c", 64),
	}
	windowDuration := plan.BaseInput.Range.End.Sub(plan.BaseInput.Range.Start)
	spec := domainExperiment.WalkForwardSpec{
		Mode:           domainExperiment.WalkForwardRolling,
		WindowDuration: windowDuration,
		StepDuration:   windowDuration,
		Ratios:         domainExperiment.DefaultSplitRatios(),
		PurgeEmbargo: domainExperiment.PurgeEmbargoPolicy{
			PurgeDuration:  time.Hour,
			EmbargoDuration: time.Hour,
		},
	}
	schedule, err := domainExperiment.BuildWalkForwardSchedule(identity, plan.BaseInput.Range, plan.BaseInput.Scopes, spec)
	if err != nil {
		t.Fatalf("build canonical walk-forward schedule: %v", err)
	}
	if len(schedule.Windows) != 1 {
		t.Fatalf("base schedule windows = %d, want 1", len(schedule.Windows))
	}

	schedules, err := database.NewExperimentWalkForwardScheduleRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	if created, err := schedules.Store(ctx, experimentID, schedule, now.Add(time.Minute)); err != nil || !created {
		t.Fatalf("persist base schedule = (%v, %v), want (true, nil)", created, err)
	}

	policy := domainExperiment.SelectionPolicy{
		ID:             "walk-forward-supervisor-acceptance",
		Version:         1,
		PrimaryMetric:   domainExperiment.SelectionMetricTotalReturnPercent,
		Direction:       domainExperiment.SelectionMaximize,
		MinTrainSamples: 1,
		MinValidationSamples: 1,
	}
	candidates := make([]domainExperiment.TrialSelectionEvidence, 0, plan.TrialCount)
	for _, trial := range plan.Trials {
		candidates = append(candidates, domainExperiment.TrialSelectionEvidence{
			TrialID: trial.ID, Ordinal: trial.Ordinal,
			ParameterFingerprint: trial.ParameterFingerprint,
			Status: domainExperiment.TrialFailed,
			FailureReason: "acceptance fixture intentionally has no eligible M13 evidence",
		})
	}
	artifact, err := domainExperiment.BuildWalkForwardWindowSelection(
		schedule, schedule.Windows[0].ID, plan, policy, candidates,
	)
	if err != nil {
		t.Fatalf("build immutable window selection: %v", err)
	}
	selections, err := database.NewExperimentWalkForwardWindowSelectionRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	if created, err := selections.Store(ctx, experimentID, schedule.Fingerprint, artifact, now.Add(2*time.Minute)); err != nil || !created {
		t.Fatalf("persist canonical window selection = (%v, %v), want (true, nil)", created, err)
	}

	requestedScheduleFingerprint := schedule.Fingerprint
	requestedWindowID := schedule.Windows[0].ID
	var wantErr error
	switch scenario {
	case "cross-window":
		foreignIdentity := identity
		foreignIdentity.StrategyFingerprint = strings.Repeat("d", 64)
		foreignSchedule, buildErr := domainExperiment.BuildWalkForwardSchedule(
			foreignIdentity, plan.BaseInput.Range, plan.BaseInput.Scopes, spec,
		)
		if buildErr != nil {
			t.Fatalf("build foreign schedule: %v", buildErr)
		}
		if foreignSchedule.Windows[0].ID == schedule.Windows[0].ID {
			t.Fatal("foreign schedule unexpectedly reused canonical window identity")
		}
		if created, storeErr := schedules.Store(ctx, experimentID, foreignSchedule, now.Add(3*time.Minute)); storeErr != nil || !created {
			t.Fatalf("persist foreign schedule = (%v, %v), want (true, nil)", created, storeErr)
		}
		requestedWindowID = foreignSchedule.Windows[0].ID
		wantErr = database.ErrWalkForwardWindowSelectionNotFound

	case "future-window":
		futureRange := plan.BaseInput.Range
		futureRange.End = futureRange.End.Add(windowDuration)
		futureSchedule, buildErr := domainExperiment.BuildWalkForwardSchedule(
			identity, futureRange, plan.BaseInput.Scopes, spec,
		)
		if buildErr != nil {
			t.Fatalf("build schedule with future window: %v", buildErr)
		}
		if len(futureSchedule.Windows) != 2 {
			t.Fatalf("future schedule windows = %d, want 2", len(futureSchedule.Windows))
		}
		if created, storeErr := schedules.Store(ctx, experimentID, futureSchedule, now.Add(3*time.Minute)); storeErr != nil || !created {
			t.Fatalf("persist future schedule = (%v, %v), want (true, nil)", created, storeErr)
		}
		requestedScheduleFingerprint = futureSchedule.Fingerprint
		requestedWindowID = futureSchedule.Windows[1].ID
		wantErr = database.ErrWalkForwardWindowSelectionNotFound

	case "test-evidence":
		var payload map[string]any
		encoded, marshalErr := json.Marshal(artifact)
		if marshalErr != nil {
			t.Fatalf("encode valid window selection fixture: %v", marshalErr)
		}
		if err := json.Unmarshal(encoded, &payload); err != nil {
			t.Fatalf("decode valid window selection fixture: %v", err)
		}
		selectionArtifact, ok := payload["selection_artifact"].(map[string]any)
		if !ok {
			t.Fatal("window selection payload has no embedded selection artifact")
		}
		candidateRefs, ok := selectionArtifact["candidates"].([]any)
		if !ok || len(candidateRefs) == 0 {
			t.Fatal("window selection payload has no candidate references")
		}
		candidateRef, ok := candidateRefs[0].(map[string]any)
		if !ok {
			t.Fatal("window selection candidate reference has an unexpected shape")
		}
		candidateRef["train"] = map[string]any{
			"partition": string(domainExperiment.PartitionTest),
			"run_id": "out-of-band-test-partition-run",
			"result_fingerprint": strings.Repeat("a", 64),
			"input_fingerprint": strings.Repeat("b", 64),
			"sample_validation_fingerprint": strings.Repeat("c", 64),
			"accepted_samples": 1,
			"rejected_samples": 0,
		}
		corruptedPayload, marshalErr := json.Marshal(payload)
		if marshalErr != nil {
			t.Fatalf("encode corrupted test-evidence fixture: %v", marshalErr)
		}
		tx, beginErr := pool.Begin(ctx)
		if beginErr != nil {
			t.Fatalf("begin privileged test-evidence corruption: %v", beginErr)
		}
		defer func() { _ = tx.Rollback(context.Background()) }()
		if _, err := tx.Exec(ctx, `ALTER TABLE cip.experiment_walk_forward_window_selections
			DISABLE TRIGGER experiment_walk_forward_window_selections_immutable`); err != nil {
			t.Fatalf("temporarily disable immutable selection trigger: %v", err)
		}
		if _, err := tx.Exec(ctx, `UPDATE cip.experiment_walk_forward_window_selections
			SET artifact_payload=$1::jsonb
			WHERE experiment_id=$2 AND schedule_fingerprint=$3 AND window_id=$4`,
			string(corruptedPayload), experimentID, schedule.Fingerprint, requestedWindowID); err != nil {
			t.Fatalf("inject persisted test-partition evidence: %v", err)
		}
		if _, err := tx.Exec(ctx, `ALTER TABLE cip.experiment_walk_forward_window_selections
			ENABLE TRIGGER experiment_walk_forward_window_selections_immutable`); err != nil {
			t.Fatalf("restore immutable selection trigger: %v", err)
		}
		if err := tx.Commit(ctx); err != nil {
			t.Fatalf("commit privileged test-evidence corruption: %v", err)
		}
		wantErr = database.ErrInvalidExperimentRecord
	}

	preflight, err := NewWalkForwardWindowSelectionPreflight(selections)
	if err != nil {
		t.Fatal(err)
	}
	queue, err := jobs.NewRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	workerID := "walk-forward-postgres-preflight-" + scenario
	jobType := walkForwardSelectionPreflightJobType + "." + strings.ReplaceAll(experimentID, "-", "")
	job, err := queue.Enqueue(ctx, jobs.EnqueueRequest{
		JobType:       jobType,
		SchemaVersion: "cip.experiment.walk_forward.selection_preflight.v1",
		Payload: map[string]any{
			"experiment_id": experimentID,
			"schedule_fingerprint": requestedScheduleFingerprint,
			"window_id": requestedWindowID,
		},
		CorrelationID:  experimentID,
		IdempotencyKey: fmt.Sprintf("walk-forward-preflight:%s:%s", scenario, experimentID),
		Priority:       32767,
		MaxAttempts:    3,
		AvailableAt:    now.Add(-time.Minute),
	})
	if err != nil {
		t.Fatalf("enqueue PostgreSQL-backed walk-forward preflight job: %v", err)
	}

	handler := &walkForwardSelectionSupervisorHandler{preflight: preflight}
	supervisor, err := workersupervisor.New(queue, walkForwardSelectionSupervisorUnusedExecutor{}, workersupervisor.Config{
		WorkerID:          workerID,
		LeaseDuration:     6 * time.Second,
		HeartbeatInterval: time.Second,
		PollInterval:      10 * time.Millisecond,
		ManagedHandlers: map[string]workersupervisor.ManagedJobHandler{
			jobType: handler,
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	runErr := supervisor.Run(ctx)
	if runErr == nil {
		t.Fatal("supervisor accepted invalid walk-forward selection evidence")
	}
	if !errors.Is(runErr, wantErr) {
		t.Fatalf("supervisor error = %v, want %v", runErr, wantErr)
	}
	if scenario == "test-evidence" && !strings.Contains(runErr.Error(), "unsuccessful candidate") {
		t.Fatalf("test-partition evidence rejection did not identify invalid candidate evidence: %v", runErr)
	}

	if handler.executeCalls != 0 || handler.successCalls != 0 ||
		handler.failureCalls != 0 || handler.cancellationCalls != 0 {
		t.Fatalf("preflight rejection reached resolver/executor or lifecycle finalizer: %+v", handler)
	}
	persistedJob, err := queue.Get(ctx, job.ID)
	if err != nil {
		t.Fatalf("read durable queue state after preflight rejection: %v", err)
	}
	if persistedJob.Status != "running" || persistedJob.Attempts != 1 ||
		persistedJob.LeaseOwner != workerID || persistedJob.LeaseExpiresAt == nil ||
		persistedJob.CompletedAt != nil || persistedJob.Error != nil || persistedJob.Result != nil {
		t.Fatalf("preflight rejection changed durable queue lifecycle unexpectedly: %+v", persistedJob)
	}

	var evidenceRows int
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM cip.experiment_walk_forward_window_selections
		WHERE experiment_id=$1 AND schedule_fingerprint=$2`, experimentID, schedule.Fingerprint).Scan(&evidenceRows); err != nil {
		t.Fatalf("count immutable window-selection evidence after rejection: %v", err)
	}
	if evidenceRows != 1 {
		t.Fatalf("persisted base window-selection evidence rows = %d, want 1", evidenceRows)
	}
}
