package experiment

import (
	"context"
	"encoding/json"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	appBacktest "github.com/Fatih918/crypto-tools/internal/application/backtest"
	domainBacktest "github.com/Fatih918/crypto-tools/internal/backtest"
	domainExperiment "github.com/Fatih918/crypto-tools/internal/experiment"
	"github.com/Fatih918/crypto-tools/internal/jobs"
	"github.com/Fatih918/crypto-tools/internal/platform/database"
	"github.com/Fatih918/crypto-tools/internal/workerprotocol"
	"github.com/Fatih918/crypto-tools/internal/workersupervisor"
)

type partitionAcceptanceExecutor struct{ calls atomic.Int64 }

func (e *partitionAcceptanceExecutor) Identity() domainBacktest.StrategyIdentity {
	return domainBacktest.StrategyIdentity{ID: "cip.test.trial-start", Version: 1}
}
func (e *partitionAcceptanceExecutor) Execute(ctx context.Context, _ appBacktest.StrategyExecutionInput) ([]domainBacktest.PortfolioSignal, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	e.calls.Add(1)
	return []domainBacktest.PortfolioSignal{}, nil
}

type partitionAcceptanceUnusedExecutor struct{}

func (partitionAcceptanceUnusedExecutor) Execute(context.Context, workerprotocol.JobEnvelope) (workerprotocol.JobResult, error) {
	return workerprotocol.JobResult{}, fmt.Errorf("partition acceptance job reached generic executor")
}

func TestPartitionPostgresWorkerAcceptanceExecutesOnlyTrainAndValidation(t *testing.T) {
	pool := openExperimentSubmissionDatabase(t)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	experimentID := submissionUUID(t)
	providerID, scope, evaluationRange, candles := insertExperimentAcceptanceFixture(t, ctx, pool)
	snapshot, err := appBacktest.BuildDatasetSnapshot(providerID, []domainBacktest.InstrumentScope{scope}, evaluationRange, candles)
	if err != nil {
		t.Fatalf("build immutable dataset snapshot: %v", err)
	}

	input := trialStartTestInput()
	input.Dataset.ID = "m14-partition-acceptance-" + experimentID
	input.Dataset.ProviderID = providerID
	input.Dataset.Fingerprint = snapshot.Fingerprint
	input.Scopes = []domainBacktest.InstrumentScope{scope}
	input.Range = evaluationRange
	plan, err := domainExperiment.BuildPlan(trialStartTestDefinition(), input, []domainExperiment.ParameterGridDimension{
		{Name: "window", Values: []json.RawMessage{json.RawMessage("3")}},
		{Name: "threshold", Values: []json.RawMessage{json.RawMessage("1.0")}},
	}, int64(len(candles)), domainExperiment.DefaultResourceLimits())
	if err != nil {
		t.Fatalf("build bounded partition plan: %v", err)
	}

	createdAt := time.Now().UTC().Add(-time.Minute).Truncate(time.Microsecond)
	submitter, err := NewSubmissionService(pool, jobs.DefaultMaxPendingJobs)
	if err != nil {
		t.Fatalf("create experiment submitter: %v", err)
	}
	submission, err := submitter.Submit(ctx, SubmissionRequest{
		ExperimentID: experimentID, IdempotencyKey: "m14-partition-acceptance-" + experimentID,
		Plan: plan, CreatedAt: createdAt, MaxAttempts: 2, Priority: 32767,
	})
	if err != nil {
		t.Fatalf("persist immutable experiment plan: %v", err)
	}
	if len(submission.TrialJobs) != 1 {
		t.Fatalf("submitted %d trial jobs, want one", len(submission.TrialJobs))
	}

	queue, err := jobs.NewRepository(pool)
	if err != nil {
		t.Fatalf("create queue repository: %v", err)
	}
	if err := queue.Cancel(ctx, submission.TrialJobs[0].ID); err != nil {
		t.Fatalf("cancel parent trial job; partition worker must own only partition jobs: %v", err)
	}
	cancelUnrelatedQueuedExperimentJobs(t, ctx, pool, queue, experimentID)

	chronological, err := domainExperiment.BuildChronologicalSplit(
		snapshot.Fingerprint, evaluationRange, []domainBacktest.InstrumentScope{scope}, domainExperiment.DefaultSplitRatios(),
	)
	if err != nil {
		t.Fatalf("build chronological split: %v", err)
	}
	split, err := domainExperiment.ApplyPurgeEmbargo(chronological, domainExperiment.PurgeEmbargoPolicy{
		PurgeDuration: time.Hour, EmbargoDuration: time.Hour,
	})
	if err != nil {
		t.Fatalf("apply purge/embargo: %v", err)
	}

	dispatcher, err := NewPartitionDispatchService(pool, jobs.DefaultMaxPendingJobs)
	if err != nil {
		t.Fatalf("create partition dispatcher: %v", err)
	}
	dispatch, err := dispatcher.DispatchAll(ctx, PartitionDispatchRequest{
		ExperimentID: experimentID, Split: split, CreatedAt: createdAt,
		Priority: 32767, MaxAttempts: 2,
	})
	if err != nil {
		t.Fatalf("atomically admit train/validation jobs: %v", err)
	}
	if dispatch.Created != 2 || len(dispatch.Executions) != 2 || len(dispatch.Jobs) != 2 {
		t.Fatalf("partition dispatch created=%d executions=%d jobs=%d; want 2 each", dispatch.Created, len(dispatch.Executions), len(dispatch.Jobs))
	}
	for _, execution := range dispatch.Executions {
		if execution.Partition != domainExperiment.PartitionTrain && execution.Partition != domainExperiment.PartitionValidation {
			t.Fatalf("dispatch created forbidden partition %q", execution.Partition)
		}
	}
	replayed, err := dispatcher.DispatchAll(ctx, PartitionDispatchRequest{
		ExperimentID: experimentID, Split: split, CreatedAt: createdAt,
		Priority: 32767, MaxAttempts: 2,
	})
	if err != nil {
		t.Fatalf("idempotently replay partition admission: %v", err)
	}
	if replayed.Created != 0 || len(replayed.Jobs) != 2 {
		t.Fatalf("idempotent replay created=%d jobs=%d; want 0 new identities and 2 existing jobs", replayed.Created, len(replayed.Jobs))
	}
	for i := range dispatch.Jobs {
		if dispatch.Jobs[i].ID != replayed.Jobs[i].ID {
			t.Fatalf("idempotent replay changed job %d identity", i)
		}
	}

	runs, err := database.NewBacktestRunRepository(pool)
	if err != nil {
		t.Fatalf("create M13 run repository: %v", err)
	}
	resolver, err := appBacktest.NewPostgresDatasetResolverWithConfig(pool, appBacktest.PostgresDatasetResolverConfig{MaxCandles: 50000})
	if err != nil {
		t.Fatalf("create PostgreSQL dataset resolver: %v", err)
	}
	strategies := appBacktest.NewStrategyExecutorRegistry()
	synthetic := &partitionAcceptanceExecutor{}
	if err := strategies.Register(synthetic); err != nil {
		t.Fatalf("register test-only strategy: %v", err)
	}
	pipeline, err := appBacktest.NewExecutionPipeline(runs, resolver, strategies)
	if err != nil {
		t.Fatalf("create real M13 execution pipeline: %v", err)
	}
	handler, err := NewPostgresManagedPartitionHandler(pool, pipeline)
	if err != nil {
		t.Fatalf("create PostgreSQL partition handler: %v", err)
	}

	supervisor, err := workersupervisor.New(queue, partitionAcceptanceUnusedExecutor{}, workersupervisor.Config{
		WorkerID: "m14-partition-postgres-acceptance", LeaseDuration: 6 * time.Second,
		HeartbeatInterval: time.Second, PollInterval: 10 * time.Millisecond, RetryDelay: 20 * time.Millisecond,
		ManagedHandlers: map[string]workersupervisor.ManagedJobHandler{PartitionExecuteJobType: handler},
	})
	if err != nil {
		t.Fatalf("create real worker supervisor: %v", err)
	}
	workerCtx, stopWorker := context.WithCancel(ctx)
	workerDone := make(chan error, 1)
	go func() { workerDone <- supervisor.Run(workerCtx) }()

	terminal := make(map[string]jobs.Job, len(dispatch.Jobs))
	deadline := time.Now().Add(60 * time.Second)
	for time.Now().Before(deadline) && len(terminal) != len(dispatch.Jobs) {
		for _, submitted := range dispatch.Jobs {
			if _, done := terminal[submitted.ID]; done {
				continue
			}
			current, getErr := queue.Get(ctx, submitted.ID)
			if getErr == nil && (current.Status == "succeeded" || current.Status == "failed" || current.Status == "cancelled") {
				terminal[submitted.ID] = current
			}
		}
		if len(terminal) == len(dispatch.Jobs) {
			break
		}
		select {
		case workerErr := <-workerDone:
			stopWorker()
			t.Fatalf("worker stopped before both partitions finalized: %v", workerErr)
		case <-time.After(25 * time.Millisecond):
		case <-ctx.Done():
			stopWorker()
			t.Fatalf("timed out waiting for partition jobs: %v", ctx.Err())
		}
	}
	stopWorker()
	select {
	case workerErr := <-workerDone:
		if workerErr != nil {
			t.Fatalf("worker shutdown: %v", workerErr)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("partition worker did not stop after cancellation")
	}
	if len(terminal) != 2 {
		t.Fatalf("only %d of 2 partition jobs reached terminal state", len(terminal))
	}
	for _, job := range terminal {
		if job.Status != "succeeded" || job.Attempts != 1 {
			t.Fatalf("partition job did not succeed on first attempt: %+v", job)
		}
		if job.Result["status"] != "succeeded" {
			t.Fatalf("partition queue result missing success state: %#v", job.Result)
		}
	}
	if got := synthetic.calls.Load(); got != 2 {
		t.Fatalf("M13 strategy executor called %d times, want 2", got)
	}

	var pendingEvidence int
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM cip.experiment_partition_evidence_assembly_outbox
		WHERE experiment_id=$1 AND status='pending'`, experimentID).Scan(&pendingEvidence); err != nil {
		t.Fatalf("count durable evidence assembly outbox tasks: %v", err)
	}
	if pendingEvidence != 2 {
		t.Fatalf("pending evidence assembly tasks = %d, want one for each successful train/validation partition", pendingEvidence)
	}

	rows, err := pool.Query(ctx, `
		SELECT execution.partition_name, latest.event_type, COALESCE(latest.backtest_run_id,'')
		FROM cip.experiment_partition_executions execution
		JOIN LATERAL (
			SELECT event_type, backtest_run_id
			FROM cip.experiment_partition_execution_events
			WHERE partition_execution_id=execution.partition_execution_id
			ORDER BY event_id DESC LIMIT 1
		) latest ON TRUE
		WHERE execution.experiment_id=$1
		ORDER BY execution.partition_name
	`, experimentID)
	if err != nil {
		t.Fatalf("query persisted partition lifecycle: %v", err)
	}
	defer rows.Close()
	seen := map[string]string{}
	for rows.Next() {
		var partition, eventType, runID string
		if err := rows.Scan(&partition, &eventType, &runID); err != nil {
			t.Fatalf("scan partition lifecycle: %v", err)
		}
		if eventType != "succeeded" || runID == "" {
			t.Fatalf("partition %s lifecycle=%s run=%q", partition, eventType, runID)
		}
		seen[partition] = runID
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("iterate partition lifecycle: %v", err)
	}
	if len(seen) != 2 || seen["train"] == "" || seen["validation"] == "" || seen["test"] != "" {
		t.Fatalf("persisted executable partitions = %#v; want train and validation only", seen)
	}
	for partition, runID := range seen {
		manifest, err := runs.Get(ctx, runID)
		if err != nil {
			t.Fatalf("read %s M13 run: %v", partition, err)
		}
		var expected domainBacktest.EvaluationRange
		switch partition {
		case "train":
			expected = split.Partitions[0].UsableRange
		case "validation":
			expected = split.Partitions[1].UsableRange
		default:
			t.Fatalf("unexpected persisted partition %q", partition)
		}
		if manifest.Input.Range != expected {
			t.Fatalf("%s M13 range = %+v, want leakage-safe usable range %+v", partition, manifest.Input.Range, expected)
		}
		if manifest.Status != domainBacktest.BacktestRunSucceeded || manifest.Input.Dataset.Fingerprint != snapshot.Fingerprint {
			t.Fatalf("%s M13 run lost successful state or dataset identity: %+v", partition, manifest)
		}
	}
}
