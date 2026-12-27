package experiment

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	domainBacktest "github.com/Fatih918/crypto-tools/internal/backtest"
	domainExperiment "github.com/Fatih918/crypto-tools/internal/experiment"
	"github.com/Fatih918/crypto-tools/internal/jobs"
	"github.com/Fatih918/crypto-tools/internal/platform/database"
	"github.com/Fatih918/crypto-tools/internal/workersupervisor"
	"github.com/jackc/pgx/v5/pgxpool"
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

func TestWalkForwardSelectionSupervisorPostgresRejectsFutureWindowM13RunReference(t *testing.T) {
	runWalkForwardSelectionSupervisorPostgresAcceptance(t, "future-m13-evidence")
}

func runWalkForwardSelectionSupervisorPostgresAcceptance(t *testing.T, scenario string) {
	t.Helper()
	if scenario != "cross-window" && scenario != "future-window" && scenario != "test-evidence" && scenario != "future-m13-evidence" {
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
			PurgeDuration:   time.Hour,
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
		ID:                   "walk-forward-supervisor-acceptance",
		Version:              1,
		PrimaryMetric:        domainExperiment.SelectionMetricTotalReturnPercent,
		Direction:            domainExperiment.SelectionMaximize,
		MinTrainSamples:      1,
		MinValidationSamples: 1,
	}
	trial := plan.Trials[0]
	executionFingerprint := testStartExecutionAssumptionsFingerprint(t, plan.BaseInput)
	train := createTestStartSelectionEvidence(
		t, ctx, pool, experimentID, plan, schedule.Windows[0].LeakageSafeSplit,
		trial, domainExperiment.PartitionTrain, executionFingerprint, "a",
	)
	validation := createTestStartSelectionEvidence(
		t, ctx, pool, experimentID, plan, schedule.Windows[0].LeakageSafeSplit,
		trial, domainExperiment.PartitionValidation, executionFingerprint, "b",
	)
	candidates := []domainExperiment.TrialSelectionEvidence{{
		TrialID: trial.ID, Ordinal: trial.Ordinal,
		ParameterFingerprint: trial.ParameterFingerprint,
		Status:               domainExperiment.TrialSucceeded,
		Train:                &train, Validation: &validation,
	}}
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
	wantErrFragment := ""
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

	case "future-window", "future-m13-evidence":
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
		if scenario == "future-window" {
			requestedScheduleFingerprint = futureSchedule.Fingerprint
			requestedWindowID = futureSchedule.Windows[1].ID
			wantErr = database.ErrWalkForwardWindowSelectionNotFound
			break
		}

		futureInput := input
		futureInput.Dataset.ID = input.Dataset.ID + "-future-window"
		futureInput.Range = futureSchedule.Windows[1].Range
		futurePlan, planErr := domainExperiment.BuildPlan(trialStartTestDefinition(), futureInput, []domainExperiment.ParameterGridDimension{
			{Name: "window", Values: []json.RawMessage{json.RawMessage("3")}},
			{Name: "threshold", Values: []json.RawMessage{json.RawMessage("1.0")}},
		}, 100, domainExperiment.DefaultResourceLimits())
		if planErr != nil {
			t.Fatalf("build future-window M13 plan: %v", planErr)
		}
		futureTrain := createTestStartSelectionEvidence(
			t, ctx, pool, experimentID, futurePlan, futureSchedule.Windows[1].LeakageSafeSplit,
			futurePlan.Trials[0], domainExperiment.PartitionTrain,
			testStartExecutionAssumptionsFingerprint(t, futurePlan.BaseInput), "a",
		)
		artifact.SelectionArtifact.Candidates[0].Train.RunID = futureTrain.RunID
		if err := rehashWalkForwardWindowSelection(&artifact); err != nil {
			t.Fatalf("rehash future-window evidence corruption: %v", err)
		}
		if err := overwriteWalkForwardWindowSelectionPayload(ctx, pool, experimentID, schedule.Fingerprint, schedule.Windows[0].ID, artifact); err != nil {
			t.Fatalf("persist future-window M13 evidence substitution: %v", err)
		}
		wantErr = database.ErrInvalidExperimentRecord
		wantErrFragment = "M13 run"

	case "test-evidence":
		artifact.SelectionArtifact.Candidates[0].Train.Partition = domainExperiment.PartitionTest
		if err := rehashWalkForwardWindowSelection(&artifact); err != nil {
			t.Fatalf("rehash test-partition evidence corruption: %v", err)
		}
		if err := overwriteWalkForwardWindowSelectionPayload(ctx, pool, experimentID, schedule.Fingerprint, schedule.Windows[0].ID, artifact); err != nil {
			t.Fatalf("persist test-partition evidence corruption: %v", err)
		}
		wantErr = database.ErrInvalidExperimentRecord
		wantErrFragment = "malformed train evidence reference"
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
			"experiment_id":        experimentID,
			"schedule_fingerprint": requestedScheduleFingerprint,
			"window_id":            requestedWindowID,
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
	if wantErrFragment != "" && !strings.Contains(runErr.Error(), wantErrFragment) {
		t.Fatalf("preflight rejection = %v, want evidence failure containing %q", runErr, wantErrFragment)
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

// overwriteWalkForwardWindowSelectionPayload simulates privileged storage
// corruption while restoring the append-only trigger before commit.
func overwriteWalkForwardWindowSelectionPayload(
	ctx context.Context,
	pool *pgxpool.Pool,
	experimentID, scheduleFingerprint, windowID string,
	artifact domainExperiment.WalkForwardWindowSelection,
) error {
	encoded, err := json.Marshal(artifact)
	if err != nil {
		return fmt.Errorf("marshal corrupted walk-forward selection: %w", err)
	}
	tx, err := pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin privileged artifact mutation: %w", err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	if _, err := tx.Exec(ctx, `ALTER TABLE cip.experiment_walk_forward_window_selections
		DISABLE TRIGGER experiment_walk_forward_window_selections_immutable`); err != nil {
		return fmt.Errorf("disable immutable selection trigger: %w", err)
	}
	if _, err := tx.Exec(ctx, `UPDATE cip.experiment_walk_forward_window_selections
		SET selection_fingerprint=$1, artifact_payload=$2::jsonb
		WHERE experiment_id=$3 AND schedule_fingerprint=$4 AND window_id=$5`,
		artifact.Fingerprint, string(encoded), experimentID, scheduleFingerprint, windowID); err != nil {
		return fmt.Errorf("write corrupted selection payload: %w", err)
	}
	if _, err := tx.Exec(ctx, `ALTER TABLE cip.experiment_walk_forward_window_selections
		ENABLE TRIGGER experiment_walk_forward_window_selections_immutable`); err != nil {
		return fmt.Errorf("restore immutable selection trigger: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit corrupted selection payload: %w", err)
	}
	return nil
}

func rehashWalkForwardWindowSelection(artifact *domainExperiment.WalkForwardWindowSelection) error {
	selection := artifact.SelectionArtifact
	selectionPayload := struct {
		SchemaVersion           int                                            `json:"schema_version"`
		PlanFingerprint         string                                         `json:"plan_fingerprint"`
		DatasetFingerprint      string                                         `json:"dataset_fingerprint"`
		SourceSplitFingerprint  string                                         `json:"source_split_fingerprint"`
		LeakageSafeSplit        domainExperiment.LeakageSafeSplit              `json:"leakage_safe_split"`
		Policy                  domainExperiment.SelectionPolicy               `json:"policy"`
		PolicyFingerprint       string                                         `json:"policy_fingerprint"`
		CandidateSetFingerprint string                                         `json:"candidate_set_fingerprint"`
		Candidates              []domainExperiment.SelectionCandidateReference `json:"candidates"`
		SelectionFingerprint    string                                         `json:"selection_fingerprint"`
	}{
		selection.SchemaVersion, selection.PlanFingerprint, selection.DatasetFingerprint,
		selection.SourceSplitFingerprint, selection.LeakageSafeSplit, selection.Policy,
		selection.PolicyFingerprint, selection.CandidateSetFingerprint,
		selection.Candidates, selection.Selection.Fingerprint,
	}
	encoded, err := json.Marshal(selectionPayload)
	if err != nil {
		return err
	}
	sum := sha256.Sum256(encoded)
	artifact.SelectionArtifact.Fingerprint = hex.EncodeToString(sum[:])

	windowPayload := struct {
		SchemaVersion               int                                  `json:"schema_version"`
		ScheduleFingerprint         string                               `json:"schedule_fingerprint"`
		WindowID                    string                               `json:"window_id"`
		WindowIndex                 int                                  `json:"window_index"`
		WindowRange                 domainBacktest.EvaluationRange       `json:"window_range"`
		SourceSplitFingerprint      string                               `json:"source_split_fingerprint"`
		LeakageSafeSplitFingerprint string                               `json:"leakage_safe_split_fingerprint"`
		Identity                    domainExperiment.WalkForwardIdentity `json:"identity"`
		PlanFingerprint             string                               `json:"plan_fingerprint"`
		WindowPlanFingerprint       string                               `json:"window_plan_fingerprint"`
		Selection                   domainExperiment.SelectionResult     `json:"selection"`
		SelectionArtifact           domainExperiment.SelectionArtifact   `json:"selection_artifact"`
	}{
		artifact.SchemaVersion, artifact.ScheduleFingerprint, artifact.WindowID,
		artifact.WindowIndex, artifact.WindowRange, artifact.SourceSplitFingerprint,
		artifact.LeakageSafeSplitFingerprint, artifact.Identity, artifact.PlanFingerprint,
		artifact.WindowPlanFingerprint, artifact.Selection, artifact.SelectionArtifact,
	}
	encoded, err = json.Marshal(windowPayload)
	if err != nil {
		return err
	}
	sum = sha256.Sum256(encoded)
	artifact.Fingerprint = hex.EncodeToString(sum[:])
	return nil
}
