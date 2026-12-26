package experiment

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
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
	"github.com/jackc/pgx/v5/pgxpool"
)

type concurrentEvidenceStore struct {
	inner   partitionEvidenceStore
	calls   atomic.Int64
	ready   chan struct{}
	release chan struct{}
}

func (s *concurrentEvidenceStore) Store(
	ctx context.Context,
	experimentID, executionID string,
	createdAt time.Time,
) (domainExperiment.PartitionSampleEvidence, bool, error) {
	call := s.calls.Add(1)
	s.ready <- struct{}{}
	select {
	case <-s.release:
	case <-ctx.Done():
		return domainExperiment.PartitionSampleEvidence{}, false, ctx.Err()
	}
	if call == 1 {
		return domainExperiment.PartitionSampleEvidence{}, false, errors.New("injected transient evidence persistence failure")
	}
	return s.inner.Store(ctx, experimentID, executionID, createdAt)
}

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
	// Simulate one worker crash after claim. Two processors must claim distinct
	// rows: one expired lease and one ordinary pending task.
	var expiredExecutionID string
	if err := pool.QueryRow(ctx, `SELECT partition_execution_id
		FROM cip.experiment_partition_evidence_assembly_outbox
		WHERE experiment_id=$1
		ORDER BY partition_execution_id
		LIMIT 1`, experimentID).Scan(&expiredExecutionID); err != nil {
		t.Fatalf("select evidence task for lease recovery: %v", err)
	}
	if _, err := pool.Exec(ctx, `UPDATE cip.experiment_partition_evidence_assembly_outbox
		SET status='processing', attempts=1, locked_at=NOW()-INTERVAL '11 minutes',
		    claim_token=gen_random_uuid()::text, available_at=NOW()-INTERVAL '1 second'
		WHERE experiment_id=$1 AND partition_execution_id=$2`, experimentID, expiredExecutionID); err != nil {
		t.Fatalf("create expired evidence claim: %v", err)
	}

	evidenceRepository, err := database.NewExperimentPartitionSampleEvidenceRepository(pool)
	if err != nil {
		t.Fatalf("create evidence repository: %v", err)
	}
	blockingStore := &concurrentEvidenceStore{
		inner:   evidenceRepository,
		ready:   make(chan struct{}, 2),
		release: make(chan struct{}),
	}
	processorA, err := NewPartitionEvidenceAssemblyProcessor(pool, blockingStore, PartitionEvidenceAssemblyConfig{
		WorkerID:     "evidence-acceptance-a",
		ExperimentID: experimentID,
		BatchSize:    1,
		MaxAttempts:  3,
		Lease:        time.Minute,
	})
	if err != nil {
		t.Fatalf("create processor A: %v", err)
	}
	processorB, err := NewPartitionEvidenceAssemblyProcessor(pool, blockingStore, PartitionEvidenceAssemblyConfig{
		WorkerID:     "evidence-acceptance-b",
		ExperimentID: experimentID,
		BatchSize:    1,
		MaxAttempts:  3,
		Lease:        time.Minute,
	})
	if err != nil {
		t.Fatalf("create processor B: %v", err)
	}
	results := make(chan error, 2)
	go func() {
		_, runErr := processorA.RunOnce(ctx)
		results <- runErr
	}()
	go func() {
		_, runErr := processorB.RunOnce(ctx)
		results <- runErr
	}()
	for i := 0; i < 2; i++ {
		select {
		case <-blockingStore.ready:
		case <-ctx.Done():
			t.Fatalf("processors did not claim concurrently: %v", ctx.Err())
		}
	}
	close(blockingStore.release)
	for i := 0; i < 2; i++ {
		if runErr := <-results; runErr != nil {
			t.Fatalf("concurrent processor: %v", runErr)
		}
	}
	if got := blockingStore.calls.Load(); got != 2 {
		t.Fatalf("concurrent store calls = %d, want 2", got)
	}

	var pendingCount, completedCount int
	if err := pool.QueryRow(ctx, `SELECT
		COUNT(*) FILTER (WHERE status='pending'),
		COUNT(*) FILTER (WHERE status='completed')
		FROM cip.experiment_partition_evidence_assembly_outbox
		WHERE experiment_id=$1`, experimentID).Scan(&pendingCount, &completedCount); err != nil {
		t.Fatalf("inspect processor states: %v", err)
	}
	if pendingCount != 1 || completedCount != 1 {
		t.Fatalf("pending=%d completed=%d; want one retry and one completion", pendingCount, completedCount)
	}

	var pendingExecutionID, pendingError string
	var pendingAttempts int
	if err := pool.QueryRow(ctx, `SELECT partition_execution_id, attempts, COALESCE(last_error, '')
		FROM cip.experiment_partition_evidence_assembly_outbox
		WHERE experiment_id=$1 AND status='pending'`, experimentID).Scan(
		&pendingExecutionID, &pendingAttempts, &pendingError,
	); err != nil {
		t.Fatalf("read retry state: %v", err)
	}
	if pendingAttempts < 1 || !strings.Contains(pendingError, "injected transient") {
		t.Fatalf("attempts=%d error=%q", pendingAttempts, pendingError)
	}
	if _, err := pool.Exec(ctx, `UPDATE cip.experiment_partition_evidence_assembly_outbox
		SET available_at=NOW()-INTERVAL '1 second'
		WHERE experiment_id=$1 AND partition_execution_id=$2 AND status='pending'`,
		experimentID, pendingExecutionID); err != nil {
		t.Fatalf("make retry immediately eligible: %v", err)
	}
	retryProcessor, err := NewPartitionEvidenceAssemblyProcessor(pool, evidenceRepository, PartitionEvidenceAssemblyConfig{
		WorkerID:     "evidence-acceptance-retry",
		ExperimentID: experimentID,
		BatchSize:    2,
		MaxAttempts:  3,
		Lease:        time.Minute,
	})
	if err != nil {
		t.Fatalf("create retry processor: %v", err)
	}
	if claimed, runErr := retryProcessor.RunOnce(ctx); runErr != nil || claimed != 1 {
		t.Fatalf("retry claimed=%d error=%v; want one", claimed, runErr)
	}
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM cip.experiment_partition_evidence_assembly_outbox
		WHERE experiment_id=$1 AND status='completed'`, experimentID).Scan(&completedCount); err != nil {
		t.Fatalf("count completed tasks: %v", err)
	}
	if completedCount != 2 {
		t.Fatalf("completed evidence tasks = %d, want 2", completedCount)
	}

	// Both synthetic M13 executions intentionally produced no trades. The
	// durable evidence must preserve this as sample_count=0, not omit evidence.
	for _, execution := range dispatch.Executions {
		artifact, getErr := evidenceRepository.Get(ctx, experimentID, execution.ID)
		if getErr != nil {
			t.Fatalf("retrieve %s evidence: %v", execution.Partition, getErr)
		}
		if len(artifact.Windows) != 0 {
			t.Fatalf("%s evidence windows = %d, want zero", execution.Partition, len(artifact.Windows))
		}
		var count int
		if err := pool.QueryRow(ctx, `SELECT sample_count FROM cip.experiment_partition_sample_evidence
			WHERE experiment_id=$1 AND partition_execution_id=$2`, experimentID, execution.ID).Scan(&count); err != nil {
			t.Fatalf("read %s sample count: %v", execution.Partition, err)
		}
		if count != 0 {
			t.Fatalf("%s sample_count = %d, want 0", execution.Partition, count)
		}
	}

	// Retry exhaustion is terminal and preserves the final error.
	exhaustedExecutionID := dispatch.Executions[0].ID
	resetEvidenceOutboxTask(t, ctx, pool, experimentID, exhaustedExecutionID)
	exhaustionProcessor, err := NewPartitionEvidenceAssemblyProcessor(pool, failingEvidenceStore{
		err: errors.New("injected permanent evidence persistence failure"),
	}, PartitionEvidenceAssemblyConfig{
		WorkerID: "evidence-acceptance-exhaustion", ExperimentID: experimentID,
		BatchSize: 1, MaxAttempts: 1, Lease: time.Minute,
	})
	if err != nil {
		t.Fatalf("create exhaustion processor: %v", err)
	}
	if claimed, runErr := exhaustionProcessor.RunOnce(ctx); runErr != nil || claimed != 1 {
		t.Fatalf("exhaustion processor claimed=%d error=%v; want one", claimed, runErr)
	}
	var exhaustedStatus, exhaustedError string
	var exhaustedAttempts int
	if err := pool.QueryRow(ctx, `SELECT status, attempts, COALESCE(last_error, '')
		FROM cip.experiment_partition_evidence_assembly_outbox
		WHERE experiment_id=$1 AND partition_execution_id=$2`,
		experimentID, exhaustedExecutionID,
	).Scan(&exhaustedStatus, &exhaustedAttempts, &exhaustedError); err != nil {
		t.Fatalf("read exhausted evidence task: %v", err)
	}
	if exhaustedStatus != "failed" || exhaustedAttempts != 1 ||
		!strings.Contains(exhaustedError, "injected permanent") {
		t.Fatalf("exhausted task status=%q attempts=%d error=%q", exhaustedStatus, exhaustedAttempts, exhaustedError)
	}

	// A worker that crashes on its last allowed attempt is terminalized when
	// its processing lease expires; it must not remain stranded indefinitely.
	expiredExhaustionExecutionID := dispatch.Executions[1].ID
	if _, err := pool.Exec(ctx, `UPDATE cip.experiment_partition_evidence_assembly_outbox
		SET status='processing', attempts=1, locked_at=NOW()-INTERVAL '11 minutes',
		    claim_token=gen_random_uuid()::text, completed_at=NULL
		WHERE experiment_id=$1 AND partition_execution_id=$2`,
		experimentID, expiredExhaustionExecutionID,
	); err != nil {
		t.Fatalf("create exhausted expired claim: %v", err)
	}
	cleanupProcessor, err := NewPartitionEvidenceAssemblyProcessor(pool, evidenceRepository, PartitionEvidenceAssemblyConfig{
		WorkerID: "evidence-acceptance-expired-exhaustion", ExperimentID: experimentID,
		BatchSize: 1, MaxAttempts: 1, Lease: time.Minute,
	})
	if err != nil {
		t.Fatalf("create expired exhaustion processor: %v", err)
	}
	if claimed, runErr := cleanupProcessor.RunOnce(ctx); runErr != nil || claimed != 0 {
		t.Fatalf("expired exhaustion cleanup claimed=%d error=%v; want zero work", claimed, runErr)
	}
	var expiredStatus string
	if err := pool.QueryRow(ctx, `SELECT status FROM cip.experiment_partition_evidence_assembly_outbox
		WHERE experiment_id=$1 AND partition_execution_id=$2`,
		experimentID, expiredExhaustionExecutionID,
	).Scan(&expiredStatus); err != nil {
		t.Fatalf("read expired exhausted task: %v", err)
	}
	if expiredStatus != "failed" {
		t.Fatalf("expired exhausted task status=%q, want failed", expiredStatus)
	}

	// Cancellation during evidence persistence stops the processor promptly.
	// The in-flight claim remains fenced and is recovered only after lease expiry.
	resetEvidenceOutboxTask(t, ctx, pool, experimentID, exhaustedExecutionID)
	// Keep the separately tested expired-exhaustion row ineligible so this
	// processor deterministically claims the task whose shutdown we inspect.
	if _, err := pool.Exec(ctx, `UPDATE cip.experiment_partition_evidence_assembly_outbox
		SET available_at=NOW()+INTERVAL '1 hour'
		WHERE experiment_id=$1 AND partition_execution_id=$2 AND status='failed'`,
		experimentID, expiredExhaustionExecutionID,
	); err != nil {
		t.Fatalf("defer expired-exhaustion task during shutdown acceptance: %v", err)
	}
	cancellationStore := &cancellationEvidenceStore{started: make(chan struct{}, 1)}
	shutdownProcessor, err := NewPartitionEvidenceAssemblyProcessor(pool, cancellationStore, PartitionEvidenceAssemblyConfig{
		WorkerID: "evidence-acceptance-shutdown", ExperimentID: experimentID,
		BatchSize: 1, MaxAttempts: 3, Lease: time.Minute, PollInterval: 100 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("create shutdown processor: %v", err)
	}
	shutdownCtx, cancelShutdown := context.WithCancel(ctx)
	shutdownDone := make(chan error, 1)
	go func() { shutdownDone <- shutdownProcessor.Run(shutdownCtx) }()
	select {
	case <-cancellationStore.started:
	case <-ctx.Done():
		cancelShutdown()
		t.Fatalf("processor did not begin evidence persistence: %v", ctx.Err())
	}
	cancelShutdown()
	select {
	case shutdownErr := <-shutdownDone:
		if !errors.Is(shutdownErr, context.Canceled) {
			t.Fatalf("processor shutdown error = %v, want context.Canceled", shutdownErr)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("evidence processor did not stop promptly after cancellation")
	}
	var shutdownStatus string
	var shutdownAttempts int
	var shutdownToken string
	if err := pool.QueryRow(ctx, `SELECT status, attempts, COALESCE(claim_token, '')
		FROM cip.experiment_partition_evidence_assembly_outbox
		WHERE experiment_id=$1 AND partition_execution_id=$2`,
		experimentID, exhaustedExecutionID,
	).Scan(&shutdownStatus, &shutdownAttempts, &shutdownToken); err != nil {
		t.Fatalf("read in-flight task after shutdown: %v", err)
	}
	if shutdownStatus != "processing" || shutdownAttempts != 1 || shutdownToken == "" {
		t.Fatalf("shutdown task status=%q attempts=%d token_present=%t; want fenced processing lease", shutdownStatus, shutdownAttempts, shutdownToken != "")
	}
	if _, err := pool.Exec(ctx, `UPDATE cip.experiment_partition_evidence_assembly_outbox
		SET locked_at=NOW()-INTERVAL '11 minutes'
		WHERE experiment_id=$1 AND partition_execution_id=$2`,
		experimentID, exhaustedExecutionID,
	); err != nil {
		t.Fatalf("expire shutdown claim for recovery: %v", err)
	}
	recoveryProcessor, err := NewPartitionEvidenceAssemblyProcessor(pool, evidenceRepository, PartitionEvidenceAssemblyConfig{
		WorkerID: "evidence-acceptance-shutdown-recovery", ExperimentID: experimentID,
		BatchSize: 1, MaxAttempts: 3, Lease: time.Minute,
	})
	if err != nil {
		t.Fatalf("create shutdown recovery processor: %v", err)
	}
	if claimed, runErr := recoveryProcessor.RunOnce(ctx); runErr != nil || claimed != 1 {
		t.Fatalf("shutdown recovery claimed=%d error=%v; want one", claimed, runErr)
	}
	var recoveredStatus string
	if err := pool.QueryRow(ctx, `SELECT status FROM cip.experiment_partition_evidence_assembly_outbox
		WHERE experiment_id=$1 AND partition_execution_id=$2`,
		experimentID, exhaustedExecutionID,
	).Scan(&recoveredStatus); err != nil {
		t.Fatalf("read recovered shutdown task: %v", err)
	}
	if recoveredStatus != "completed" {
		t.Fatalf("shutdown-recovered task status=%q, want completed", recoveredStatus)
	}

}

type failingEvidenceStore struct{ err error }

func (s failingEvidenceStore) Store(context.Context, string, string, time.Time) (domainExperiment.PartitionSampleEvidence, bool, error) {
	return domainExperiment.PartitionSampleEvidence{}, false, s.err
}

type cancellationEvidenceStore struct{ started chan struct{} }

func (s *cancellationEvidenceStore) Store(ctx context.Context, _, _ string, _ time.Time) (domainExperiment.PartitionSampleEvidence, bool, error) {
	select {
	case s.started <- struct{}{}:
	default:
	}
	<-ctx.Done()
	return domainExperiment.PartitionSampleEvidence{}, false, ctx.Err()
}

func resetEvidenceOutboxTask(t *testing.T, ctx context.Context, pool *pgxpool.Pool, experimentID, executionID string) {
	t.Helper()
	if _, err := pool.Exec(ctx, `UPDATE cip.experiment_partition_evidence_assembly_outbox
		SET status='pending', attempts=0, available_at=NOW()-INTERVAL '1 second',
		    locked_at=NULL, claim_token=NULL, last_error=NULL, completed_at=NULL
		WHERE experiment_id=$1 AND partition_execution_id=$2`, experimentID, executionID); err != nil {
		t.Fatalf("reset evidence outbox task: %v", err)
	}
}
